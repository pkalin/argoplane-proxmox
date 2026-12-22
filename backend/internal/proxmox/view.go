package proxmox

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Disk is one disk line of a VM config, such as
// "scsi0: local-lvm:vm-105-disk-0,size=40G,discard=on".
type Disk struct {
	Slot      string `json:"slot"`
	Storage   string `json:"storage"`
	Volume    string `json:"volume"`
	SizeBytes int64  `json:"sizeBytes"`
}

var diskKey = regexp.MustCompile(`^(scsi|virtio|sata|ide|efidisk|tpmstate|unused)[0-9]+$`)

// Disks lists the disks of a VM config, skipping CD-ROM drives and empty slots.
func Disks(cfg map[string]any) []Disk {
	var disks []Disk
	for k, v := range cfg {
		if !diskKey.MatchString(k) {
			continue
		}
		s, ok := v.(string)
		if !ok || s == "" {
			continue
		}
		parts := strings.Split(s, ",")
		vol := parts[0]
		if vol == "none" || vol == "cdrom" {
			continue
		}
		d := Disk{Slot: k}
		cdrom := false
		for _, opt := range parts[1:] {
			key, val, _ := strings.Cut(opt, "=")
			switch key {
			case "media":
				cdrom = val == "cdrom"
			case "size":
				d.SizeBytes = parseSize(val)
			}
		}
		if cdrom {
			continue
		}
		if storage, volume, ok := strings.Cut(vol, ":"); ok {
			d.Storage, d.Volume = storage, volume
		} else {
			d.Volume = vol
		}
		disks = append(disks, d)
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].Slot < disks[j].Slot })
	return disks
}

// parseSize reads Proxmox sizes such as "40G", "512M", "4096K" or "1T".
// A bare number is bytes. Unparsable values give 0.
func parseSize(s string) int64 {
	if s == "" {
		return 0
	}
	mult := int64(1)
	switch s[len(s)-1] {
	case 'K', 'k':
		mult = 1 << 10
	case 'M', 'm':
		mult = 1 << 20
	case 'G', 'g':
		mult = 1 << 30
	case 'T', 't':
		mult = 1 << 40
	}
	if mult != 1 {
		s = s[:len(s)-1]
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0
	}
	return int64(f * float64(mult))
}

// SMBIOSUUID returns the uuid= field of the smbios1 config line, lowercased.
// CAPMOX sets the machine's providerID to proxmox://<this uuid>.
func SMBIOSUUID(cfg map[string]any) string {
	s, _ := cfg["smbios1"].(string)
	for _, opt := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(opt, "="); ok && k == "uuid" {
			return strings.ToLower(v)
		}
	}
	return ""
}

// Created returns the creation time in the meta config line, or the zero time.
func Created(cfg map[string]any) time.Time {
	s, _ := cfg["meta"].(string)
	for _, opt := range strings.Split(s, ",") {
		if v, ok := strings.CutPrefix(opt, "ctime="); ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				return time.Unix(n, 0)
			}
		}
	}
	return time.Time{}
}

// Int reads an integer config value that Proxmox may send as a number or a
// string. Missing or invalid values give def.
func Int(cfg map[string]any, key string, def int) int {
	switch v := cfg[key].(type) {
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// String reads a string config value.
func String(cfg map[string]any, key string) string {
	switch v := cfg[key].(type) {
	case string:
		return v
	case float64:
		return fmt.Sprint(v)
	}
	return ""
}
