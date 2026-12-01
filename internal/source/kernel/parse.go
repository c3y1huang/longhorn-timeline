package kernel

import (
	"regexp"
	"strings"
	"time"
)

// Line is one line that the kernel wrote to a system log.
type Line struct {
	Time    time.Time // when the line was written, in UTC
	Message string    // what the kernel wrote
}

// LineKind is the kind of a line in a system log. ParseLine returns it.
type LineKind int

const (
	// LineNotParsed is a line that ParseLine cannot read. The line does
	// not start with a time and a host name.
	LineNotParsed LineKind = iota

	// LineOtherProgram is a line from a program other than the kernel.
	// Most lines of a system log are of this kind.
	LineOtherProgram

	// LineKernel is a line from the kernel.
	LineKernel

	// LineRepeated is a line that replaces several kernel lines that
	// were all the same. The log program writes it to save space:
	//
	//	message repeated 9 times: [ block nvme0n1: no available path - failing I/O]
	//
	// ParseLine does not read the message inside the brackets. In the
	// bundles seen so far, that message is never about a device that
	// was connected or removed.
	LineRepeated
)

const (
	// kernelProgram comes after the host name in a line from the kernel.
	// The kernel has no process ID, so it is never kernel[123].
	kernelProgram = "kernel: "

	// repeatedLines is the start of the message in a LineRepeated line.
	repeatedLines = "message repeated "
)

// threadPrefix matches the thread or CPU number that some kernels write
// before the message, and the space after it:
//
//	[T1234] nvme nvme1: ...
//	[    C1] nvme nvme1: ...
//
// A message can also start with another bracket, such as [drm] or
// [Firmware Bug]. That bracket is part of the message, and the pattern
// does not match it.
var threadPrefix = regexp.MustCompile(`^\[ *[TC]\d+\] ?`)

// ParseLine reads one line of a system log and returns its kind.
//
// A line from the kernel looks like this:
//
//	2026-11-25T07:25:17.548123+00:00 node-1 kernel: [T1234] nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1", addr 10.42.1.21:20013
//
// It has four parts:
//  1. The time, in the format that parseTime reads.
//  2. The host name. ParseLine does not return it, because the path of
//     the log file already gives the node.
//  3. The program name, which is "kernel".
//  4. The message.
//
// For LineKernel and LineRepeated, ParseLine also returns the time and the
// message. It removes the thread prefix and the spaces at the start of the
// message. For LineOtherProgram, the returned Line has the time only. For
// LineNotParsed, it is empty.
func ParseLine(text string) (Line, LineKind) {
	stamp, rest, _ := strings.Cut(text, " ")
	t, ok := parseTime(stamp)
	if !ok {
		return Line{}, LineNotParsed
	}
	_, rest, ok = strings.Cut(rest, " ") // the host name
	if !ok {
		return Line{}, LineNotParsed
	}

	message, ok := strings.CutPrefix(rest, kernelProgram)
	if !ok {
		return Line{Time: t}, LineOtherProgram
	}
	if prefix := threadPrefix.FindStringIndex(message); prefix != nil {
		message = message[prefix[1]:]
	}
	line := Line{Time: t, Message: strings.TrimLeft(message, " ")}

	if strings.HasPrefix(line.Message, repeatedLines) {
		return line, LineRepeated
	}
	return line, LineKernel
}

// parseTime reads the time of a line and returns it in UTC.
//
// The time must be in the ISO format, which has the date, the time, and
// the offset from UTC:
//
//	2026-11-25T07:25:17.548123+00:00
//
// Some system logs write the time without the year. parseTime returns
// false for them:
//
//	Nov 25 07:25:17
//	Nov 25 07:25:17.548123
func parseTime(stamp string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// startsWithTime reports whether the line starts with a time in the ISO
// format.
func startsWithTime(text string) bool {
	stamp, _, _ := strings.Cut(text, " ")
	_, ok := parseTime(stamp)
	return ok
}
