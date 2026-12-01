package spdk

import "strings"

// DataEngine is the data engine that spdk_tgt belongs to. Only the
// instance-manager of the v2 data engine runs an spdk_tgt.
const DataEngine = "v2"

// IsStart reports whether the line is the first line that spdk_tgt writes
// after its process starts:
//
//	[2026-10-30 01:51:41.504685] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization...
//
// spdk_tgt is not ready at that time. A log file keeps the lines of the
// processes before the last one, so it can have this line more than once.
func IsStart(line Line) bool {
	// The line has no function and no level. The space in the suffix
	// keeps out a text that ends with "reinitialization...".
	return line.Function == "" &&
		strings.HasPrefix(line.Message, "Starting SPDK ") &&
		strings.HasSuffix(line.Message, " initialization...")
}
