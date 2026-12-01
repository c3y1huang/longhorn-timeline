package instancemanager

import (
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
)

// startMessage is the start of the first message that an instance-manager
// writes after its process starts.
const startMessage = "Storing process logs at path: "

// IsStart reports whether the line is the first line that an
// instance-manager writes after its process starts:
//
//	time="2026-10-30T02:16:48.420255946Z" level=info msg="Storing process logs at path: /var/log/instances" func=util.SetUpLogger file="log.go:62"
//
// The instance-manager writes it once, before it does anything else. The
// process is not ready at that time: it starts its servers after this
// line.
//
// A node file keeps the lines of the processes before the last one, so it
// can have this line more than once. A pod log starts with the container,
// so it has the line once.
func IsStart(e logline.Entry) bool {
	return strings.HasPrefix(e.Message, startMessage)
}
