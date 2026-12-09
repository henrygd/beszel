package hwnames

import (
	"bufio"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const sample = `# comment
1022  Advanced Micro Devices, Inc. [AMD]
	1452  Family 17h (Models 00h-1fh) PCIe Dummy Host Bridge
		1022 1452  subsystem line is skipped
10de  NVIDIA Corporation
	2484  GA104 [GeForce RTX 3070]
C 03  Display controller
	00  VGA compatible controller
		00  VGA controller
C 13  Non-Essential Instrumentation
AT 0001  usb.ids-only section is skipped
`

func TestParse(t *testing.T) {
	n := parse(bufio.NewScanner(strings.NewReader(sample)))
	assert.Equal(t, "NVIDIA Corporation", n["10de"])
	assert.Equal(t, "GA104 [GeForce RTX 3070]", n["10de:2484"])
	assert.Equal(t, "Family 17h (Models 00h-1fh) PCIe Dummy Host Bridge", n["1022:1452"])
	assert.Equal(t, "VGA compatible controller", n["class:0300"])
	assert.Equal(t, "Display controller", n["class:03"])
	assert.Len(t, n, 7)
}

func TestClassName(t *testing.T) {
	n := parse(bufio.NewScanner(strings.NewReader(sample)))
	assert.Equal(t, "VGA compatible controller", className(n, "030000"))
	assert.Equal(t, "Non-Essential Instrumentation", className(n, "130000"), "class without subclasses")
	assert.Equal(t, "Display controller", className(n, "038000"), "unlisted subclass")
	assert.Equal(t, "", className(n, "ff0000"))
	assert.Equal(t, "", className(n, "03"))
}
