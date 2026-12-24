package handler

import (
	"net/http"
	"slices"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

// clusterSteps is the width of one point of the cluster charts in seconds. All
// machines share these steps, so their lines share one time axis.
var clusterSteps = map[string]int64{"hour": 60, "day": 720, "week": 3600}

// MachineHistory is one line per chart. The values belong to the times of the
// ClusterHistoryView; nil is a gap.
type MachineHistory struct {
	Name string `json:"name"`
	// CPU is a fraction of the machine's vCPUs, Mem of its memory.
	CPU []*float64 `json:"cpu"`
	Mem []*float64 `json:"mem"`
	// The averages of all samples. The points do not weigh the same: a new
	// machine can have a single sample in its first one.
	CPUAvg *float64 `json:"cpuAvg"`
	MemAvg *float64 `json:"memAvg"`
	Error  string   `json:"error,omitempty"`
}

// ClusterHistoryView holds the charts of a Cluster API cluster.
type ClusterHistoryView struct {
	Range     string           `json:"range"`
	Times     []int64          `json:"times"`
	Machines  []MachineHistory `json:"machines"`
	Truncated bool             `json:"truncated,omitempty"`
	// Source is set when the data comes from Prometheus.
	Source string `json:"source,omitempty"`
}

// ClusterHistory handles GET /api/v1/cluster/history?namespace=&name=&range=.
// Every VM passes the same check as in the cluster view.
func (h *Handler) ClusterHistory(w http.ResponseWriter, r *http.Request) {
	r, cancel := withLimits(r)
	defer cancel()
	q := r.URL.Query()
	ns, name, timeframe := q.Get("namespace"), q.Get("name"), q.Get("range")
	if !h.auth.Authorize(w, r, ns, name) {
		return
	}
	step, ok := clusterSteps[timeframe]
	if !ok {
		WriteError(w, http.StatusBadRequest, "range must be hour, day or week")
		return
	}
	auditLog(r, "proxmox.cluster-history", ns, name)
	items, truncated, ok := h.clusterMachines(w, r, ns, name)
	if !ok {
		return
	}
	ctx := r.Context()
	out := ClusterHistoryView{Range: timeframe, Machines: make([]MachineHistory, len(items)), Truncated: truncated}
	if h.series != nil {
		h.series.clusterHistory(ctx, items, &out)
		WriteJSON(w, out)
		return
	}
	find := h.sharedFinder(ctx)
	rows := make([][]proxmox.Sample, len(items))
	eachMachine(len(items), func(i int) {
		out.Machines[i].Name = items[i].GetName()
		if ctx.Err() != nil {
			out.Machines[i].Error = outOfTime
			return
		}
		v, vm := h.identify(ctx, &items[i], find)
		if vm == nil {
			out.Machines[i].Error = v.Error
			return
		}
		got, err := h.pve.VMHistory(ctx, vm.res.Node, v.VMID, timeframe, proxmox.Average)
		if err != nil {
			out.Machines[i].Error = pveError(err, v)
			return
		}
		rows[i] = since(got, historyStart(&items[i], vm.cfg))
	})
	out.Times = align(rows, step, out.Machines)
	WriteJSON(w, out)
}

// align averages the rows of every machine into common steps, fills in the
// machines' values and returns the start of each step.
func align(rows [][]proxmox.Sample, step int64, machines []MachineHistory) []int64 {
	times := []int64{}
	for _, samples := range rows {
		for _, s := range samples {
			times = append(times, s.Time-s.Time%step)
		}
	}
	slices.Sort(times)
	times = slices.Compact(times)
	index := make(map[int64]int, len(times))
	for i, t := range times {
		index[t] = i
	}
	for m, samples := range rows {
		cpu, mem := newMeans(len(times)), newMeans(len(times))
		for _, s := range samples {
			i := index[s.Time-s.Time%step]
			if s.CPU != nil {
				cpu.add(i, *s.CPU)
			}
			if s.Mem != nil && s.MaxMem != nil && *s.MaxMem > 0 {
				mem.add(i, *s.Mem / *s.MaxMem)
			}
		}
		line := &machines[m]
		line.CPU, line.CPUAvg = cpu.values(), cpu.overall()
		line.Mem, line.MemAvg = mem.values(), mem.overall()
	}
	return times
}

// means averages values into slots.
type means struct {
	sum []float64
	n   []int
}

func newMeans(size int) means { return means{sum: make([]float64, size), n: make([]int, size)} }

func (m means) add(slot int, v float64) {
	m.sum[slot] += v
	m.n[slot]++
}

// values returns the average of each slot, nil for one without values.
func (m means) values() []*float64 {
	out := make([]*float64, len(m.sum))
	for i, n := range m.n {
		if n > 0 {
			v := m.sum[i] / float64(n)
			out[i] = &v
		}
	}
	return out
}

// overall returns the average of everything added, nil without values.
func (m means) overall() *float64 {
	var sum float64
	var n int
	for i := range m.n {
		sum += m.sum[i]
		n += m.n[i]
	}
	if n == 0 {
		return nil
	}
	sum /= float64(n)
	return &sum
}
