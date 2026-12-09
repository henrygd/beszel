// Package hwnames gives PCI and USB devices readable names.
//
// Agents report bare vendor/device IDs; the hub looks the names up in the
// pci.ids and usb.ids databases (the hwdata package on most distributions).
// Keeping the databases on the hub keeps agents small and gives every agent the
// same names. Without the databases, devices simply keep their IDs.
package hwnames

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/henrygd/beszel/internal/entities/hardware"
	"github.com/henrygd/beszel/internal/hub/utils"
)

// searchDirs are the usual hwdata locations; HWDATA_DIR overrides them.
var searchDirs = []string{"/usr/share/hwdata", "/usr/share/misc", "/usr/share"}

// names maps "vendor" and "vendor:device" IDs (lowercase hex) to names.
// For pci.ids it also maps "class:XXXX" (class + subclass) and "class:XX" (class) to names.
type names map[string]string

var load = sync.OnceValues(func() (names, names) {
	dirs := searchDirs
	if dir, ok := utils.GetEnv("HWDATA_DIR"); ok {
		dirs = []string{dir}
	}
	return readFirst(dirs, "pci.ids"), readFirst(dirs, "usb.ids")
})

// Resolve fills the name fields of the inventory's PCI and USB devices.
func Resolve(inv *hardware.Inventory) {
	pci, usb := load()
	for i := range inv.PCI {
		d := &inv.PCI[i]
		d.VendorName = pci[d.Vendor]
		d.DeviceName = pci[d.Vendor+":"+d.Device]
		d.ClassName = className(pci, d.Class)
	}
	for i := range inv.USB {
		d := &inv.USB[i]
		d.VendorName = usb[d.Vendor]
		d.ProductName = usb[d.Vendor+":"+d.Product]
	}
}

func readFirst(dirs []string, file string) names {
	for _, dir := range dirs {
		// #nosec G304 -- dirs are the fixed hwdata locations or the operator's HWDATA_DIR
		f, err := os.Open(filepath.Join(dir, file))
		if err != nil {
			continue
		}
		db := parse(bufio.NewScanner(f))
		_ = f.Close() // read-only; nothing to flush
		return db
	}
	return names{}
}

// className names a 6-digit PCI class code by its subclass, or by its class when
// pci.ids lists no subclasses for it (e.g. 13 Non-Essential Instrumentation).
func className(pci map[string]string, class string) string {
	if len(class) < 4 {
		return ""
	}
	if name := pci["class:"+class[:4]]; name != "" {
		return name
	}
	return pci["class:"+class[:2]]
}

// parse reads the ids format: a top-level "vvvv  Vendor" line followed by
// tab-indented "dddd  Device" lines, and in pci.ids a "C cc  Class" section with
// tab-indented "ss  Subclass" lines. Deeper levels and other sections are skipped.
func parse(scanner *bufio.Scanner) names {
	out := names{}
	section, parent := "", ""
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		id, name, ok := strings.Cut(strings.TrimLeft(line, "\t"), "  ")
		if !ok {
			continue
		}
		switch depth := len(line) - len(strings.TrimLeft(line, "\t")); {
		case depth == 0 && strings.HasPrefix(id, "C "):
			section, parent = "class", strings.ToLower(id[2:])
			out["class:"+parent] = name
		case depth == 0 && len(id) == 4:
			section, parent = "vendor", strings.ToLower(id)
			out[parent] = name
		case depth == 0:
			section = "" // other sections (usb.ids AT, HID, ...)
		case depth == 1 && section == "vendor":
			out[parent+":"+strings.ToLower(id)] = name
		case depth == 1 && section == "class":
			out["class:"+parent+strings.ToLower(id)] = name
		}
	}
	return out
}
