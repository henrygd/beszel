package pve

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// vmDiskKey matches QEMU drive config keys. EFI vars and TPM state disks are
// excluded because they're tiny and not guest storage.
var vmDiskKey = regexp.MustCompile(`^(ide|sata|scsi|virtio)\d+$`)

// VMDiskSize returns the total provisioned size in bytes of a QEMU guest's
// disks from its /config response. CD-ROM drives and ISO images attached as
// disks are not counted. Proxmox's own maxdisk for a VM is only the size of the
// boot disk, which is misleading for VMs with several disks.
//
// Some disks, such as passthrough disks, may have no size in the config. They
// aren't included in total, and complete is false.
func VMDiskSize(config json.RawMessage) (total uint64, complete bool, err error) {
	var entries map[string]any
	if err := json.Unmarshal(config, &entries); err != nil {
		return 0, false, err
	}
	complete = true
	for key, value := range entries {
		drive, ok := value.(string)
		if !ok || !vmDiskKey.MatchString(key) {
			continue
		}
		if size, isDisk := vmDriveSize(drive); isDisk {
			total += size
			complete = complete && size > 0
		}
	}
	return total, complete, nil
}

// vmDriveSize returns the size of a drive spec such as
// "local-lvm:vm-100-disk-0,discard=on,size=32G", and whether it is a disk. The
// size is 0 if the spec doesn't include one.
func vmDriveSize(drive string) (size uint64, isDisk bool) {
	volume, opts, _ := strings.Cut(drive, ",")
	if volume == "none" || volume == "cdrom" || strings.Contains(volume, ":iso/") {
		return 0, false
	}
	for opt := range strings.SplitSeq(opts, ",") {
		key, val, _ := strings.Cut(opt, "=")
		switch key {
		case "media":
			if val == "cdrom" {
				return 0, false
			}
		case "size":
			size = parseDiskSize(val)
		}
	}
	return size, true
}

// parseDiskSize parses a Proxmox disk size such as "32G", "1450M" or "4096"
// (bytes). Suffixes are binary multiples.
func parseDiskSize(s string) uint64 {
	if s == "" {
		return 0
	}
	multiplier := 1.0
	switch s[len(s)-1] {
	case 'K', 'k':
		multiplier = 1 << 10
	case 'M', 'm':
		multiplier = 1 << 20
	case 'G', 'g':
		multiplier = 1 << 30
	case 'T', 't':
		multiplier = 1 << 40
	}
	if multiplier != 1 {
		s = s[:len(s)-1]
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return uint64(n * multiplier)
}
