package handler

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTimedLogsTheDuration(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	Timed(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })(
		httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/cluster/history?namespace=a&name=b&range=day", nil))
	if out := buf.String(); !strings.Contains(out, "duration_ms=") || !strings.Contains(out, "range=day") {
		t.Errorf("log %q", out)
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
