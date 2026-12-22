package handler

import (
	"context"
	"slices"
	"testing"
)

// Role, group and addresses come from Kubernetes, so they are filled even for
// a machine that has no VM yet.
func TestViewFillsRoleGroupAndAddresses(t *testing.T) {
	addr := func(kind, value string) any { return map[string]any{"type": kind, "address": value} }
	cases := []struct {
		name         string
		labels       map[string]string
		addresses    []any
		controlPlane bool
		group        string
		want         []string
	}{
		{"control plane", map[string]string{controlPlaneLabel: "", controlPlaneNameLabel: "cp"},
			[]any{addr("Hostname", "cp-1"), addr("InternalIP", "192.0.2.10")}, true, "cp", []string{"192.0.2.10"}},
		{"worker", map[string]string{deploymentNameLabel: "md-0"},
			[]any{addr("InternalIP", "192.0.2.11"), addr("ExternalIP", "192.0.2.11"), addr("ExternalIP", "2001:db8::11")},
			false, "md-0", []string{"192.0.2.11", "2001:db8::11"}},
		{"no labels or addresses", nil, nil, false, "", nil},
		{"malformed address", nil, []any{"192.0.2.12"}, false, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := machine("team-a", "m", "ci", 0, "")
			obj.SetLabels(tc.labels)
			if tc.addresses != nil {
				obj.Object["status"].(map[string]any)["addresses"] = tc.addresses
			}
			v := (&Handler{}).view(context.Background(), obj, nil)
			if v.ControlPlane != tc.controlPlane || v.Group != tc.group || !slices.Equal(v.Addresses, tc.want) {
				t.Errorf("view = %+v", v)
			}
		})
	}
}
