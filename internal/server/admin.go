package server

import (
	"encoding/json"
	"net/http"
)

// AdminHandler exposes health, statistics and rule reload endpoints. It is
// served on a separate listener from the redirect traffic.
func (s *Server) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Stats())
	})
	mux.HandleFunc("GET /rules", func(w http.ResponseWriter, _ *http.Request) {
		set := s.set.Load()
		out := make([]map[string]any, 0, set.Len())
		for _, r := range set.Rules() {
			out = append(out, map[string]any{
				"id":        r.ID,
				"index":     r.Index,
				"needs_geo": r.NeedsGeo,
				"status":    r.Action.Status,
				"dynamic":   r.Action.Dynamic(),
			})
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /reload", func(w http.ResponseWriter, _ *http.Request) {
		set, err := s.Reload()
		if err != nil {
			s.log.Error("rule reload failed", "error", err)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.log.Info("rules reloaded", "rules", set.Len(), "needs_geo", set.NeedsGeo)
		writeJSON(w, http.StatusOK, map[string]any{"rules": set.Len(), "needs_geo": set.NeedsGeo})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
