package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// captureLog collects the log of a test, from level info up.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestTimedLogsHowARequestEnded(t *testing.T) {
	left, leave := context.WithCancel(t.Context())
	leave()
	late, stop := context.WithDeadline(t.Context(), time.Now())
	defer stop()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		next http.HandlerFunc
		want string
	}{
		{"error", t.Context(), func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }, "status=418 cancelled=false"},
		{"no explicit status", t.Context(), func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }, "status=200 cancelled=false"},
		{"browser left", left, func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, 1) }, "status=200 cancelled=true"},
		{"deadline", late, func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, 1) }, "status=200 cancelled=false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := captureLog(t)
			Timed(tc.next)(httptest.NewRecorder(),
				httptest.NewRequest(http.MethodGet, "/api/v1/cluster/history?namespace=a&name=b&range=day", nil).WithContext(tc.ctx))
			if out := log.String(); !strings.Contains(out, tc.want) || !strings.Contains(out, "duration_ms=") || !strings.Contains(out, "range=day") {
				t.Errorf("log %q, want %s", out, tc.want)
			}
		})
	}
}

func TestACancelledReadIsNoError(t *testing.T) {
	log := captureLog(t)
	pveError(fmt.Errorf("proxmox GET x: %w", context.Canceled), MachineView{})
	if log.Len() != 0 {
		t.Errorf("cancelled read logged: %s", log)
	}
	pveError(fmt.Errorf("proxmox GET x: %w", context.DeadlineExceeded), MachineView{})
	if !strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("failed read logged as %q", log)
	}
}

func TestWriteJSONNeverSendsHalfAResponse(t *testing.T) {
	w := httptest.NewRecorder()
	WriteJSON(w, map[string]any{"a": 1, "b": math.Inf(1)})
	if w.Code != http.StatusInternalServerError || !json.Valid(w.Body.Bytes()) {
		t.Errorf("status %d, body %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	WriteError(w, http.StatusBadRequest, "bad \x1b value")
	if !json.Valid(w.Body.Bytes()) {
		t.Errorf("invalid JSON: %s", w.Body)
	}
}
