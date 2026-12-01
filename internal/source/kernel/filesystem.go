package kernel

import (
	"regexp"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// deviceMapperPrefix is how the name of a device-mapper device starts, as
// in dm-0. For an attached volume, Longhorn puts such a device on top of
// the NVMe block device, and the filesystem is on the device-mapper device.
const deviceMapperPrefix = "dm-"

// filesystemDevice matches the name of a device that a filesystem of a
// Longhorn volume can be on: a device-mapper device, or an NVMe block
// device. Other devices, such as sda1, are not from Longhorn.
const filesystemDevice = deviceMapperPrefix + `\d+|` + blockDevice

// uuid matches the UUID of a filesystem.
const uuid = `[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`

// filesystemChanges lists the messages about a filesystem that become
// events. A filesystem writes them when its state changes, and when it
// cannot read or write the device.
//
// ext4:
//
//	EXT4-fs (dm-0): mounted filesystem 146e959b-a551-494a-b056-eab07eaf679e r/w with ordered data mode. Quota mode: none.
//	EXT4-fs (dm-0): unmounting filesystem 146e959b-a551-494a-b056-eab07eaf679e.
//	EXT4-fs (dm-0): re-mounted 146e959b-a551-494a-b056-eab07eaf679e ro. Quota mode: none.
//	EXT4-fs error (device dm-0): <function>:<line>: comm <program>: <text>
//	EXT4-fs error (device dm-0) in <function>:<line>: <text>
//	EXT4-fs warning (device dm-0): ext4_end_bio:368: I/O error 10 writing to inode 12 starting block 34)
//	EXT4-fs (dm-0): Remounting filesystem read-only
//	EXT4-fs (dm-0): resizing filesystem from 262144 to 524288 blocks
//	EXT4-fs (dm-0): resized filesystem to 524288
//
// An ext4 error line is about the data of the filesystem itself, such as
// its journal. A failed write of file data is a warning line, from the
// function ext4_end_bio. ext4 has warning lines for other reasons too, and
// they are events as well.
//
// ext4 writes the two resize lines when a mounted filesystem grows, for
// example after the expansion of a volume. The numbers are blocks of the
// filesystem, and not bytes. ext4 writes the "resized" line also after a
// resize that failed: the number is then the size that the filesystem has
// in the end, and a warning line before it has the error.
//
// The journal of ext4, which has no "EXT4-fs" in its line:
//
//	Aborting journal on device dm-0-8.
//	JBD2: I/O error when updating journal superblock for dm-0-8.
//	JBD2: previous I/O error detected for journal superblock update for dm-0-8.
//	JBD2: Detected IO errors -5 while flushing file data on dm-0-8
//	JBD2: journal transaction 1234 on dm-0-8 is corrupt.
//
// The number after the device name is the inode of the journal. The line
// has no such number when the journal is on a device of its own.
//
// The "previous I/O error" line says that an earlier write of the journal
// superblock failed: the journal found the mark of that failure when it
// wrote the superblock again. The "Detected IO errors" line has the error
// number. The pattern also takes the line without it, for older kernels.
//
// The journal has more lines that start with "JBD2:". The ones that do
// not name a device are left out, because the tool cannot tell which
// volume they are about.
//
// XFS:
//
//	XFS (dm-0): Mounting V5 Filesystem 146e959b-a551-494a-b056-eab07eaf679e
//	XFS (dm-0): Unmounting Filesystem 146e959b-a551-494a-b056-eab07eaf679e
//	XFS (dm-0): log I/O error -5
//	XFS (dm-0): metadata I/O error in "xfs_buf_ioend+0x1a5/0x4e0 [xfs]" at daddr 0x2 len 1 error 5
//	XFS (dm-0): Log I/O Error (0x2) detected at xlog_ioend_work+0x6e/0x70 [xfs] (fs/xfs/xfs_log.c:1245).  Shutting down filesystem.
//
// In the last line, the words at the start are the reason why XFS stops,
// for example "Log I/O Error" or "Block device removal".
//
// Each row has the filesystem type, a pattern for the message, and the
// value of the event field "to". The group named "device" is the name of
// the device. Any other named group is saved as an event field.
//
// The value of "to" follows the words of the line. ext4 writes its mount
// line after the mount, and XFS writes it before, so one is "mounted" and
// the other is "mounting". Both write the unmount line before the unmount.
//
// Kernels write some of these lines in more than one form. An old kernel
// leaves out the UUID. A new kernel leaves out the text after the first
// period, and in a re-mount line also the mode if the mode did not change.
//
// The patterns are from the kernel source: Linux 6.15 and 6.18, and the
// SUSE kernel of SLE 16. Only the ext4 mount line, the ext4 resize
// lines, and the first JBD2 line are tested against a real log.
var filesystemChanges = []struct {
	fs      string // filesystem type, or empty for the journal
	message *regexp.Regexp
	to      string
}{
	{"ext4", regexp.MustCompile(`^EXT4-fs \((?P<device>` + filesystemDevice + `)\): mounted filesystem(?: (?P<uuid>` + uuid + `))?(?: (?P<mode>ro|r/w))? (?P<journal>with \w+ data mode|without journal)\.(?: .*)?$`), "mounted"},
	{"ext4", regexp.MustCompile(`^EXT4-fs \((?P<device>` + filesystemDevice + `)\): unmounting filesystem(?: (?P<uuid>` + uuid + `))?\.$`), "unmounting"},
	{"ext4", regexp.MustCompile(`^EXT4-fs \((?P<device>` + filesystemDevice + `)\): re-mounted(?: (?P<uuid>` + uuid + `))?(?: (?P<mode>ro|r/w))?\.(?: .*)?$`), "re-mounted"},
	{"ext4", regexp.MustCompile(`^EXT4-fs error \(device (?P<device>` + filesystemDevice + `)\)(?::| in) (?P<function>\w+):\d+: (?P<message>.+)$`), "error"},
	{"ext4", regexp.MustCompile(`^EXT4-fs warning \(device (?P<device>` + filesystemDevice + `)\): (?P<function>\w+):\d+: (?P<message>.+)$`), "warning"},
	{"ext4", regexp.MustCompile(`^EXT4-fs \((?P<device>` + filesystemDevice + `)\): Remounting filesystem read-only$`), "read-only"},
	{"ext4", regexp.MustCompile(`^EXT4-fs \((?P<device>` + filesystemDevice + `)\): resizing filesystem from (?P<fromBlocks>\d+) to (?P<blocks>\d+) blocks$`), "resizing"},
	{"ext4", regexp.MustCompile(`^EXT4-fs \((?P<device>` + filesystemDevice + `)\): resized filesystem to (?P<blocks>\d+)$`), "resized"},

	{"", regexp.MustCompile(`^Aborting journal on device (?P<device>` + filesystemDevice + `)(?:-\d+)?\.$`), "journal aborted"},
	{"", regexp.MustCompile(`^JBD2: I/O error when updating journal superblock for (?P<device>` + filesystemDevice + `)(?:-\d+)?\.$`), "journal superblock write failed"},
	{"", regexp.MustCompile(`^JBD2: previous I/O error detected for journal superblock update for (?P<device>` + filesystemDevice + `)(?:-\d+)?\.$`), "journal superblock write failed earlier"},
	{"", regexp.MustCompile(`^JBD2: Detected IO errors (?:(?P<error>-?\d+) )?while flushing file data on (?P<device>` + filesystemDevice + `)(?:-\d+)?$`), "journal data flush failed"},
	{"", regexp.MustCompile(`^JBD2: journal transaction (?P<transaction>\d+) on (?P<device>` + filesystemDevice + `)(?:-\d+)? is corrupt\.$`), "journal transaction corrupt"},

	{"xfs", regexp.MustCompile(`^XFS \((?P<device>` + filesystemDevice + `)\): Mounting V\d+ Filesystem(?: (?P<uuid>` + uuid + `))?$`), "mounting"},
	{"xfs", regexp.MustCompile(`^XFS \((?P<device>` + filesystemDevice + `)\): Unmounting Filesystem(?: (?P<uuid>` + uuid + `))?$`), "unmounting"},
	{"xfs", regexp.MustCompile(`^XFS \((?P<device>` + filesystemDevice + `)\): log I/O error (?P<error>-?\d+)$`), "log I/O error"},
	{"xfs", regexp.MustCompile(`^XFS \((?P<device>` + filesystemDevice + `)\): metadata I/O error in "(?P<function>[^"]+)" at daddr (?P<daddr>0x[0-9a-f]+) len (?P<len>\d+) error (?P<error>-?\d+)$`), "metadata I/O error"},
	{"xfs", regexp.MustCompile(`^XFS \((?P<device>` + filesystemDevice + `)\): (?P<reason>.+) \(0x[0-9a-f]+\) detected at .+\. +Shutting down filesystem\.$`), "shut down"},
}

// filesystemChange reads a kernel line about a filesystem. It returns
// false if the line is not in filesystemChanges.
//
// The object of the event is the device that the filesystem is on, as the
// line names it, for example dm-0 or nvme1n1. The event has these fields:
//   - "to": the value in filesystemChanges.
//   - "fs": the filesystem type, "ext4" or "xfs". The lines about the
//     journal do not have it.
//   - The fields of the message, such as "uuid".
//   - "target" and "snapshot", as in the events of Match. The line does
//     not name the target, so they are in InferredFields.
//
// The Result is ResultNotLinked in two cases:
//   - The filesystem is on a device-mapper device, and the tool does not
//     know the name of that device at the time of the line. This is the
//     usual case for an attached volume when the Tracker has no
//     device-mapper devices. See SetDeviceMapperDevices.
//   - The filesystem is on an NVMe block device, and the tool does not
//     know which target the block device belongs to.
func (t *Tracker) filesystemChange(line Line) (event.Event, Result, bool) {
	for _, change := range filesystemChanges {
		groups := change.message.FindStringSubmatch(line.Message)
		if groups == nil {
			continue
		}

		device := ""
		fields := map[string]string{"to": change.to}
		if change.fs != "" {
			fields["fs"] = change.fs
		}
		for i, group := range change.message.SubexpNames() {
			switch {
			case group == "device":
				device = groups[i]
			case group != "" && groups[i] != "":
				fields[group] = groups[i]
			}
		}

		if strings.HasPrefix(device, deviceMapperPrefix) {
			e, result := t.eventOnDeviceMapperDevice(line, event.KindFilesystem, device, fields)
			return e, result, true
		}
		e, result := t.eventOnBlockDevice(line, event.KindFilesystem, device, fields)
		return e, result, true
	}
	return event.Event{}, ResultNone, false
}
