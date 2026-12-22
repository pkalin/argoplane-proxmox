package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// WriteJSON encodes data as JSON.
func WriteJSON(w http.ResponseWriter, data any) {
	// Encoded first: a value JSON cannot hold must not end in half a response.
	body, err := json.Marshal(data)
	if err != nil {
		slog.Error("failed to encode response", "error", err)
		WriteError(w, http.StatusInternalServerError, "could not encode the response")
		return
	}
	write(w, http.StatusOK, body)
}

// WriteError writes a JSON error.
func WriteError(w http.ResponseWriter, status int, msg string) {
	body, _ := json.Marshal(map[string]string{"error": msg}) // a string always encodes
	write(w, status, body)
}

func write(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body) // the browser may be gone
}

// Timed logs how long a request took. Proxmox answers most of it, so this shows
// when it is slow.
func Timed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next(w, r)
		q := r.URL.Query()
		slog.Info("request done", "path", r.URL.Path, "namespace", q.Get("namespace"), "name", q.Get("name"),
			"range", q.Get("range"), "duration_ms", time.Since(start).Milliseconds())
	}
}
