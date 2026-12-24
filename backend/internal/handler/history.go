package handler

import (
	"cmp"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

// historyRanges are the Proxmox timeframes the tab offers.
var historyRanges = []string{"hour", "day", "week"}

// maxPoints bounds a chart. Proxmox VE 9 returns a day as 1440 rows, more than
// the chart has pixels.
const maxPoints = 240

// Point is one point of the charts. A nil value is a gap.
type Point struct {
	Time int64    `json:"time"`
	CPU  *float64 `json:"cpu"`
	// CPUPeak is the highest value inside the step, which the average hides.
	CPUPeak   *float64 `json:"cpuPeak"`
	Mem       *float64 `json:"mem"`
	MaxMem    *float64 `json:"maxMem"`
	NetIn     *float64 `json:"netIn"`
	NetOut    *float64 `json:"netOut"`
	DiskRead  *float64 `json:"diskRead"`
	DiskWrite *float64 `json:"diskWrite"`
	// Since Proxmox VE 9: memory the VM takes on the host, and the percentage
	// of time it waited for the host's CPU, memory or disk.
	MemHost  *float64 `json:"memHost"`
	WaitCPU  *float64 `json:"waitCPU"`
	WaitMem  *float64 `json:"waitMem"`
	WaitDisk *float64 `json:"waitDisk"`
}

// Stats is the average and the maximum of one value.
type Stats struct {
	Avg float64 `json:"avg"`
	Max float64 `json:"max"`
}

// HistoryView holds the charts of one ProxmoxMachine.
type HistoryView struct {
	Range  string  `json:"range"`
	Points []Point `json:"points"`
	// Stats covers the whole range, by the name of the value in Point.
	Stats map[string]Stats `json:"stats,omitempty"`
	Error string           `json:"error,omitempty"`
	// Source is set when the data comes from Prometheus, which has no memory on
	// the host and no waiting times.
	Source string `json:"source,omitempty"`
}

// History handles GET /api/v1/machine/history?namespace=&name=&range= for a
// ProxmoxMachine. The VM passes the same check as in the machine view.
func (h *Handler) History(w http.ResponseWriter, r *http.Request) {
	r, cancel := withLimits(r)
	defer cancel()
	q := r.URL.Query()
	ns, name, timeframe := q.Get("namespace"), q.Get("name"), q.Get("range")
	if !h.auth.Authorize(w, r, ns, name) {
		return
	}
	if !slices.Contains(historyRanges, timeframe) {
		WriteError(w, http.StatusBadRequest, "range must be hour, day or week")
		return
	}
	auditLog(r, "proxmox.history", ns, name)
	obj, ok := h.machine(w, r, ns, name)
	if !ok {
		return
	}
	if h.series != nil {
		WriteJSON(w, h.series.machineHistory(r.Context(), obj, timeframe))
		return
	}
	out := HistoryView{Range: timeframe, Points: []Point{}}
	v, vm := h.identify(r.Context(), obj, h.pve.FindVM)
	if vm == nil {
		out.Error = v.Error
		WriteJSON(w, out)
		return
	}
	rows, err := h.pve.VMHistory(r.Context(), vm.res.Node, v.VMID, timeframe, proxmox.Average)
	if err != nil {
		out.Error = pveError(err, v)
		WriteJSON(w, out)
		return
	}
	// An hour comes in single minutes, so it has no peaks to add. The charts
	// are still useful without them.
	var peaks []proxmox.Sample
	if timeframe != "hour" {
		peaks, err = h.pve.VMHistory(r.Context(), vm.res.Node, v.VMID, timeframe, proxmox.Max)
		if err != nil {
			slog.Warn("proxmox read of peaks failed", "namespace", ns, "name", name, "vmid", v.VMID, "error", err)
		}
	}
	created := historyStart(obj, vm.cfg)
	rows = since(rows, created)
	peaks = matching(rows, peaks)
	out.Points, out.Stats = downsample(rows, peaks, maxPoints), summarize(rows, peaks)
	WriteJSON(w, out)
}

// historyStart is when the VM of a machine came into being, as far as known:
// the later of the ProxmoxMachine's creation and the creation time in the VM's
// config. A machine can wait for its VM while an earlier VM still has the ID.
func historyStart(obj *unstructured.Unstructured, cfg map[string]any) time.Time {
	start := obj.GetCreationTimestamp().Time
	if vm := proxmox.Created(cfg); vm.After(start) {
		return vm
	}
	return start
}

// since drops the rows that reach back before the VM existed. Proxmox keeps
// history by VM ID, so those can belong to an earlier VM with the same ID. A
// row averages one step, so the first one kept starts after created.
func since(rows []proxmox.Sample, created time.Time) []proxmox.Sample {
	if created.IsZero() {
		return rows
	}
	if len(rows) < 2 {
		return nil // a single row does not tell how far back it reaches
	}
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b proxmox.Sample) int { return cmp.Compare(a.Time, b.Time) })
	first := created.Unix() + rows[1].Time - rows[0].Time
	i, _ := slices.BinarySearchFunc(rows, first, func(s proxmox.Sample, t int64) int { return cmp.Compare(s.Time, t) })
	return rows[i:]
}

// matching keeps the peaks recorded for the same times as the rows. The two come
// from separate reads, so the peaks can already hold a newer one.
func matching(rows, peaks []proxmox.Sample) []proxmox.Sample {
	times := make(map[int64]bool, len(rows))
	for _, s := range rows {
		times[s.Time] = true
	}
	return slices.DeleteFunc(slices.Clone(peaks), func(s proxmox.Sample) bool { return !times[s.Time] })
}

// downsample averages neighbouring rows until at most limit points are left. A
// point's CPU peak is the highest value peaks has for the times of its rows.
func downsample(rows, peaks []proxmox.Sample, limit int) []Point {
	size := (len(rows) + limit - 1) / limit
	out := make([]Point, 0, limit)
	if size == 0 {
		return out
	}
	peakAt := make(map[int64]proxmox.Sample, len(peaks))
	for _, s := range peaks {
		peakAt[s.Time] = s
	}
	for chunk := range slices.Chunk(rows, size) {
		var chunkPeaks []proxmox.Sample
		for _, s := range chunk {
			chunkPeaks = append(chunkPeaks, peakAt[s.Time])
		}
		mean := func(key string) *float64 { return average(chunk, metrics[key]) }
		out = append(out, Point{
			Time: chunk[0].Time, CPU: mean("cpu"), CPUPeak: highest(chunkPeaks, metrics["cpu"]),
			Mem: mean("mem"), MaxMem: mean("maxMem"), MemHost: mean("memHost"),
			NetIn: mean("netIn"), NetOut: mean("netOut"), DiskRead: mean("diskRead"), DiskWrite: mean("diskWrite"),
			WaitCPU: mean("waitCPU"), WaitMem: mean("waitMem"), WaitDisk: mean("waitDisk"),
		})
	}
	return out
}

type metric func(proxmox.Sample) *float64

// metrics reads the values of a row by their name in Point.
var metrics = map[string]metric{
	"cpu":       func(s proxmox.Sample) *float64 { return s.CPU },
	"mem":       func(s proxmox.Sample) *float64 { return s.Mem },
	"maxMem":    func(s proxmox.Sample) *float64 { return s.MaxMem },
	"memHost":   func(s proxmox.Sample) *float64 { return s.MemHost },
	"netIn":     func(s proxmox.Sample) *float64 { return s.NetIn },
	"netOut":    func(s proxmox.Sample) *float64 { return s.NetOut },
	"diskRead":  func(s proxmox.Sample) *float64 { return s.DiskRead },
	"diskWrite": func(s proxmox.Sample) *float64 { return s.DiskWrite },
	"waitCPU":   func(s proxmox.Sample) *float64 { return s.WaitCPU },
	"waitMem":   func(s proxmox.Sample) *float64 { return s.WaitMem },
	"waitDisk":  func(s proxmox.Sample) *float64 { return s.WaitDisk },
}

// summarize takes average and maximum from the rows Proxmox returned, because
// the points of the charts have lost short spikes. A metric without values is
// left out.
func summarize(rows, peaks []proxmox.Sample) map[string]Stats {
	out := map[string]Stats{}
	for key, get := range metrics {
		avg, top := average(rows, get), highest(rows, get)
		if avg == nil {
			continue
		}
		if p := highest(peaks, get); p != nil && *p > *top {
			top = p
		}
		out[key] = Stats{Avg: *avg, Max: *top}
	}
	return out
}

func average(rows []proxmox.Sample, get metric) *float64 {
	var sum float64
	var n int
	for _, s := range rows {
		if v := get(s); v != nil {
			sum += *v
			n++
		}
	}
	if n == 0 {
		return nil
	}
	sum /= float64(n)
	return &sum
}

func highest(rows []proxmox.Sample, get metric) *float64 {
	var top *float64
	for _, s := range rows {
		if v := get(s); v != nil && (top == nil || *v > *top) {
			top = v
		}
	}
	return top
}
