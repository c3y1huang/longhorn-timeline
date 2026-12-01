package instancemanager

import (
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
)

// linePrefix is in front of the lines that the instance-manager writes.
const linePrefix = "[longhorn-instance-manager] "

// Parse splits an instance-manager log line into its parts.
//
// A line in the node file looks like this:
//
//	[longhorn-instance-manager] time="2026-11-25T07:24:39.5158Z" level=info msg="Creating device /dev/longhorn/vol-1 254:0" func=util.mknod file="device.go:248"
//
// A pod log has the container runtime's timestamp in front of each line.
// Parse skips that timestamp.
//
// One line at the start of each log has no prefix. Parse reads it too.
//
// Parse returns false if the line is in another format. That is normal:
// a pod log also contains the lines of the other programs in the
// container, such as SPDK and tgtd.
func Parse(text string) (logline.Entry, bool) {
	if rest, ok := strings.CutPrefix(text, linePrefix); ok {
		return logline.Parse(rest)
	}
	if _, afterTimestamp, ok := strings.Cut(text, " "); ok {
		if rest, ok := strings.CutPrefix(afterTimestamp, linePrefix); ok {
			return logline.Parse(rest)
		}
	}
	return logline.Parse(text)
}
