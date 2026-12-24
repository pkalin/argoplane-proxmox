package handler

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/pkalin/argoplane-proxmox/backend/internal/cache"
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

// statusRecorder remembers the status a handler sent.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

// Write sends status 200 when no status was sent before, as net/http does.
func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Timed logs how long a request took and how it ended. Proxmox answers most of
// it, so this shows when it is slow. A request is cancelled when the browser
// leaves before the answer; nobody received the logged status then.
func Timed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		ctx, cached := cache.Counting(r.Context())
		r = r.WithContext(ctx)
		next(rec, r)
		q := r.URL.Query()
		slog.Info("request done", "path", r.URL.Path, "namespace", q.Get("namespace"), "name", q.Get("name"),
			"range", q.Get("range"), "duration_ms", time.Since(start).Milliseconds(),
			"status", cmp.Or(rec.status, http.StatusOK), "cancelled", errors.Is(r.Context().Err(), context.Canceled), "cached_reads", cached())
	}
}

// logFailure logs a failed read, except when it failed because the browser left:
// that is no fault to look into.
func logFailure(err error, msg string, args ...any) {
	args = append(args, "error", err)
	if errors.Is(err, context.Canceled) {
		slog.Debug(msg+": request cancelled", args...)
		return
	}
	slog.Error(msg, args...)
}
