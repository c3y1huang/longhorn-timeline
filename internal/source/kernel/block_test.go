package kernel

import (
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// vol1Connected connects nvme1 and then nvme2 to vol-1, and nvme3 to
// res-vol-1. The block device of vol-1 is nvme1n1, and the block device of
// res-vol-1 is nvme3n1.
func vol1Connected() []step {
	return []step{
		{
			message: connected("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields:   map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
			inferred: []string{"subsystem"},
		},
		{
			message: connected("nvme2", "volume-vol-1"), want: ResultEvent, device: "nvme2",
			fields:   map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
			inferred: []string{"subsystem"},
		},
		{message: connected("nvme3", "volume-res-vol-1")},
	}
}

// blockEvent is a step that wants an event about a block device of vol-1.
func blockEvent(message, device string, fields map[string]string) step {
	fields["target"] = "vol-1"
	return step{
		message: message, want: ResultEvent, kind: event.KindBlockDevice, device: device,
		fields: fields, inferred: []string{"target"},
	}
}

func TestTrackerBlockErrors(t *testing.T) {
	run(t, append(vol1Connected(),
		blockEvent("block nvme1n1: no usable path - requeuing I/O", "nvme1n1",
			map[string]string{"to": "I/O requeued"}),
		blockEvent("block nvme1n1: no available path - failing I/O", "nvme1n1",
			map[string]string{"to": "I/O failed"}),

		// The block layer names the block device of one device, here nvme2.
		blockEvent("recoverable transport error, dev nvme1c2n1, sector 2048 op 0x1:(WRITE) flags 0x8800 phys_seg 1 prio class 2", "nvme1c2n1",
			map[string]string{"to": "I/O error", "error": "recoverable transport", "sector": "2048", "op": "WRITE"}),
		blockEvent("I/O error, dev nvme1n1, sector 0 op 0x0:(READ) flags 0x0 phys_seg 1 prio class 0", "nvme1n1",
			map[string]string{"to": "I/O error", "error": "I/O", "sector": "0", "op": "READ"}),
		blockEvent("critical medium error, dev nvme1c1n1, sector 8 op 0x9:(WRITE_ZEROES) flags 0x0 phys_seg 0 prio class 2", "nvme1c1n1",
			map[string]string{"to": "I/O error", "error": "critical medium", "sector": "8", "op": "WRITE_ZEROES"}),

		blockEvent("nvme1c2n1: Read(0x2) @ LBA 0, 8 blocks, Internal Error (sct 0x0 / sc 0x6) DNR ", "nvme1c2n1",
			map[string]string{"to": "command failed", "command": "Read", "lba": "0", "blocks": "8", "status": "Internal Error"}),
		blockEvent("nvme1c2n1: Dataset Management(0x9) @ LBA 16, 1 blocks, Unknown (sct 0x3 / sc 0x71) ", "nvme1c2n1",
			map[string]string{"to": "command failed", "command": "Dataset Management", "lba": "16", "blocks": "1", "status": "Unknown"}),

		blockEvent("Buffer I/O error on dev nvme1n1, logical block 0, async page read", "nvme1n1",
			map[string]string{"to": "buffer I/O error", "block": "0", "op": "async page read"}),
		blockEvent("Buffer I/O error on dev nvme1n1p1, logical block 512, lost async page write", "nvme1n1p1",
			map[string]string{"to": "buffer I/O error", "block": "512", "op": "lost async page write"}),
		blockEvent("Buffer I/O error on dev nvme1n1, logical block 7", "nvme1n1",
			map[string]string{"to": "buffer I/O error", "block": "7"}),

		// The subsystem keeps its number after nvme1 is removed.
		step{
			message: removed("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "removed", "target": "vol-1"},
		},
		blockEvent("block nvme1n1: no usable path - requeuing I/O", "nvme1n1",
			map[string]string{"to": "I/O requeued"}),
	))
}

// The tool does not know which target a block device belongs to when no
// connected device has it.
func TestTrackerBlockErrorNotLinked(t *testing.T) {
	run(t, append(vol1Connected(),
		// nvme0 is a local disk. No line connects it.
		step{message: "block nvme0n1: no available path - failing I/O", want: ResultNotLinked},
		step{message: "block nvme0n1: no usable path - requeuing I/O", want: ResultNotLinked},
		step{message: "I/O error, dev nvme0n1, sector 0 op 0x0:(READ) flags 0x0 phys_seg 1 prio class 0", want: ResultNotLinked},
		step{message: "nvme0n1: Read(0x2) @ LBA 0, 8 blocks, Internal Error (sct 0x0 / sc 0x6) DNR ", want: ResultNotLinked},
		step{message: "Buffer I/O error on dev nvme0n1, logical block 0, async page read", want: ResultNotLinked},

		// The tracker has no device-mapper devices.
		step{message: "Buffer I/O error on dev dm-0, logical block 0, async page read", want: ResultNotLinked},

		// The devices of vol-1 are removed, so its subsystem ends.
		step{
			message: removed("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "removed", "target": "vol-1"},
		},
		step{
			message: removed("nvme2", "volume-vol-1"), want: ResultEvent, device: "nvme2",
			fields: map[string]string{"to": "removed", "target": "vol-1"},
		},
		step{message: "block nvme1n1: no available path - failing I/O", want: ResultNotLinked},
	))
}

// A block device of another volume is not an event, and it is not counted.
func TestTrackerBlockErrorOtherVolume(t *testing.T) {
	run(t, append(vol1Connected(),
		step{message: "block nvme3n1: no available path - failing I/O"},
		step{message: "I/O error, dev nvme3c3n1, sector 0 op 0x0:(READ) flags 0x0 phys_seg 1 prio class 0"},
		step{message: "Buffer I/O error on dev nvme3n1, logical block 0, async page read"},
	))
}

// Without NVMe multipath, the kernel names a block device after its own
// device: nvme2n1 belongs to nvme2. The tool finds the device when no
// subsystem has the number.
func TestTrackerBlockErrorWithoutMultipath(t *testing.T) {
	run(t, append(vol1Connected(),
		blockEvent("I/O error, dev nvme2n1, sector 0 op 0x0:(READ) flags 0x0 phys_seg 1 prio class 0", "nvme2n1",
			map[string]string{"to": "I/O error", "error": "I/O", "sector": "0", "op": "READ"}),
		blockEvent("Buffer I/O error on dev nvme2n1, logical block 0, async page read", "nvme2n1",
			map[string]string{"to": "buffer I/O error", "block": "0", "op": "async page read"}),
	))
}

// Other messages that name a block device are not about failed I/O.
func TestTrackerBlockDeviceOtherMessages(t *testing.T) {
	run(t, append(vol1Connected(),
		step{message: "block nvme1n1: the capability attribute has been deprecated."},
		step{message: "nvme1n1: p1 p2 p3"},

		// The kernel writes this line for the NVMe block device, and not
		// for a device-mapper device.
		step{message: "I/O error, dev dm-0, sector 0 op 0x0:(READ) flags 0x0 phys_seg 1 prio class 0"},
		step{message: "I/O error, dev sda, sector 0 op 0x0:(READ) flags 0x0 phys_seg 1 prio class 0"},
	))
}
