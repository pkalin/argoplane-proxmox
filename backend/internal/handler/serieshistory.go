package handler

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

// seriesRanges are the lengths of the ranges the tab offers.
var seriesRanges = map[string]time.Duration{"hour": time.Hour, "day": 24 * time.Hour, "week": 7 * 24 * time.Hour}

// lookback is how far back a query may reach for a value: the rate of a counter
// needs a few scrapes, and Prometheus itself looks back as far for a gauge.
const lookback = 5 * time.Minute

// rangeMetric is one value of a chart and the series it comes from.
type rangeMetric struct {
	series  string
	counter bool
	set     func(*proxmox.Sample, *float64)
}

var (
	cpuMetric    = rangeMetric{series: "pve_cpu_usage_ratio", set: func(s *proxmox.Sample, v *float64) { s.CPU = v }}
	memMetric    = rangeMetric{series: "pve_memory_usage_bytes", set: func(s *proxmox.Sample, v *float64) { s.Mem = v }}
	maxMemMetric = rangeMetric{series: "pve_memory_size_bytes", set: func(s *proxmox.Sample, v *float64) { s.MaxMem = v }}

	machineMetrics = []rangeMetric{
		cpuMetric, memMetric, maxMemMetric,
		{series: "pve_network_receive_bytes_total", counter: true, set: func(s *proxmox.Sample, v *float64) { s.NetIn = v }},
		{series: "pve_network_transmit_bytes_total", counter: true, set: func(s *proxmox.Sample, v *float64) { s.NetOut = v }},
		{series: "pve_disk_read_bytes_total", counter: true, set: func(s *proxmox.Sample, v *float64) { s.DiskRead = v }},
		{series: "pve_disk_written_bytes_total", counter: true, set: func(s *proxmox.Sample, v *float64) { s.DiskWrite = v }},
	}
	clusterMetrics = []rangeMetric{cpuMetric, memMetric, maxMemMetric}
)

// historyVM is an identified VM whose history is wanted.
type historyVM struct {
	vmid int
	name string
	// created is when the ProxmoxMachine came into being. An earlier VM can have
	// had the same ID, so nothing from before is shown.
	created time.Time
}

// expression asks for one value per VM. A sample counts only while the VM ID had
// the name of its machine, and a window that reaches back to another name of the
// ID is left out, because rate, avg and max have read its samples before the name
// is looked at. The join leaves out instance and job, and max joins the series a
// VM gets when the exporter is replaced, so that its line goes on.
func (s *seriesSource) expression(m rangeMetric, peak bool, step time.Duration, vms []historyVM) string {
	ids := make([]string, len(vms))
	for i, vm := range vms {
		ids[i] = guestID(vm.vmid)
	}
	value := m.series + s.selectorOf(prometheus.AnyOf("id", ids))
	// How far back a value reads: an instant selector looks back on its own.
	window := lookback
	switch {
	case m.counter:
		window = max(step, lookback)
		value = "rate(" + value + "[" + seconds(window) + "])"
	case peak:
		window = step
		value = "max_over_time(" + value + "[" + seconds(window) + "])"
	case step > time.Minute:
		window = step
		value = "avg_over_time(" + value + "[" + seconds(window) + "])"
	}
	// Each ID goes with the name of its own machine only.
	named, renamed := make([]string, len(vms)), make([]string, len(vms))
	for i, vm := range vms {
		id := prometheus.Equal("id", guestID(vm.vmid))
		named[i] = "pve_guest_info" + s.selectorOf(id, prometheus.Equal("name", vm.name))
		renamed[i] = "present_over_time(pve_guest_info" + s.selectorOf(id, prometheus.NotEqual("name", vm.name)) +
			"[" + seconds(window) + "])"
	}
	return "max by (id) (" + value + " and on (id, cluster) (" + strings.Join(named, " or ") + ")" +
		" unless on (id) (" + strings.Join(renamed, " or ") + "))"
}

func seconds(d time.Duration) string { return strconv.FormatInt(int64(d/time.Second), 10) + "s" }

// history reads the metrics of VMs, one query for each metric however many VMs
// there are. Each VM gets a row for every step since it was created, with gaps
// as nil values, and none when Prometheus has no value of it at all.
func (s *seriesSource) history(ctx context.Context, vms []historyVM, metrics []rangeMetric, peak bool,
	timeframe string, step time.Duration, now time.Time) ([][]proxmox.Sample, error) {
	width := int64(step / time.Second)
	end := now.Unix() - now.Unix()%width
	start := end - int64(seriesRanges[timeframe]/time.Second) + width
	// The first step whose lookback lies wholly after created, in the grid.
	first := func(created time.Time) int64 {
		if created.IsZero() {
			return start
		}
		t := created.Add(max(step, lookback)).Unix()
		return max(start, t+(width-t%width)%width)
	}
	from := end + width
	for _, vm := range vms {
		from = min(from, first(vm.created))
	}
	out := make([][]proxmox.Sample, len(vms))
	if from > end {
		return out, nil
	}

	found := make([][]prometheus.Series, len(metrics))
	errs := make([]error, len(metrics))
	eachMachine(len(metrics), func(i int) {
		found[i], errs[i] = s.prom.QueryRange(ctx, s.expression(metrics[i], peak, step, vms),
			time.Unix(from, 0), time.Unix(end, 0), step)
	})
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	rows := map[string]map[int64]*proxmox.Sample{}
	for i, m := range metrics {
		for _, series := range found[i] {
			id := series.Labels["id"]
			if rows[id] == nil {
				rows[id] = map[int64]*proxmox.Sample{}
			}
			for _, p := range series.Points {
				if rows[id][p.Time] == nil {
					rows[id][p.Time] = &proxmox.Sample{Time: p.Time}
				}
				m.set(rows[id][p.Time], &p.Value)
			}
		}
	}
	for i, vm := range vms {
		have := rows[guestID(vm.vmid)]
		since := first(vm.created)
		if len(have) == 0 || slices.Max(slices.Collect(maps.Keys(have))) < since {
			continue
		}
		for t := since; t <= end; t += width {
			row := proxmox.Sample{Time: t}
			if got := have[t]; got != nil {
				row = *got
			}
			out[i] = append(out[i], row)
		}
	}
	return out, nil
}

// machineHistory is the History of one machine read from Prometheus.
func (s *seriesSource) machineHistory(ctx context.Context, obj *unstructured.Unstructured, timeframe string) HistoryView {
	out := HistoryView{Range: timeframe, Source: sourcePrometheus, Points: []Point{}}
	views, matched := s.identify(ctx, []unstructured.Unstructured{*obj})
	if len(matched) == 0 {
		out.Error = views[0].Error
		return out
	}
	vm := []historyVM{{vmid: views[0].VMID, name: views[0].Name, created: obj.GetCreationTimestamp().Time}}
	// At most maxPoints in the range.
	step := max(time.Minute, seriesRanges[timeframe]/maxPoints)
	now := time.Now()
	got, err := s.history(ctx, vm, machineMetrics, false, timeframe, step, now)
	if err != nil {
		logFailure(err, "prometheus read of history failed", "namespace", views[0].Namespace, "name", views[0].Name)
		out.Error = queryFailed
		return out
	}
	rows := got[0]
	// An hour comes in single minutes, so it has no peaks to add.
	var peaks []proxmox.Sample
	if timeframe != "hour" {
		top, err := s.history(ctx, vm, []rangeMetric{cpuMetric}, true, timeframe, step, now)
		if err != nil {
			slog.Warn("prometheus read of peaks failed", "namespace", views[0].Namespace, "name", views[0].Name, "error", err)
		} else {
			peaks = matching(rows, top[0])
		}
	}
	out.Points, out.Stats = downsample(rows, peaks, maxPoints), summarize(rows, peaks)
	return out
}

// clusterHistory fills the charts of a cluster from Prometheus.
func (s *seriesSource) clusterHistory(ctx context.Context, items []unstructured.Unstructured, out *ClusterHistoryView) {
	out.Source = sourcePrometheus
	views, matched := s.identify(ctx, items)
	for i := range views {
		out.Machines[i].Name, out.Machines[i].Error = views[i].Name, views[i].Error
	}
	rows := make([][]proxmox.Sample, len(items))
	step := clusterSteps[out.Range]
	if len(matched) > 0 {
		vms := make([]historyVM, len(matched))
		for j, i := range matched {
			vms[j] = historyVM{vmid: views[i].VMID, name: views[i].Name, created: items[i].GetCreationTimestamp().Time}
		}
		got, err := s.history(ctx, vms, clusterMetrics, false, out.Range, time.Duration(step)*time.Second, time.Now())
		if err != nil {
			logFailure(err, "prometheus read of history failed", "namespace", views[matched[0]].Namespace,
				"machines", strings.Join(machineNames(vms), ","))
		}
		for j, i := range matched {
			if err != nil {
				out.Machines[i].Error = queryFailed
			} else {
				rows[i] = got[j]
			}
		}
	}
	out.Times = align(rows, step, out.Machines)
}

func machineNames(vms []historyVM) []string {
	out := make([]string, len(vms))
	for i, vm := range vms {
		out[i] = vm.name
	}
	return out
}
