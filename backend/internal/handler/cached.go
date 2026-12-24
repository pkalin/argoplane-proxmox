package handler

// What is read from Proxmox and Prometheus is kept for a short time. Responses
// are not: authorization and the ProxmoxMachine read happen on every request.

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkalin/argoplane-proxmox/backend/internal/cache"
	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

// UseCache makes the Handler keep its reads from Proxmox in c. Reads from
// Prometheus are kept by the Querier that Cached returns.
func (h *Handler) UseCache(c *cache.Cache) { h.cache = c }

// cacheKey joins the parts of a cache key. None of them holds the separator.
func cacheKey(parts ...string) string { return strings.Join(parts, "\x00") }

// A VM ID can pass to another VM within the time a read is kept. So a VM is
// only ever identified by a configuration that belongs to what is shown of it.

// vmReads is where identify gets a VM and its configuration from.
type vmReads struct {
	find   func(ctx context.Context, vmid int) (*proxmox.Resource, error)
	config func(ctx context.Context, res *proxmox.Resource, vmid int) (map[string]any, error)
}

// fresh reads both now, for a view that shows the live state.
func (h *Handler) fresh() vmReads {
	return vmReads{
		find: func(ctx context.Context, vmid int) (*proxmox.Resource, error) {
			rows, err := h.pve.VMs(ctx)
			if err != nil {
				return nil, err
			}
			return proxmox.Lookup(rows, vmid)
		},
		config: func(ctx context.Context, res *proxmox.Resource, vmid int) (map[string]any, error) {
			return h.pve.VMConfig(ctx, res.Node, vmid)
		},
	}
}

// listing is one read of the VM list, numbered.
type listing struct {
	rows []proxmox.Resource
	read int64
}

// kept reads both through the cache, for one request. The VM list is read once
// for all machines, when the first one needs it. A configuration is kept with the
// VM list it was read after, so the next list brings a new one.
func (h *Handler) kept(ctx context.Context) vmReads {
	list := sync.OnceValues(func() (listing, error) {
		return cache.Get(ctx, h.cache, "vms", func(ctx context.Context) (listing, int, error) {
			rows, err := h.pve.VMs(ctx)
			return listing{rows: rows, read: h.lists.Add(1)}, len(rows), err
		})
	})
	return vmReads{
		find: func(_ context.Context, vmid int) (*proxmox.Resource, error) {
			l, err := list()
			if err != nil {
				return nil, err
			}
			return proxmox.Lookup(l.rows, vmid)
		},
		config: func(ctx context.Context, res *proxmox.Resource, vmid int) (map[string]any, error) {
			l, err := list()
			if err != nil {
				return nil, err
			}
			k := cacheKey("config", strconv.FormatInt(l.read, 10), res.Node, strconv.Itoa(vmid), res.Name)
			return cache.Get(ctx, h.cache, k, func(ctx context.Context) (map[string]any, int, error) {
				cfg, err := h.pve.VMConfig(ctx, res.Node, vmid)
				return cfg, len(cfg), err
			})
		},
	}
}

// historyRead is the history of a VM and the configuration read after it.
type historyRead struct {
	rows []proxmox.Sample
	cfg  map[string]any
}

// vmHistory reads the history of an identified VM, with the configuration that
// tells whether the ID was still the machine's once the rows were read.
func (h *Handler) vmHistory(ctx context.Context, vm *identifiedVM, vmid int, timeframe, cf string) (historyRead, error) {
	node := vm.res.Node
	k := cacheKey("history", node, strconv.Itoa(vmid), vm.uuid, timeframe, cf)
	got, err := cache.Get(ctx, h.cache, k, func(ctx context.Context) (historyRead, int, error) {
		rows, err := h.pve.VMHistory(ctx, node, vmid, timeframe, cf)
		if err != nil {
			return historyRead{}, 0, err
		}
		cfg, err := h.pve.VMConfig(ctx, node, vmid)
		return historyRead{rows: rows, cfg: cfg}, len(rows) + len(cfg), err
	})
	if err == nil && proxmox.SMBIOSUUID(got.cfg) != vm.uuid {
		return historyRead{}, errOtherVM
	}
	return got, err
}

// cachedQuerier keeps the answers of a Querier.
type cachedQuerier struct {
	q Querier
	c *cache.Cache
}

// Cached returns a Querier that keeps the answers of q in c.
func Cached(q Querier, c *cache.Cache) Querier { return cachedQuerier{q: q, c: c} }

func (c cachedQuerier) Query(ctx context.Context, expr string) ([]prometheus.Series, error) {
	return cache.Get(ctx, c.c, cacheKey("query", expr), func(ctx context.Context) ([]prometheus.Series, int, error) {
		out, err := c.q.Query(ctx, expr)
		return out, sizeOf(out), err
	})
}

func (c cachedQuerier) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prometheus.Series, error) {
	k := cacheKey("range", expr, strconv.FormatInt(start.Unix(), 10), strconv.FormatInt(end.Unix(), 10), step.String())
	return cache.Get(ctx, c.c, k, func(ctx context.Context) ([]prometheus.Series, int, error) {
		out, err := c.q.QueryRange(ctx, expr, start, end, step)
		return out, sizeOf(out), err
	})
}

// sizeOf counts the series and points of an answer.
func sizeOf(series []prometheus.Series) int {
	n := len(series)
	for _, s := range series {
		n += len(s.Points)
	}
	return n
}
