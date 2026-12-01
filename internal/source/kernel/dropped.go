package kernel

import (
	"regexp"
	"strconv"
)

// Dropped is the content of a kernel line that says that the kernel did
// not write some lines.
type Dropped struct {
	// Name is the text before "callbacks suppressed" in the message. It
	// is the name of the kernel function that writes the lines, for
	// example blk_print_req_error.
	Name string

	Lines string // which lines they are, in the words of the events, for example "I/O error"
	Count int    // number of lines that the kernel did not write
}

// droppedMessage matches the message that the kernel writes after it did
// not write some lines:
//
//	blk_print_req_error: 12 callbacks suppressed
//
// It has two groups: the name of the kernel function, and the number of
// lines.
var droppedMessage = regexp.MustCompile(`^(\w+): (\d+) callbacks suppressed$`)

// droppedLines lists the kernel functions that write the lines in
// blockErrors. The value says which lines the function writes, with the
// names that the events have in the field "to".
//
// nvme_ns_head_submit_bio writes the lines of two events: "I/O requeued"
// and "I/O failed".
//
// Many other kernel functions write the same message, for example
// net_ratelimit. They are not in the list, because their lines are never
// events.
var droppedLines = map[string]string{
	"nvme_ns_head_submit_bio": "I/O requeued or failed",
	"blk_print_req_error":     "I/O error",
	"nvme_log_error":          "command failed",
	"buffer_io_error":         "buffer I/O error",
}

// ParseDropped reads a kernel message that says that the kernel did not
// write some of the lines in blockErrors. It returns false for any other
// message.
//
// The kernel writes at most 10 lines from one function in 5 seconds. It
// does not write the other lines of that time, and counts them. With the
// first line that the function writes after the 5 seconds, the kernel also
// writes the count.
//
// The caller must know these limits of the count:
//
//   - It is for all block devices of the node. The message does not name
//     a device, so the lines can be about another volume, or about a disk
//     that Longhorn does not use.
//   - The time of the message is not the time of the lines. The lines are
//     earlier. They can be much earlier, if the function wrote nothing
//     for a long time.
//   - It can be too low. The kernel does not write the count of the last
//     5 seconds if the function writes no line after them. It also does
//     not count a line that it drops while another CPU writes one.
func ParseDropped(message string) (Dropped, bool) {
	m := droppedMessage.FindStringSubmatch(message)
	if m == nil {
		return Dropped{}, false
	}
	lines, ok := droppedLines[m[1]]
	if !ok {
		return Dropped{}, false
	}
	count, err := strconv.Atoi(m[2])
	if err != nil {
		// The number does not fit in an int. The kernel cannot write
		// such a number.
		return Dropped{}, false
	}
	return Dropped{Name: m[1], Lines: lines, Count: count}, true
}
