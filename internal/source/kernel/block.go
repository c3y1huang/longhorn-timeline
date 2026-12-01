package kernel

import (
	"maps"
	"regexp"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// blockDevice matches the name of an NVMe block device. The kernel uses
// three forms of the name:
//
//	nvme1n1     the disk that programs and filesystems use
//	nvme1c2n1   the same disk as seen through one device, here nvme2
//	nvme1n1p1   a partition of the disk
//
// The first number is the number of the subsystem. See Tracker.subsystemOf.
const blockDevice = `nvme\d+(?:c\d+)?n\d+(?:p\d+)?`

// blockDeviceSubsystem matches the name of an NVMe block device. Its group
// is the first part of the name, for example nvme1 in nvme1c2n1.
var blockDeviceSubsystem = regexp.MustCompile(`^(nvme\d+)(?:c\d+)?n\d+(?:p\d+)?$`)

// BlockDeviceSubsystem returns the first part of the name of an NVMe block
// device, for example nvme1 for nvme1n1. With NVMe multipath, it is the
// name of the subsystem that the block device belongs to. See
// Tracker.targetOfBlockDevice.
//
// It returns false if the name is not the name of an NVMe block device.
func BlockDeviceSubsystem(blockDevice string) (string, bool) {
	m := blockDeviceSubsystem.FindStringSubmatch(blockDevice)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// blockErrors lists the messages about failed I/O on a block device that
// become events. The kernel writes them in these places:
//
//	block nvme1n1: no usable path - requeuing I/O
//	block nvme1n1: no available path - failing I/O
//	    The NVMe driver has no device to send the I/O to. In the first
//	    case it keeps the I/O and waits for a device.
//
//	recoverable transport error, dev nvme1c2n1, sector 2048 op 0x1:(WRITE) flags 0x8800 phys_seg 1 prio class 2
//	    The block layer, when one request failed. The words before
//	    "error" say what kind of error it is, for example "I/O",
//	    "timeout", or "critical medium".
//
//	nvme1c2n1: Read(0x2) @ LBA 0, 8 blocks, Internal Error (sct 0x0 / sc 0x6) DNR
//	    The NVMe driver, when the target answered a command with an
//	    error status.
//
//	Buffer I/O error on dev nvme1n1, logical block 0, async page read
//	Buffer I/O error on dev dm-0, logical block 0, async page read
//	    The page cache, when it could not read or write a block. On a
//	    Longhorn volume with a filesystem, most of these lines name a
//	    device-mapper device such as dm-0, and not an NVMe block device.
//
// Only the last pattern takes a device-mapper device. The other lines never
// name the device-mapper device of a volume: the kernel writes them for the
// NVMe block device under it, where the I/O fails.
//
// Each row has a pattern for the message, and the value of the event field
// "to". The group named "device" is the name of the block device. Any other
// named group, such as (?P<sector>...), is saved as the event field
// "sector".
//
// The kernel writes at most 10 lines of each kind in 5 seconds, for all
// devices of the node together. It does not write the other lines.
//
// The patterns are from the kernel source: Linux 6.12 to 6.18, and the
// SUSE kernel of SLE 16. No bundle seen so far has such lines, so no
// pattern is tested against a real log yet.
var blockErrors = []struct {
	message *regexp.Regexp
	to      string
}{
	{regexp.MustCompile(`^block (?P<device>` + blockDevice + `): no usable path - requeuing I/O$`), "I/O requeued"},
	{regexp.MustCompile(`^block (?P<device>` + blockDevice + `): no available path - failing I/O$`), "I/O failed"},
	{regexp.MustCompile(`^(?P<error>.+?) error, dev (?P<device>` + blockDevice + `), sector (?P<sector>\d+) op 0x[0-9a-f]+:\((?P<op>[A-Z_]+)\) `), "I/O error"},
	{regexp.MustCompile(`^(?P<device>` + blockDevice + `): (?P<command>[^(]+)\(0x[0-9a-f]+\) @ LBA (?P<lba>\d+), (?P<blocks>\d+) blocks, (?P<status>.+) \(sct 0x[0-9a-f]+ / sc 0x[0-9a-f]+\)`), "command failed"},
	{regexp.MustCompile(`^Buffer I/O error on dev (?P<device>` + filesystemDevice + `), logical block (?P<block>\d+)(?:, (?P<op>.+))?$`), "buffer I/O error"},
}

// blockError reads a kernel line about failed I/O on a block device. It
// returns false if the line is not in blockErrors.
//
// The object of the event is the block device as the line names it, for
// example nvme1c2n1 or dm-0. The event has these fields:
//   - "to": the value in blockErrors.
//   - The fields of the message, such as "sector".
//   - "target" and "snapshot", as in the events of Match. The line does
//     not name the target, so they are in InferredFields.
//
// The Result is ResultNotLinked if the tool does not know which target the
// block device belongs to, or which name a device-mapper device has.
func (t *Tracker) blockError(line Line) (event.Event, Result, bool) {
	for _, blockError := range blockErrors {
		groups := blockError.message.FindStringSubmatch(line.Message)
		if groups == nil {
			continue
		}

		device := ""
		fields := map[string]string{"to": blockError.to}
		for i, group := range blockError.message.SubexpNames() {
			switch {
			case group == "device":
				device = groups[i]
			case group != "" && groups[i] != "":
				fields[group] = groups[i]
			}
		}

		if strings.HasPrefix(device, deviceMapperPrefix) {
			e, result := t.eventOnDeviceMapperDevice(line, event.KindBlockDevice, device, fields)
			return e, result, true
		}
		e, result := t.eventOnBlockDevice(line, event.KindBlockDevice, device, fields)
		return e, result, true
	}
	return event.Event{}, ResultNone, false
}

// eventOnBlockDevice returns an event of the given kind for a line that
// names an NVMe block device. The block device is the object of the event.
//
// It adds the fields "target" and "snapshot" to the given fields, and
// names them in InferredFields.
//
// The Result is ResultEvent if the block device belongs to the volume. It
// is ResultNotLinked if the tool does not know which target the block
// device belongs to, and ResultNone if the target is not of the volume.
func (t *Tracker) eventOnBlockDevice(line Line, kind event.Kind, blockDevice string, fields map[string]string) (event.Event, Result) {
	nqn, ok := t.targetOfBlockDevice(blockDevice)
	if !ok {
		return event.Event{}, ResultNotLinked
	}
	targetFields, inferred, ok := t.targetFields(nqn)
	if !ok {
		return event.Event{}, ResultNone
	}
	maps.Copy(fields, targetFields)

	e := kernelEvent(line, kind, blockDevice, fields)
	e.InferredFields = inferred
	return e, ResultEvent
}

// targetOfBlockDevice returns the NQN of the target that a block device
// belongs to. It returns false if no connected device has the block device.
//
// The first number in the name of a block device, as in nvme1n1, is one of
// two numbers. It depends on a setting of the kernel:
//   - With NVMe multipath, which is the default: the number of the
//     subsystem. See subsystemOf.
//   - Without NVMe multipath (nvme_core.multipath=N): the number of the
//     device that the block device belongs to.
//
// targetOfBlockDevice does not know the setting. It looks for a subsystem
// with the number first, and then for a device with the number.
//
// The second step cannot find the wrong target when the node uses NVMe
// multipath. The kernel does not give the number of a subsystem to a new
// device while the subsystem has devices. So a device with the number is
// either in that subsystem, and the first step finds it, or the subsystem
// does not exist, and no line names its block device.
func (t *Tracker) targetOfBlockDevice(blockDevice string) (nqn string, ok bool) {
	name, ok := BlockDeviceSubsystem(blockDevice)
	if !ok {
		return "", false
	}

	for _, device := range t.devices {
		// All devices of a subsystem have the same target, so the first
		// one found is enough.
		if device.subsystem == name {
			return device.nqn, true
		}
	}
	if device, connected := t.devices[name]; connected {
		return device.nqn, true
	}
	return "", false
}
