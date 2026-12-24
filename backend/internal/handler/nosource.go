package handler

import (
	"context"
	"errors"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

var errNoVMSource = errors.New("no Proxmox API is configured, and VM data from Prometheus is not supported yet")

// NoVMSource is the VMReader of a backend without a Proxmox API: every machine
// shows what Kubernetes knows about it and why the VM is missing.
type NoVMSource struct{}

// FindVM fails, there is no VM source.
func (NoVMSource) FindVM(context.Context, int) (*proxmox.Resource, error) { return nil, errNoVMSource }

// VMs fails, there is no VM source.
func (NoVMSource) VMs(context.Context) ([]proxmox.Resource, error) { return nil, errNoVMSource }

// VMStatus fails, there is no VM source.
func (NoVMSource) VMStatus(context.Context, string, int) (*proxmox.Status, error) {
	return nil, errNoVMSource
}

// VMConfig fails, there is no VM source.
func (NoVMSource) VMConfig(context.Context, string, int) (map[string]any, error) {
	return nil, errNoVMSource
}

// VMHistory fails, there is no VM source.
func (NoVMSource) VMHistory(context.Context, string, int, string, string) ([]proxmox.Sample, error) {
	return nil, errNoVMSource
}
