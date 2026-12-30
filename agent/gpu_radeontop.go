package agent

import (
	"regexp"
	"strconv"
)

// radeontopCmd is the radeontop executable, used as the GPU_COLLECTOR name too.
const radeontopCmd string = "radeontop"

// radeontopGpuRe captures the overall GPU utilization from one radeontop dump line,
// for example "1647208054.62: bus 05, gpu 0.83%, ee 0.00%, vgt 0.00%, ...".
var radeontopGpuRe = regexp.MustCompile(`\bgpu ([0-9]+(?:\.[0-9]+)?)%`)

// parseRadeontopUsage extracts the overall GPU utilization from one radeontop dump line.
//
// Inputs: line, a single line of `radeontop -d -` output.
// Outputs: the utilization in percent and true when the line is a data line within 0-100;
// 0 and false for headers, blank lines or anything that does not carry a gpu field.
func parseRadeontopUsage(line string) (float64, bool) {
	m := radeontopGpuRe.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v < 0 || v > 100 {
		return 0, false
	}
	return v, true
}
