package handler

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
)

type fakeSeries struct {
	labels map[string]string
	value  float64
}

// fakeProm serves the query API. Instant queries are a selector, which it
// evaluates on its series; it answers range queries with a value per step for
// every ID asked for, and records all queries.
type fakeProm struct {
	mu      sync.Mutex
	series  []fakeSeries
	queries []string
	starts  []int64
	// fail answers queries that contain it with an error.
	fail string
}

var (
	orOp       = regexp.MustCompile(`^ (or)(?: on \(([a-z_, ]+)\))? `)
	andOp      = regexp.MustCompile(`^ (and|unless) on \(([a-z_, ]+)\) `)
	maxShape   = regexp.MustCompile(`^(min|max) by \(([a-z_, ]+)\) \((.*)\)$`)
	queryShape = regexp.MustCompile(`^([a-z_]*)\{(.*)\}$`)
	matcherRe  = regexp.MustCompile(`([a-z_]+)(=~|!=|=)("(?:[^"\\]|\\.)*")`)
	idsRe      = regexp.MustCompile(`id=~("(?:[^"\\]|\\.)*")`)
)

// split cuts an expression at the operators that stand outside of brackets and
// strings.
func split(expr string, op *regexp.Regexp) (parts []string, ops [][]string) {
	depth, quoted, from := 0, false, 0
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case quoted && c == '\\':
			i++
		case quoted:
			quoted = c != '"'
		case c == '"':
			quoted = true
		case c == '(' || c == '{' || c == '[':
			depth++
		case c == ')' || c == '}' || c == ']':
			depth--
		case c == ' ' && depth == 0:
			if m := op.FindStringSubmatch(expr[i:]); m != nil {
				parts, ops = append(parts, expr[from:i]), append(ops, m)
				from = i + len(m[0])
				i = from - 1
			}
		}
	}
	return append(parts, expr[from:]), ops
}

// signature is what PromQL matches two series of a set operator by: the labels
// of on, or all but the metric name.
func signature(s fakeSeries, on string) string {
	labels := maps.Clone(s.labels)
	delete(labels, "__name__")
	if on != "" {
		labels = map[string]string{}
		for _, l := range strings.Split(on, ", ") {
			labels[l] = s.labels[l]
		}
	}
	maps.DeleteFunc(labels, func(_, v string) bool { return v == "" })
	return fmt.Sprint(labels)
}

// combine applies or, and or unless as PromQL does.
func combine(left, right []fakeSeries, op, on string) []fakeSeries {
	has := func(set []fakeSeries, s fakeSeries) bool {
		return slices.ContainsFunc(set, func(o fakeSeries) bool { return signature(o, on) == signature(s, on) })
	}
	var out []fakeSeries
	for _, s := range left {
		if op == "or" || has(right, s) == (op == "and") {
			out = append(out, s)
		}
	}
	if op == "or" {
		for _, s := range right {
			if !has(left, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// eval answers an instant query: selectors, min and max by some labels, and the
// set operators.
func (f *fakeProm) eval(t *testing.T, expr string) []fakeSeries {
	for _, op := range []*regexp.Regexp{orOp, andOp} {
		if parts, ops := split(expr, op); len(ops) > 0 {
			out := f.eval(t, parts[0])
			for i, m := range ops {
				out = combine(out, f.eval(t, parts[i+1]), m[1], m[2])
			}
			return out
		}
	}
	if inner, ok := strings.CutPrefix(expr, "("); ok {
		return f.eval(t, strings.TrimSuffix(inner, ")"))
	}
	m := maxShape.FindStringSubmatch(expr)
	if m == nil {
		return f.match(t, expr)
	}
	var out []fakeSeries
	at := map[string]int{}
	for _, s := range f.eval(t, m[3]) {
		labels := map[string]string{}
		for _, l := range strings.Split(m[2], ", ") {
			if v, ok := s.labels[l]; ok {
				labels[l] = v
			}
		}
		key := fmt.Sprint(labels)
		i, ok := at[key]
		switch {
		case !ok:
			at[key] = len(out)
			out = append(out, fakeSeries{labels: labels, value: s.value})
		case m[1] == "min":
			out[i].value = min(out[i].value, s.value)
		default:
			out[i].value = max(out[i].value, s.value)
		}
	}
	return out
}

func (f *fakeProm) match(t *testing.T, expr string) []fakeSeries {
	m := queryShape.FindStringSubmatch(expr)
	if m == nil {
		t.Errorf("not a selector: %s", expr)
		return nil
	}
	var out []fakeSeries
next:
	for _, s := range f.series {
		if m[1] != "" && s.labels["__name__"] != m[1] {
			continue
		}
		for _, mt := range matcherRe.FindAllStringSubmatch(m[2], -1) {
			want, err := strconv.Unquote(mt[3])
			if err != nil {
				t.Errorf("bad string %s", mt[3])
			}
			got := s.labels[mt[1]]
			ok := got == want
			switch mt[2] {
			case "=~":
				ok = regexp.MustCompile("^(?:" + want + ")$").MatchString(got)
			case "!=":
				ok = got != want
			}
			if !ok {
				continue next
			}
		}
		out = append(out, s)
	}
	return out
}

func (f *fakeProm) serve(t *testing.T) *prometheus.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		expr := r.PostFormValue("query")
		f.queries = append(f.queries, expr)
		if f.fail != "" && strings.Contains(expr, f.fail) {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		result := []any{}
		if r.URL.Path == "/api/v1/query" {
			for _, s := range f.eval(t, expr) {
				result = append(result, map[string]any{"metric": s.labels, "value": []any{1.7e9, strconv.FormatFloat(s.value, 'f', -1, 64)}})
			}
		} else {
			start, _ := strconv.ParseInt(r.PostFormValue("start"), 10, 64)
			end, _ := strconv.ParseInt(r.PostFormValue("end"), 10, 64)
			step, _ := strconv.ParseInt(r.PostFormValue("step"), 10, 64)
			f.starts = append(f.starts, start)
			value := "0.25"
			if strings.HasPrefix(expr, "max by (id) (max_over_time") {
				value = "0.75"
			}
			ids, _ := strconv.Unquote(idsRe.FindStringSubmatch(expr)[1])
			for id := range strings.SplitSeq(ids, "|") {
				var values []any
				for at := start; at <= end; at += step {
					values = append(values, []any{at, value})
				}
				result = append(result, map[string]any{"metric": map[string]string{"id": id}, "values": values})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": result}})
	}))
	t.Cleanup(srv.Close)
	c, err := prometheus.New(prometheus.Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fakeProm) add(metric, id string, value float64, labels ...string) {
	l := map[string]string{"__name__": metric, "id": id, "job": "pve"}
	for i := 0; i < len(labels); i += 2 {
		l[labels[i]] = labels[i+1]
	}
	f.series = append(f.series, fakeSeries{labels: l, value: value})
}

// vm adds the series the exporter has of a running VM.
func (f *fakeProm) vm(vmid, name, node string, labels ...string) {
	id := "qemu/" + vmid
	f.add("pve_guest_info", id, 1, append([]string{"name", name, "node", node, "type", "qemu", "template", "0", "tags", "k8s;team-a"}, labels...)...)
	for metric, v := range map[string]float64{
		"pve_up": 1, "pve_cpu_usage_ratio": 0.25, "pve_cpu_usage_limit": 4, "pve_memory_size_bytes": 8 << 30,
		"pve_memory_usage_bytes": 2 << 30, "pve_disk_size_bytes": 40 << 30, "pve_uptime_seconds": 7200,
	} {
		f.add(metric, id, v, labels...)
	}
	f.add("pve_lock_state", id, 0, append([]string{"state", "migrate"}, labels...)...)
	f.add("pve_lock_state", id, 1, append([]string{"state", "backup"}, labels...)...)
	f.add("pve_ha_state", id, 1, append([]string{"state", "started"}, labels...)...)
}

// node adds whether a host is up, all that is asked about hosts.
func (f *fakeProm) node(node string, up float64) { f.add("pve_up", "node/"+node, up) }

func seriesHandler(t *testing.T, f *fakeProm, selector string) *Handler {
	t.Helper()
	k := newHandler(t, nil)
	return NewFromPrometheus(k.kube, f.serve(t), selector, k.auth)
}

const (
	workerA   = "/api/v1/machine?namespace=team-a&name=worker-a"
	clusterCI = "/api/v1/cluster?namespace=team-a&name=ci"
)

func TestSeriesMachineAndCluster(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01")
	f.vm("106", "someone-else", "pve-02") // worker-b expects this ID
	f.vm("900", "other-cluster", "pve-02")
	f.node("pve-01", 1)
	f.node("pve-02", 1)
	h := seriesHandler(t, f, "")

	w, body := do(t, h.Machine, workerA, "argocd:team-a")
	if w.Code != http.StatusOK || body["error"] != nil {
		t.Fatalf("status %d body %v", w.Code, body)
	}
	for k, want := range map[string]any{
		"source": "prometheus", "node": "pve-01", "vmName": "worker-a", "state": "running", "lock": "backup", "haState": "started",
		"cpuUsage": 0.25, "cpus": float64(4), "memoryBytes": float64(8 << 30), "memoryUsedBytes": float64(2 << 30),
		"rootDiskBytes": float64(40 << 30), "uptimeSeconds": float64(7200), "expectedNode": "node1",
	} {
		if body[k] != want {
			t.Errorf("%s = %v, want %v", k, body[k], want)
		}
	}
	for _, k := range []string{"disks", "sockets", "cores", "cpuType", "pool", "qmpStatus"} {
		if v, ok := body[k]; ok {
			t.Errorf("%s = %v, which the series do not have", k, v)
		}
	}

	f.queries = nil
	w, body = do(t, h.Cluster, clusterCI, "argocd:team-a")
	ms, _ := body["machines"].([]any)
	if w.Code != http.StatusOK || body["source"] != "prometheus" || len(ms) != 3 {
		t.Fatalf("status %d body %v", w.Code, body)
	}
	b := ms[1].(map[string]any)
	if b["error"] != "the VM with this ID is not this machine (its name differs)" || b["node"] != nil || b["vmName"] != nil || b["state"] != nil || b["tags"] != nil {
		t.Errorf("wrong name leaked: %v", b)
	}
	// Two queries for the whole cluster, narrowed to its VMs and their hosts.
	metrics := `__name__=~"` + strings.Join(stateMetrics, "|") + `"`
	want := []string{
		`max by (id, name, node, tags) (pve_guest_info{id=~"qemu/105|qemu/106"})`,
		`min by (__name__, id) (pve_up{id=~"node/pve-01"})` +
			` or max by (__name__, id, state) ({` + metrics + `,id=~"qemu/105"}` +
			` and on (id) (pve_guest_info{id="qemu/105",name="worker-a"})` +
			` unless on (id) (pve_guest_info{id="qemu/105",name!="worker-a"}))`,
	}
	if !slices.Equal(f.queries, want) {
		t.Errorf("queries %q", f.queries)
	}
}

func TestSeriesIdentity(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*fakeProm)
		want  string
	}{
		{"missing", func(*fakeProm) {}, "Prometheus has no VM with this ID"},
		{"wrong name", func(f *fakeProm) { f.vm("105", "worker-b", "pve-01") }, "the VM with this ID is not this machine (its name differs)"},
		{"two hosts", func(f *fakeProm) {
			f.vm("105", "worker-a", "pve-01", "instance", "a")
			f.vm("105", "worker-a", "pve-02", "instance", "b")
		}, "Prometheus shows this VM on several hosts"},
		{"same id on another proxmox cluster", func(f *fakeProm) {
			f.vm("105", "worker-a", "pve-01", "instance", "a")
			f.vm("105", "db", "pve-09", "instance", "b")
		}, "Prometheus has several names for this VM ID"},
	}
	for _, tc := range cases {
		f := &fakeProm{}
		tc.setup(f)
		h := seriesHandler(t, f, "")
		for path, fn := range map[string]http.HandlerFunc{workerA: h.Machine, workerA + "&range=day": h.History} {
			f.queries = nil
			_, body := do(t, fn, path, "argocd:team-a")
			if body["error"] != tc.want || body["node"] != nil || body["vmName"] != nil || body["state"] != nil {
				t.Errorf("%s: body %v", tc.name, body)
			}
			if len(f.queries) != 1 {
				t.Errorf("%s: read more about a VM that was not identified: %q", tc.name, f.queries)
			}
		}
	}
}

func TestSeriesSelectorNarrowsEveryQuery(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01", "site", "a")
	f.vm("105", "db", "pve-01", "site", "b")
	f.add("pve_up", "node/pve-01", 1, "site", "a")
	h := seriesHandler(t, f, `site="a"`)
	_, body := do(t, h.Machine, workerA, "argocd:team-a")
	if body["error"] != nil || body["vmName"] != "worker-a" {
		t.Fatalf("body %v", body)
	}
	do(t, h.History, workerA+"&range=week", "argocd:team-a")
	do(t, h.ClusterHistory, "/api/v1/cluster/history?namespace=team-a&name=ci&range=day", "argocd:team-a")
	for _, q := range f.queries {
		// Each selector of each query ends with the configured one.
		if n := strings.Count(q, "{"); n == 0 || n != strings.Count(q, `,site="a"}`) {
			t.Errorf("query not narrowed: %s", q)
		}
	}
}

func TestSeriesWithoutProviderIDAskNothing(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "pid-unset", "pve-01")
	h := seriesHandler(t, f, "")
	for _, name := range []string{"pid-unset", "pid-bare", "pid-noscheme", "worker-new"} {
		_, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name="+name, "argocd:team-a")
		if body["error"] == nil || body["node"] != nil {
			t.Errorf("%s: %v", name, body)
		}
	}
	w, _ := do(t, h.Machine, "/api/v1/machine?namespace=team-b&name=worker-s", "argocd:team-a")
	if w.Code != http.StatusForbidden || len(f.queries) != 0 {
		t.Errorf("status %d queries %q", w.Code, f.queries)
	}
}

// a node name comes from a series and goes into the next query.
func TestSeriesEscapeNodeNames(t *testing.T) {
	node := `x"} or up{a="|.*`
	f := &fakeProm{}
	f.vm("105", "worker-a", node)
	h := seriesHandler(t, f, "")
	do(t, h.Cluster, clusterCI, "argocd:team-a")
	want := "(pve_up{" + prometheus.AnyOf("id", []string{"node/" + node}) + "})"
	if len(f.queries) != 2 || !strings.Contains(f.queries[1], want) {
		t.Errorf("queries %q", f.queries)
	}
}

func TestSeriesUnknownState(t *testing.T) {
	for name, setup := range map[string]func(*fakeProm){
		"host down":    func(f *fakeProm) { f.vm("105", "worker-a", "pve-01"); f.node("pve-01", 0) },
		"host unknown": func(f *fakeProm) { f.vm("105", "worker-a", "pve-01") },
		"host up and down": func(f *fakeProm) {
			f.vm("105", "worker-a", "pve-01")
			f.node("pve-01", 1)
			f.add("pve_up", "node/pve-01", 0, "instance", "b")
		},
		"no memory": func(f *fakeProm) {
			f.vm("105", "worker-a", "pve-01")
			f.node("pve-01", 1)
			f.series = slices.DeleteFunc(f.series, func(s fakeSeries) bool { return s.labels["__name__"] == "pve_memory_usage_bytes" })
		},
	} {
		f := &fakeProm{}
		setup(f)
		_, body := do(t, seriesHandler(t, f, "").Machine, workerA, "argocd:team-a")
		if body["error"] != "Prometheus has no current state of this VM" || body["state"] != nil || body["memoryBytes"] != nil || body["node"] != "pve-01" {
			t.Errorf("%s: %v", name, body)
		}
	}
}

func TestSeriesQueryFails(t *testing.T) {
	for _, fail := range []string{"pve_guest_info", "__name__", "rate("} {
		f := &fakeProm{fail: fail}
		f.vm("105", "worker-a", "pve-01")
		f.node("pve-01", 1)
		h := seriesHandler(t, f, "")
		fn, path := h.Machine, workerA
		if fail == "rate(" {
			fn, path = h.History, workerA+"&range=day"
		}
		w, body := do(t, fn, path, "argocd:team-a")
		if w.Code != http.StatusOK || body["error"] != queryFailed {
			t.Errorf("%s: status %d body %v", fail, w.Code, body)
		}
	}
}

func TestSeriesHistory(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01")
	h := seriesHandler(t, f, "")
	for timeframe, want := range map[string]struct{ points, queries int }{
		"hour": {60, 1 + len(machineMetrics)},
		"day":  {240, 2 + len(machineMetrics)},
		"week": {240, 2 + len(machineMetrics)},
	} {
		f.queries = nil
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/machine/history?namespace=team-a&name=worker-a&range="+timeframe, nil)
		r.Header.Set("Argocd-Application-Name", "argocd:team-a")
		h.History(w, r)
		var view HistoryView
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if view.Error != "" || view.Source != "prometheus" || len(view.Points) != want.points || len(f.queries) != want.queries {
			t.Fatalf("%s: error %q, %d points, queries %q", timeframe, view.Error, len(view.Points), f.queries)
		}
		p := view.Points[0]
		if p.CPU == nil || *p.CPU != 0.25 || p.NetIn == nil || p.DiskWrite == nil || p.MaxMem == nil || p.MemHost != nil || p.WaitCPU != nil {
			t.Errorf("%s: point %+v", timeframe, p)
		}
		peak := 0.75
		if timeframe == "hour" {
			peak = 0.25
		}
		if (timeframe != "hour") != (p.CPUPeak != nil) || view.Stats["cpu"].Max != peak {
			t.Errorf("%s: peak %v stats %v", timeframe, p.CPUPeak, view.Stats["cpu"])
		}
	}
}

func TestSeriesExpressions(t *testing.T) {
	s := &seriesSource{selector: `job="pve"`}
	one := []historyVM{{vmid: 1, name: "a.b"}}
	join := func(window string) string {
		return ` and on (id, cluster) (pve_guest_info{id="qemu/1",name="a.b",job="pve"})` +
			` unless on (id) (present_over_time(pve_guest_info{id="qemu/1",name!="a.b",job="pve"}[` + window + `])))`
	}
	sel := `{id=~"qemu/1",job="pve"}`
	for got, want := range map[string]string{
		s.expression(cpuMetric, false, time.Minute, one):         `max by (id) (pve_cpu_usage_ratio` + sel + join("300s"),
		s.expression(cpuMetric, false, 6*time.Minute, one):       `max by (id) (avg_over_time(pve_cpu_usage_ratio` + sel + `[360s])` + join("360s"),
		s.expression(cpuMetric, true, 6*time.Minute, one):        `max by (id) (max_over_time(pve_cpu_usage_ratio` + sel + `[360s])` + join("360s"),
		s.expression(machineMetrics[3], false, time.Minute, one): `max by (id) (rate(pve_network_receive_bytes_total` + sel + `[300s])` + join("300s"),
	} {
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}

	// The ID of one machine never goes with the name of another.
	two := s.expression(cpuMetric, false, time.Minute, []historyVM{{vmid: 1, name: "a"}, {vmid: 2, name: "b"}})
	for _, want := range []string{
		`pve_guest_info{id="qemu/1",name="a",job="pve"} or pve_guest_info{id="qemu/2",name="b",job="pve"}`,
		`{id="qemu/1",name!="a",job="pve"}`, `{id="qemu/2",name!="b",job="pve"}`,
	} {
		if !strings.Contains(two, want) {
			t.Errorf("%s not in %s", want, two)
		}
	}
	if strings.Contains(two, "name=~") {
		t.Errorf("names matched apart from their IDs: %s", two)
	}
}

// nothing from before the ProxmoxMachine existed is asked for or shown.
func TestSeriesHistoryStartsAtCreation(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "young", "pve-01")
	h := seriesHandler(t, f, "")
	m := machine("team-a", "young", "new", 105, uuid105)
	created := time.Now().Add(-30 * time.Minute)
	m.SetCreationTimestamp(metav1.NewTime(created))
	if _, err := h.kube.Resource(proxmoxMachineGVR).Namespace("team-a").Create(t.Context(), m, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	_, body := do(t, h.History, "/api/v1/machine/history?namespace=team-a&name=young&range=hour", "argocd:team-a")
	points, _ := body["points"].([]any)
	if len(points) < 23 || len(points) > 26 {
		t.Fatalf("%d points, body %v", len(points), body)
	}
	earliest := created.Add(lookback).Unix()
	for _, start := range f.starts {
		if start < earliest {
			t.Errorf("asked from %d, before %d", start, earliest)
		}
	}
}

func TestSeriesClusterHistory(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01")
	f.vm("106", "worker-b", "pve-01")
	h := seriesHandler(t, f, "")
	_, body := do(t, h.ClusterHistory, "/api/v1/cluster/history?namespace=team-a&name=ci&range=day", "argocd:team-a")
	times, _ := body["times"].([]any)
	ms, _ := body["machines"].([]any)
	if body["source"] != "prometheus" || len(times) != 120 || len(ms) != 3 {
		t.Fatalf("%d times, body %v", len(times), body)
	}
	for i, m := range ms[:2] {
		line := m.(map[string]any)
		if line["error"] != nil || line["cpuAvg"] != 0.25 || line["memAvg"] != float64(1) {
			t.Errorf("machine %d: %v %v %v", i, line["error"], line["cpuAvg"], line["memAvg"])
		}
	}
	if ms[2].(map[string]any)["error"] != "the machine has no VM yet" {
		t.Errorf("worker-new %v", ms[2])
	}
	// One query to identify and one per metric, for all machines together.
	if len(f.queries) != 1+len(clusterMetrics) {
		t.Errorf("queries %q", f.queries)
	}
}

// after the exporter pod was replaced, the series of the old and the new pod
// stand beside each other for some minutes.
func TestSeriesSurviveAReplacedExporter(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01", "instance", "192.0.2.1:9221", "cluster", "mgmt")
	f.vm("105", "worker-a", "pve-01", "instance", "192.0.2.2:9221", "cluster", "mgmt")
	f.node("pve-01", 1)
	f.node("pve-01", 1)
	// The new pod already knows a new tag.
	f.add("pve_guest_info", "qemu/105", 1, "name", "worker-a", "node", "pve-01", "tags", "k8s;new", "instance", "192.0.2.3:9221")
	h := seriesHandler(t, f, "")
	_, body := do(t, h.Cluster, clusterCI, "argocd:team-a")
	row := body["machines"].([]any)[0].(map[string]any)
	if row["error"] != nil || row["state"] != "running" || row["memoryBytes"] != float64(8<<30) || row["lock"] != "backup" {
		t.Errorf("row %v", row)
	}
	if tags, _ := row["tags"].([]any); len(tags) != 3 {
		t.Errorf("tags %v", row["tags"])
	}
}

// with the Proxmox API the views carry none of the fields of the series.
func TestProxmoxViewsUnchanged(t *testing.T) {
	h := newHandler(t, &fakePVE{uuid: map[int]string{105: uuid105}})
	for path, fn := range map[string]http.HandlerFunc{
		workerA: h.Machine, clusterCI: h.Cluster,
		workerA + "&range=day": h.History, clusterCI + "&range=day": h.ClusterHistory,
	} {
		w, _ := do(t, fn, path, "argocd:team-a")
		for _, k := range []string{`"source"`, `"haState"`, `"rootDiskBytes"`} {
			if strings.Contains(w.Body.String(), k) {
				t.Errorf("%s: %s in %s", path, k, w.Body)
			}
		}
	}
}
