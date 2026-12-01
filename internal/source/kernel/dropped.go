package kernel

import (
	"regexp"
	"strconv"
)

// Dropped is the content of a kernel line that says that the kernel did
// not write some lines.
type Dropped struct {
	// Name is the text before "callbacks suppressed" in the message. It
	// is one of the names in droppedLines:
	//   - For the lines about failed I/O on a block device: the name of
	//     the kernel function that writes them, for example
	//     blk_print_req_error.
	//   - For the lines of a filesystem: a fixed text, for example
	//     "EXT4-fs error".
	Name string

	Lines string // which lines they are, in the words of the events, for example "I/O error"
	Count int    // number of lines that the kernel did not write
}

// droppedMessage matches the message that the kernel writes after it did
// not write some lines:
//
//	blk_print_req_error: 12 callbacks suppressed
//	EXT4-fs error: 12 callbacks suppressed
//
// It has two groups: the name, and the number of lines. The name can have
// spaces and a colon in it, as in "XFS: metadata IO error".
var droppedMessage = regexp.MustCompile(`^(.+): (\d+) callbacks suppressed$`)

// droppedLines lists the names that the kernel uses when it did not write
// some of the lines in blockErrors and in filesystemChanges. The value says
// which lines they are, with the names that the events have in the field
// "to".
//
// Some names stand for more than one event:
//   - nvme_ns_head_submit_bio: the events "I/O requeued" and "I/O failed".
//   - "EXT4-fs": every ext4 line that is not an error or a warning. Most
//     of these lines are not events. The events "mounted", "unmounting",
//     "re-mounted", and "read-only" are among them.
//   - "EXT4-fs mount" and "EXT4-fs unmount": the events "mounted" and
//     "unmounting". ext4 counts the dropped lines of both together, and
//     writes the count with the name of the line that comes next. So each
//     name stands for both events.
//
// ext4 also sends its mount and unmount lines through the limit of
// "EXT4-fs". The kernel can report a dropped mount line under either name.
//
// Three lines in filesystemChanges have no limit, and the kernel always
// writes them: the line of the journal, and the XFS lines "log I/O error"
// and "Shutting down filesystem".
//
// Many other parts of the kernel write the same message, for example
// net_ratelimit. They are not in the list, because their lines are never
// events.
var droppedLines = map[string]string{
	"nvme_ns_head_submit_bio": "I/O requeued or failed",
	"blk_print_req_error":     "I/O error",
	"nvme_log_error":          "command failed",
	"buffer_io_error":         "buffer I/O error",

	"EXT4-fs error":          "ext4 error",
	"EXT4-fs warning":        "ext4 warning",
	"EXT4-fs":                "ext4 message",
	"EXT4-fs mount":          "ext4 mount or unmount",
	"EXT4-fs unmount":        "ext4 mount or unmount",
	"XFS: metadata IO error": "XFS metadata I/O error",
}

// ParseDropped reads a kernel message that says that the kernel did not
// write some of the lines in blockErrors or in filesystemChanges. It
// returns false for any other message.
//
// The kernel limits how many lines of one kind it writes in a time. It
// does not write the other lines of that time, and counts them. With the
// first line of the kind that it writes after the time, the kernel also
// writes the count.
//
// The limit depends on the kind of line:
//   - Failed I/O on a block device: 10 lines in 5 seconds, for all block
//     devices of the node together.
//   - ext4 errors, ext4 warnings, and other ext4 lines: 10 lines in 5
//     seconds for each filesystem. An administrator can change it.
//   - ext4 mount and unmount lines: 64 lines in 30 seconds, for all ext4
//     filesystems of the node together.
//   - XFS metadata I/O errors: 10 lines in 30 seconds for each device of
//     a filesystem.
//
// The caller must know these limits of the count:
//
//   - It is for the whole node. The message does not name a device or a
//     filesystem, so the lines can be about another volume, or about a
//     disk or a filesystem that Longhorn does not use.
//   - The time of the message is not the time of the lines. The lines are
//     earlier. They can be much earlier, if the kernel wrote no line of
//     the kind for a long time.
//   - It can be too low. The kernel does not write the last count if it
//     writes no line of the kind after it. It also does not count a line
//     that it drops while another CPU writes one.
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
