package server

import (
	"net/http"
	"time"
)

// addContainerTrafficLoop registers sampling under the server's cancellation and shutdown wait group.
func (s *Server) addContainerTrafficLoop(loops []func()) []func() {
	if s.containerTraffic.CollectsDocker() {
		return append(loops, func() { s.containerTraffic.Run(s.ctx) })
	}
	return loops
}

func (s *Server) handleContainerTraffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	s.markWebActivity()
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "today"
	}
	report, err := s.containerTraffic.Report(period, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, report)
}
