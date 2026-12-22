package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// Sample is one row of a VM's rrddata. A value is nil where Proxmox recorded
// nothing, for example while the VM was off. CPU is a fraction of all vCPUs,
// memory is in bytes, network and disk are in bytes per second. The pressure
// values are the percentage of time in which some thread of the VM waited for
// the host's CPU, memory or disk. They and MemHost exist since Proxmox VE 9.
type Sample struct {
	Time      int64    `json:"time"`
	CPU       *float64 `json:"cpu"`
	Mem       *float64 `json:"mem"`
	MaxMem    *float64 `json:"maxmem"`
	NetIn     *float64 `json:"netin"`
	NetOut    *float64 `json:"netout"`
	DiskRead  *float64 `json:"diskread"`
	DiskWrite *float64 `json:"diskwrite"`
	MemHost   *float64 `json:"memhost"`
	WaitCPU   *float64 `json:"pressurecpusome"`
	WaitMem   *float64 `json:"pressurememorysome"`
	WaitDisk  *float64 `json:"pressureiosome"`
}

// How Proxmox combined the values of one step.
const (
	Average = "AVERAGE"
	Max     = "MAX"
)

// VMHistory reads the history Proxmox keeps for a VM. Proxmox stores them by
// VM ID, so after an ID was reused they can begin with another VM's values;
// the caller has to drop those.
func (c *Client) VMHistory(ctx context.Context, node string, vmid int, timeframe, cf string) ([]Sample, error) {
	if !validNode.MatchString(node) || vmid <= 0 {
		return nil, fmt.Errorf("invalid node %q or vmid %d", node, vmid)
	}
	var rows []Sample
	q := url.Values{"timeframe": {timeframe}, "cf": {cf}}
	if err := c.get(ctx, "nodes/"+node+"/qemu/"+strconv.Itoa(vmid)+"/rrddata", q, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
