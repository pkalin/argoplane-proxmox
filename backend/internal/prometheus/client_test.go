package prometheus

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fake(t *testing.T, fn http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(fn)
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL + "/prometheus/", OrgID: "tenant-a"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestQuery(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/prometheus/api/v1/query" ||
			r.Header.Get("X-Scope-OrgID") != "tenant-a" || r.Header.Get("Authorization") != "" || r.PostFormValue("query") != `up{a="b"}` {
			t.Errorf("%s %s %v %q", r.Method, r.URL.Path, r.Header, r.PostFormValue("query"))
		}
		w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[
			{"metric":{"id":"qemu/1"},"value":[1700000000.5,"0.25"]},
			{"metric":{"id":"qemu/2"},"value":[1700000000,"NaN"]}]}}`))
	})
	got, err := c.Query(t.Context(), `up{a="b"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Labels["id"] != "qemu/1" || !slices.Equal(got[0].Points, []Point{{Time: 1700000000, Value: 0.25}}) {
		t.Errorf("series %+v", got)
	}
}

func TestQueryRange(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prometheus/api/v1/query_range" || r.PostFormValue("start") != "100" ||
			r.PostFormValue("end") != "220" || r.PostFormValue("step") != "60" {
			t.Errorf("%s %v", r.URL.Path, r.PostForm)
		}
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[100,"1"],[160,"+Inf"],[220,"3"]]}]}}`))
	})
	got, err := c.QueryRange(t.Context(), "up", time.Unix(100, 0), time.Unix(220, 0), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0].Points, []Point{{100, 1}, {220, 3}}) {
		t.Errorf("series %+v", got)
	}
}

func TestQueryFailures(t *testing.T) {
	for name, fn := range map[string]http.HandlerFunc{
		"bad query": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"status":"error","error":"parse error"}`))
		},
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusTemporaryRedirect)
		},
		"not json": func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>")) },
		"no data":  func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"status":"success"}`)) },
		"bad value": func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"status":"success","data":{"result":[{"value":[1,2]}]}}`))
		},
	} {
		if _, err := fake(t, fn).Query(t.Context(), "up"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestTokenFileAndCA(t *testing.T) {
	var seen []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	t.Cleanup(srv.Close)
	file := filepath.Join(t.TempDir(), "token")
	write := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("first\n")
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	c, err := New(Config{URL: srv.URL, TokenFile: file, RootCAs: roots})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"first\n", "second"} {
		write(token)
		if _, err := c.Query(t.Context(), "up"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(seen, []string{"Bearer first", "Bearer second"}) {
		t.Errorf("tokens %q", seen)
	}
	untrusted, err := New(Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := untrusted.Query(t.Context(), "up"); err == nil {
		t.Error("an unknown CA was accepted")
	}
}

func TestNewRefuses(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]Config{
		"no scheme":        {URL: "mimir:8080"},
		"other scheme":     {URL: "file:///etc/passwd"},
		"password":         {URL: "https://u:secret@mimir"},
		"query":            {URL: "https://mimir/?a=b"},
		"token over http":  {URL: "http://mimir", TokenFile: empty},
		"empty token file": {URL: "https://mimir", TokenFile: empty},
		"no token file":    {URL: "https://mimir", TokenFile: empty + ".absent"},
	} {
		if _, err := New(cfg); err == nil || strings.Contains(err.Error(), "secret@") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
