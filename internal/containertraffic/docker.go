package containertraffic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxContainers = 128
	maxDockerBody = 8 << 20
	parallelReads = 8
)

var (
	containerID   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
)

type dockerReader struct {
	client *http.Client
}

func newDockerReader(socket string) *dockerReader {
	transport := &http.Transport{
		MaxConnsPerHost:     parallelReads,
		MaxIdleConnsPerHost: parallelReads,
		IdleConnTimeout:     30 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if !filepath.IsAbs(socket) {
				return nil, fmt.Errorf("Docker socket path must be absolute")
			}
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	return &dockerReader{client: &http.Client{
		Transport: transport,
		Timeout:   3 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (d *dockerReader) get(ctx context.Context, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	res, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Docker API returned %d", res.StatusCode)
	}
	body := &io.LimitedReader{R: res.Body, N: maxDockerBody + 1}
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF || body.N == 0 {
		return fmt.Errorf("invalid or oversized Docker API response")
	}
	return nil
}

func (d *dockerReader) version(ctx context.Context) (string, error) {
	var version struct {
		APIVersion string `json:"ApiVersion"`
	}
	if err := d.get(ctx, "/version", &version); err != nil {
		return "", err
	}
	major, minor, _ := strings.Cut(version.APIVersion, ".")
	n, err := strconv.ParseUint(minor, 10, 16)
	if major != "1" || err != nil || n < 41 {
		return "", fmt.Errorf("Docker API 1.41 or later required for one-shot stats")
	}
	return "/v1." + strconv.FormatUint(n, 10), nil
}

type container struct {
	ID         string
	Name       string
	HostsPath  string
	HostConfig struct{ NetworkMode string }
	State      struct {
		Running   bool
		StartedAt time.Time
	}
	NetworkSettings struct {
		SandboxID string
		Networks  map[string]endpoint
	}
}

type endpoint struct {
	NetworkID  string
	EndpointID string
}

type interfaceCounters struct {
	RX *uint64 `json:"rx_bytes"`
	TX *uint64 `json:"tx_bytes"`
}

type byteCounters struct {
	rx, tx uint64
}

type observation struct {
	container  container
	at         time.Time
	interfaces map[string]byteCounters
}

func (d *dockerReader) stats(ctx context.Context, path string, c container) (observation, error) {
	var stats struct {
		ID       string
		Networks map[string]interfaceCounters
	}
	if err := d.get(ctx, path+"/containers/"+c.ID+"/stats?stream=false&one-shot=true", &stats); err != nil {
		return observation{}, err
	}
	if stats.ID != c.ID {
		return observation{}, fmt.Errorf("Docker stats container identity could not be verified")
	}
	interfaces := make(map[string]byteCounters, len(stats.Networks))
	for name, bytes := range stats.Networks {
		if bytes.RX == nil || bytes.TX == nil {
			return observation{}, fmt.Errorf("incomplete Docker interface counters")
		}
		interfaces[name] = byteCounters{rx: *bytes.RX, tx: *bytes.TX}
	}
	if len(interfaces) == 0 {
		return observation{}, fmt.Errorf("Docker stats did not include network counters")
	}
	return observation{container: c, at: time.Now(), interfaces: interfaces}, nil
}

type listEntry struct {
	ID         string
	HostConfig struct{ NetworkMode string }
}

func (d *dockerReader) list(ctx context.Context, version string) ([]listEntry, error) {
	var entries []listEntry
	if err := d.get(ctx, version+"/containers/json", &entries); err != nil {
		return nil, err
	}
	if entries == nil || len(entries) > maxContainers {
		return nil, fmt.Errorf("Docker container inventory missing or exceeds %d", maxContainers)
	}
	ids := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if !containerID.MatchString(entry.ID) || ids[entry.ID] {
			return nil, fmt.Errorf("invalid Docker inventory identity")
		}
		ids[entry.ID] = true
	}
	return entries, nil
}

func (d *dockerReader) inspect(ctx context.Context, version string, entry listEntry) (container, error) {
	var c container
	if err := d.get(ctx, version+"/containers/"+entry.ID+"/json", &c); err != nil {
		return container{}, err
	}
	c.Name = strings.TrimPrefix(c.Name, "/")
	if c.ID != entry.ID || !containerName.MatchString(c.Name) || !c.State.Running ||
		c.HostConfig.NetworkMode == "" ||
		(entry.HostConfig.NetworkMode != "" && entry.HostConfig.NetworkMode != c.HostConfig.NetworkMode) {
		return container{}, fmt.Errorf("Docker container topology could not be verified")
	}
	return c, nil
}

func (d *dockerReader) collect(ctx context.Context) ([]observation, []Excluded, error) {
	version, err := d.version(ctx)
	if err != nil {
		return nil, nil, err
	}
	entries, err := d.list(ctx, version)
	if err != nil {
		return nil, nil, err
	}
	containers := make([]container, len(entries))
	inspectErrors := make([]error, len(entries))
	parallel(len(entries), func(i int) {
		containers[i], inspectErrors[i] = d.inspect(ctx, version, entries[i])
	})
	for _, err := range inspectErrors {
		if err != nil {
			return nil, nil, err
		}
	}

	reasons := classify(containers)
	samples := make([]observation, len(containers))
	parallel(len(containers), func(i int) {
		if reasons[i] != "" {
			return
		}
		sample, err := d.stats(ctx, version, containers[i])
		if err != nil {
			reasons[i] = "stats_unavailable"
			return
		}
		// Docker Stats does not identify the container's restart or namespace generation.
		checked, err := d.inspect(ctx, version, entries[i])
		if err != nil || !sameGeneration(sample.container, checked) {
			reasons[i] = "stats_unavailable"
			return
		}
		samples[i] = sample
	})
	// A launch or exit while reading stats can change namespace ownership.
	latest, err := d.list(ctx, version)
	if err != nil {
		return nil, nil, err
	}
	if !sameInventory(entries, latest) {
		return nil, nil, fmt.Errorf("Docker inventory changed during collection")
	}

	observations := make([]observation, 0, len(samples))
	excluded := make([]Excluded, 0)
	for i, reason := range reasons {
		if reason != "" {
			excluded = append(excluded, Excluded{Name: containers[i].Name, Reason: reason})
		} else {
			observations = append(observations, samples[i])
		}
	}
	return observations, excluded, nil
}

func sameInventory(before, after []listEntry) bool {
	if len(before) != len(after) {
		return false
	}
	byID := make(map[string]string, len(before))
	for _, c := range before {
		byID[c.ID] = c.HostConfig.NetworkMode
	}
	for _, c := range after {
		if mode, ok := byID[c.ID]; !ok || mode != c.HostConfig.NetworkMode {
			return false
		}
	}
	return true
}

func classify(containers []container) []string {
	reasons := make([]string, len(containers))
	sandboxUsers := make(map[string]int)
	for _, c := range containers {
		if sandbox := c.NetworkSettings.SandboxID; sandbox != "" && c.HostConfig.NetworkMode != "host" {
			sandboxUsers[sandbox]++
		}
	}
	unresolvedSharing := false
	for i, c := range containers {
		sharedSandbox := c.HostConfig.NetworkMode != "host" && sandboxUsers[c.NetworkSettings.SandboxID] > 1
		if sharedSandbox {
			reasons[i] = "shared_network"
		}
		target, sharing := strings.CutPrefix(c.HostConfig.NetworkMode, "container:")
		if !sharing {
			continue
		}
		if owner := findOwner(target, c, containers); owner >= 0 {
			reasons[owner] = "shared_network"
		} else if !sharedSandbox {
			// A namespace identifier alone does not prove which other container shares it.
			unresolvedSharing = true
		}
		reasons[i] = "shared_network"
	}
	for i, c := range containers {
		if reasons[i] != "" {
			continue
		}
		switch c.HostConfig.NetworkMode {
		case "host":
			reasons[i] = "host_network"
		case "none":
			reasons[i] = "no_network"
		default:
			if unresolvedSharing || c.NetworkSettings.SandboxID == "" || c.State.StartedAt.IsZero() || !hasEndpoints(c.NetworkSettings.Networks) {
				reasons[i] = "stats_unavailable"
			}
		}
	}
	return reasons
}

func findOwner(target string, peer container, containers []container) int {
	target = strings.TrimPrefix(target, "/")
	byID := -1
	for i, c := range containers {
		if c.ID == peer.ID {
			continue
		}
		if c.ID == target {
			byID = i
		}
		// Docker copies the owner's hosts path when the peer starts. A current name or
		// ID prefix may resolve to a different container now than it did at that point.
		if peer.HostsPath != "" && peer.HostsPath == c.HostsPath && !strings.HasPrefix(c.HostConfig.NetworkMode, "container:") {
			return i
		}
	}
	return byID
}

func hasEndpoints(networks map[string]endpoint) bool {
	for _, network := range networks {
		if network.NetworkID != "" && network.EndpointID != "" {
			return true
		}
	}
	return false
}

func parallel(count int, read func(int)) {
	var wg sync.WaitGroup
	limiter := make(chan struct{}, parallelReads)
	for i := range count {
		limiter <- struct{}{}
		wg.Go(func() {
			defer func() { <-limiter }()
			read(i)
		})
	}
	wg.Wait()
}
