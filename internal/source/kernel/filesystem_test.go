package kernel

import (
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

const fsUUID = "146e959b-a551-494a-b056-eab07eaf679e"

// filesystemEvent is a step that wants an event about a filesystem of
// vol-1.
func filesystemEvent(message, device string, fields map[string]string) step {
	fields["target"] = "vol-1"
	return step{
		message: message, want: ResultEvent, kind: event.KindFilesystem, device: device,
		fields: fields, inferred: []string{"target"},
	}
}

// The block device of vol-1 is nvme1n1. See vol1Connected.
func TestTrackerFilesystemChanges(t *testing.T) {
	run(t, append(vol1Connected(),
		filesystemEvent("EXT4-fs (nvme1n1): mounted filesystem "+fsUUID+" r/w with ordered data mode. Quota mode: none.", "nvme1n1",
			map[string]string{"to": "mounted", "fs": "ext4", "uuid": fsUUID, "mode": "r/w", "journal": "with ordered data mode"}),
		filesystemEvent("EXT4-fs (nvme1n1): unmounting filesystem "+fsUUID+".", "nvme1n1",
			map[string]string{"to": "unmounting", "fs": "ext4", "uuid": fsUUID}),
		filesystemEvent("EXT4-fs (nvme1n1): re-mounted "+fsUUID+" ro. Quota mode: none.", "nvme1n1",
			map[string]string{"to": "re-mounted", "fs": "ext4", "uuid": fsUUID, "mode": "ro"}),
		filesystemEvent("EXT4-fs error (device nvme1n1): ext4_find_entry:1683: inode #2: comm ls: reading directory lblock 0", "nvme1n1",
			map[string]string{"to": "error", "fs": "ext4", "function": "ext4_find_entry", "message": "inode #2: comm ls: reading directory lblock 0"}),
		filesystemEvent("EXT4-fs error (device nvme1n1) in ext4_reserve_inode_write:5792: Journal has aborted", "nvme1n1",
			map[string]string{"to": "error", "fs": "ext4", "function": "ext4_reserve_inode_write", "message": "Journal has aborted"}),
		filesystemEvent("EXT4-fs warning (device nvme1n1): ext4_end_bio:368: I/O error 10 writing to inode 12 starting block 34)", "nvme1n1",
			map[string]string{"to": "warning", "fs": "ext4", "function": "ext4_end_bio", "message": "I/O error 10 writing to inode 12 starting block 34)"}),
		filesystemEvent("EXT4-fs (nvme1n1): Remounting filesystem read-only", "nvme1n1",
			map[string]string{"to": "read-only", "fs": "ext4"}),
		filesystemEvent("EXT4-fs (nvme1n1): resizing filesystem from 262144 to 524288 blocks", "nvme1n1",
			map[string]string{"to": "resizing", "fs": "ext4", "fromBlocks": "262144", "blocks": "524288"}),
		filesystemEvent("EXT4-fs (nvme1n1): resized filesystem to 524288", "nvme1n1",
			map[string]string{"to": "resized", "fs": "ext4", "blocks": "524288"}),

		// The line of the journal has the inode of the journal after the
		// device name. The object of the event is the device.
		filesystemEvent("Aborting journal on device nvme1n1-8.", "nvme1n1",
			map[string]string{"to": "journal aborted"}),
		filesystemEvent("JBD2: I/O error when updating journal superblock for nvme1n1-8.", "nvme1n1",
			map[string]string{"to": "journal superblock write failed"}),
		filesystemEvent("JBD2: previous I/O error detected for journal superblock update for nvme1n1-8.", "nvme1n1",
			map[string]string{"to": "journal superblock write failed earlier"}),
		filesystemEvent("JBD2: Detected IO errors -5 while flushing file data on nvme1n1-8", "nvme1n1",
			map[string]string{"to": "journal data flush failed", "error": "-5"}),
		filesystemEvent("JBD2: journal transaction 1234 on nvme1n1-8 is corrupt.", "nvme1n1",
			map[string]string{"to": "journal transaction corrupt", "transaction": "1234"}),

		filesystemEvent("XFS (nvme1n1): Mounting V5 Filesystem "+fsUUID, "nvme1n1",
			map[string]string{"to": "mounting", "fs": "xfs", "uuid": fsUUID}),
		filesystemEvent("XFS (nvme1n1): Unmounting Filesystem "+fsUUID, "nvme1n1",
			map[string]string{"to": "unmounting", "fs": "xfs", "uuid": fsUUID}),
		filesystemEvent("XFS (nvme1n1): log I/O error -5", "nvme1n1",
			map[string]string{"to": "log I/O error", "fs": "xfs", "error": "-5"}),
		filesystemEvent(`XFS (nvme1n1): metadata I/O error in "xfs_buf_ioend+0x1a5/0x4e0 [xfs]" at daddr 0x2 len 1 error 5`, "nvme1n1",
			map[string]string{"to": "metadata I/O error", "fs": "xfs", "function": "xfs_buf_ioend+0x1a5/0x4e0 [xfs]", "daddr": "0x2", "len": "1", "error": "5"}),
		filesystemEvent("XFS (nvme1n1): Log I/O Error (0x2) detected at xlog_ioend_work+0x6e/0x70 [xfs] (fs/xfs/xfs_log.c:1245).  Shutting down filesystem.", "nvme1n1",
			map[string]string{"to": "shut down", "fs": "xfs", "reason": "Log I/O Error"}),
		filesystemEvent("XFS (nvme1n1): Block device removal (0x20) detected at xfs_fs_shutdown+0x12/0x20 [xfs] (fs/xfs/xfs_super.c:1160).  Shutting down filesystem.", "nvme1n1",
			map[string]string{"to": "shut down", "fs": "xfs", "reason": "Block device removal"}),
	))
}

// Kernels write the mount, unmount, and re-mount lines in more than one
// form.
func TestTrackerFilesystemLineForms(t *testing.T) {
	run(t, append(vol1Connected(),
		// A filesystem on a partition, mounted read-only, without a journal.
		filesystemEvent("EXT4-fs (nvme1n1p1): mounted filesystem "+fsUUID+" ro without journal. Quota mode: none.", "nvme1n1p1",
			map[string]string{"to": "mounted", "fs": "ext4", "uuid": fsUUID, "mode": "ro", "journal": "without journal"}),

		// An old kernel: no UUID and no mode.
		filesystemEvent("EXT4-fs (nvme1n1): mounted filesystem with ordered data mode. Opts: (null). Quota mode: none.", "nvme1n1",
			map[string]string{"to": "mounted", "fs": "ext4", "journal": "with ordered data mode"}),
		filesystemEvent("EXT4-fs (nvme1n1): unmounting filesystem.", "nvme1n1",
			map[string]string{"to": "unmounting", "fs": "ext4"}),
		filesystemEvent("XFS (nvme1n1): Mounting V5 Filesystem", "nvme1n1",
			map[string]string{"to": "mounting", "fs": "xfs"}),

		// A new kernel: no text after the period, and the mode only if it
		// changed.
		filesystemEvent("EXT4-fs (nvme1n1): re-mounted "+fsUUID+" r/w.", "nvme1n1",
			map[string]string{"to": "re-mounted", "fs": "ext4", "uuid": fsUUID, "mode": "r/w"}),
		filesystemEvent("EXT4-fs (nvme1n1): re-mounted "+fsUUID+".", "nvme1n1",
			map[string]string{"to": "re-mounted", "fs": "ext4", "uuid": fsUUID}),

		// The journal is on a device of its own, so the line has no inode.
		filesystemEvent("Aborting journal on device nvme1n1.", "nvme1n1",
			map[string]string{"to": "journal aborted"}),
		filesystemEvent("Aborting journal on device nvme1n1p1-8.", "nvme1n1p1",
			map[string]string{"to": "journal aborted"}),
		filesystemEvent("JBD2: I/O error when updating journal superblock for nvme1n1.", "nvme1n1",
			map[string]string{"to": "journal superblock write failed"}),

		// An older kernel: no error number.
		filesystemEvent("JBD2: Detected IO errors while flushing file data on nvme1n1-8", "nvme1n1",
			map[string]string{"to": "journal data flush failed"}),
	))
}

// The kernel log does not say which volume a device-mapper device belongs
// to, and the tracker has no device-mapper devices. The first line is from
// a real log.
func TestTrackerFilesystemNotLinked(t *testing.T) {
	run(t, append(vol1Connected(),
		step{message: "EXT4-fs (dm-0): mounted filesystem 146e959b-a551-494a-b056-eab07eaf679e r/w with ordered data mode. Quota mode: none.", want: ResultNotLinked},
		step{message: "EXT4-fs warning (device dm-0): ext4_end_bio:368: I/O error 10 writing to inode 12 starting block 34)", want: ResultNotLinked},
		step{message: "EXT4-fs (dm-12): Remounting filesystem read-only", want: ResultNotLinked},
		step{message: "EXT4-fs (dm-0): resizing filesystem from 262144 to 524288 blocks", want: ResultNotLinked},
		step{message: "Aborting journal on device dm-0-8.", want: ResultNotLinked},
		step{message: "JBD2: I/O error when updating journal superblock for dm-0-8.", want: ResultNotLinked},
		step{message: "XFS (dm-1): log I/O error -5", want: ResultNotLinked},

		// nvme0 is a local disk. No line connects it.
		step{message: "EXT4-fs (nvme0n1p2): Remounting filesystem read-only", want: ResultNotLinked},
	))
}

func TestTrackerFilesystemOtherLines(t *testing.T) {
	run(t, append(vol1Connected(),
		// The block device of another volume.
		step{message: "EXT4-fs (nvme3n1): Remounting filesystem read-only"},
		step{message: "Aborting journal on device nvme3n1-8."},

		// Devices that are not from Longhorn.
		step{message: "EXT4-fs (sda1): Remounting filesystem read-only"},
		step{message: "XFS (xvda3): log I/O error -5"},
		step{message: "Aborting journal on device sda1-8."},
		step{message: "BTRFS info (device xvda3): enabling ssd optimizations"},

		// Lines that are not in filesystemChanges.
		step{message: "EXT4-fs (nvme1n1): recovery complete"},
		step{message: "EXT4-fs (nvme1n1): mounted filesystem"},
		step{message: "XFS (nvme1n1): Ending clean mount"},
		step{message: "Aborting journal on device nvme1n1-8. Again."},

		// Other lines that start with "JBD2:".
		step{message: "JBD2: recovery failed"},
		step{message: "JBD2: I/O error when updating journal superblock for nvme1n1-8. Again."},
	))
}

// The pattern for the line of the journal takes off the inode, and nothing
// else: dm-10 without an inode must not become dm.
func TestJournalDevice(t *testing.T) {
	var journal = filesystemChanges[0].message
	for _, change := range filesystemChanges {
		if change.to == "journal aborted" {
			journal = change.message
		}
	}

	tests := []struct{ name, want string }{
		{"dm-0-8", "dm-0"},
		{"dm-10-8", "dm-10"},
		{"dm-10", "dm-10"},
		{"nvme1n1-8", "nvme1n1"},
		{"nvme1n1p2-8", "nvme1n1p2"},
		{"nvme1n1", "nvme1n1"},
	}
	for _, tt := range tests {
		m := journal.FindStringSubmatch("Aborting journal on device " + tt.name + ".")
		if m == nil {
			t.Errorf("%s: the pattern does not match", tt.name)
			continue
		}
		if got := m[journal.SubexpIndex("device")]; got != tt.want {
			t.Errorf("%s: device = %q, want %q", tt.name, got, tt.want)
		}
	}
}
