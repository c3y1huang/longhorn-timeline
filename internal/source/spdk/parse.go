package spdk

import (
	"regexp"
	"time"
)

// Line is one line that spdk_tgt wrote to its log.
type Line struct {
	// Time is when the line was written. The line has the local time of
	// the instance-manager container, with no offset from UTC. The
	// container runs in UTC in every bundle seen so far, so ParseLine
	// reads the time as UTC.
	Time time.Time

	// Level is how serious the line is: ERROR, WARNING, NOTICE, INFO, or
	// DEBUG. It is empty for a line that has only a time and a text.
	Level string

	// Function is the C function that wrote the line. It is empty for a
	// line that has only a time and a text.
	Function string

	Message string // what spdk_tgt wrote
}

// timeLayout is the format of the time at the start of a line.
const timeLayout = "2006-01-02 15:04:05.000000"

// lineStart matches the time at the start of a line. It has two groups:
// the time, and the rest of the line.
var lineStart = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{6})\] (.*)$`)

// lineOrigin matches what most lines have between the time and the
// message: the C source file, the line number in it, the function, and the
// level. It has three groups: the function, the level, and the message.
var lineOrigin = regexp.MustCompile(`^\S+: *\d+:(\w+): \*([A-Z]+)\*: (.*)$`)

// ParseLine reads one line of an spdk_tgt log. It returns false for a line
// that does not start with a time.
//
// Most lines look like this:
//
//	[2026-10-30 02:34:03.282877] bdev_nvme.c:2428:bdev_nvme_reset_ctrlr_complete: *ERROR*: [nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.
//
// After the time come the C source file, the line number in it, the
// function, the level, and the message. The source file can be a path,
// and the line number can have spaces in front of it:
//
//	[2026-12-01 00:41:34.013168] /usr/src/spdk/include/spdk_internal/nvme_tcp.h: 420:nvme_tcp_read_data: *ERROR*: spdk_sock_recv() failed, rc -111: Connection refused
//
// A few lines have only a time and a text. The whole text is then the
// message:
//
//	[2026-10-30 01:51:41.504685] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization...
//
// The log also has lines with no time: empty lines, and the JSON text of
// an answer that spdk_tgt prints. They say nothing about a volume.
func ParseLine(text string) (Line, bool) {
	m := lineStart.FindStringSubmatch(text)
	if m == nil {
		return Line{}, false
	}
	t, err := time.Parse(timeLayout, m[1])
	if err != nil {
		// The digits are there, but they are not a date, for example
		// month 13.
		return Line{}, false
	}

	line := Line{Time: t, Message: m[2]}
	if origin := lineOrigin.FindStringSubmatch(m[2]); origin != nil {
		line.Function, line.Level, line.Message = origin[1], origin[2], origin[3]
	}
	return line, true
}
