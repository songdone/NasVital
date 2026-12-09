package server

import (
	"log"
	"net/http"
	"time"

	"emmcguard/internal/health"
	"emmcguard/internal/store"
)

func (s *Server) handleSystemHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	s.markWebActivity()
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "today"
	}
	now := time.Now().Local()
	var report store.HostHistoryReport
	var err error
	if s.cfg.Demo {
		report, err = store.DemoHostHistory(period, now)
	} else {
		report, err = s.hostHistory.Report(period, now)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) recordHostTelemetry(sample health.HostTelemetry) {
	if s.hostHistory != nil && (s.ctx == nil || s.ctx.Err() == nil) {
		s.hostHistory.Record(sample)
	}
}

func (s *Server) flushHostHistory(now time.Time, force bool) {
	if s.hostHistory == nil {
		return
	}
	var err error
	if force {
		err = s.hostHistory.Flush()
	} else {
		err = s.hostHistory.FlushIfDue(now)
	}
	if err != nil {
		log.Printf("保存主机资源历史失败：%v", err)
	}
}
