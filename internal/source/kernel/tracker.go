package kernel

import (
	"regexp"
	"strings"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// Result is what Tracker.Match found in a kernel line.
type Result int

const (
	// ResultNone is a line that is not about the volume, or a line that
	// the timeline never shows.
	ResultNone Result = iota

	// ResultEvent is a line that is an event of the volume.
	ResultEvent

	// ResultLeftOut is a line about a device of the volume that is not an
	// event, because no pattern matches its message.
	ResultLeftOut

	// ResultNotLinked is a line that the timeline can show, but the tool
	// does not know which volume it is about. The line reports a problem
	// with a device, or a change of a filesystem.
	ResultNotLinked
)

// Tracker finds the kernel lines of one node that are about one volume.
//
// The kernel log names devices, such as nvme1, and not volumes. Only the
// line that connects a device says what the device is connected to:
//
//	nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:volume-vol-1", addr 10.42.1.21:20013
//
// Later lines name only the device:
//
//	nvme nvme1: starting error recovery in 2 seconds
//
// Tracker keeps a list of the connected devices and their targets. It adds
// a device when a line connects it, and takes the device off the list when
// a line removes it. With the list, Tracker knows that the second line is
// about vol-1.
//
// Tracker also knows the subsystem of each device. See subsystemOf. With
// it, Tracker finds the lines about failed I/O on a block device of the
// volume, and the lines about a filesystem on such a block device. See
// blockErrors and filesystemChanges.
//
// A filesystem of an attached volume is on a device-mapper device, such as
// dm-0. The kernel log does not say which volume that device belongs to.
// Tracker finds those lines only after SetDeviceMapperDevices.
//
// To use a Tracker:
//   - Make one Tracker for each node, because each node has its own
//     device names.
//   - Give it every kernel line of the node, in the order of LogFiles.
//     After a device is removed, the kernel gives its name to the next
//     device, which often belongs to another volume. Tracker must see
//     those lines too.
type Tracker struct {
	volume *resolve.Volume

	// devices is the list of connected devices. The key is the device
	// name, for example nvme1.
	devices map[string]connectedDevice

	// deviceMapperDevices is what SetDeviceMapperDevices gave.
	deviceMapperDevices []DeviceMapperDevice

	// lastBoot is the time of the last boot line that Match read. It is
	// zero if Match read none.
	lastBoot time.Time
}

// connectedDevice is what a Tracker knows about a connected device.
type connectedDevice struct {
	nqn string // NQN of the target

	// subsystem is the name of the device that the subsystem has its
	// number from, for example nvme1. See Tracker.subsystemOf.
	subsystem string
}

// NewTracker returns a Tracker that finds the events of the volume. Its
// list of devices is empty.
func NewTracker(v *resolve.Volume) *Tracker {
	return &Tracker{volume: v, devices: map[string]connectedDevice{}}
}

// bootMessage is the start of the first message that the kernel writes
// after a boot.
const bootMessage = "Linux version "

// IsBoot reports whether the message of a kernel line is the first message
// that the kernel writes after a boot of the node.
func IsBoot(message string) bool {
	return strings.HasPrefix(message, bootMessage)
}

// deviceMessage matches a kernel message that starts with the name of an
// NVMe device. It has two groups: the device name, and the text after it.
var deviceMessage = regexp.MustCompile(`^nvme (nvme\d+): (.*)$`)

// deviceStates lists the device messages that become events:
//
//	nvme nvme1: starting error recovery in 2 seconds
//	nvme nvme1: failed nvme_keep_alive_end_io error=10
//	nvme nvme1: Failed reconnect attempt 1/15
//	nvme nvme1: Successfully reconnected (attempt 3/15)
//
// Each row has a pattern for the text after the device name, and the value
// of the event field "to". A named group such as (?P<attempt>...) is saved
// as the event field "attempt".
//
// counter names a field that counts up from one line to the next. The
// kernel writes "Failed reconnect attempt" for each attempt, with a
// higher number each time. The timeline shows these lines as one event.
// See event.Collapse.
var deviceStates = []struct {
	message *regexp.Regexp
	to      string
	counter string
}{
	{message: regexp.MustCompile(`^starting error recovery(?: in \d+ seconds)?$`), to: "error recovery"},
	{message: regexp.MustCompile(`^failed nvme_keep_alive_end_io error=(?P<error>-?\d+)$`), to: "keep-alive failed"},
	{message: regexp.MustCompile(`^Failed reconnect attempt (?P<attempt>\d+(?:/\d+)?)$`), to: "reconnect failed", counter: "attempt"},
	{message: regexp.MustCompile(`^Successfully reconnected \(attempt (?P<attempt>\d+/\d+)\)$`), to: "reconnected"},
}

// ignoredDeviceMessage matches the device messages that never become
// events. Each one has a reason:
//
//	Reconnecting in 2 seconds...             the failed attempt before it is an event
//	failed to connect socket: -111           the failed attempt after it is an event
//	creating 4 I/O queues.                   comes before the line that connects the device
//	mapped 4/0/0 default/read/poll queues.   comes before the line that connects the device
//	Property Set error: 880, offset 0x14     comes after the line that removes the device
var ignoredDeviceMessage = regexp.MustCompile(`^(?:` +
	`Reconnecting in \d+ seconds\.\.\.|` +
	`failed to connect socket: -?\d+|` +
	`creating \d+ I/O queues\.|` +
	`mapped \d+/\d+/\d+ default/read/poll queues\.|` +
	`Property Set error: -?\d+, offset 0x[0-9a-f]+` +
	`)$`)

// Match reads one kernel line. If the line is an event of the volume, Match
// returns the event and ResultEvent. If not, the Result says why.
//
// The object of the event is the device, for example nvme1. The event has
// these fields:
//   - "to": the new state of the device. It is "connected", "removed", or
//     a value in deviceStates.
//   - "target": the Longhorn object that the device is connected to.
//   - "snapshot": the snapshot name, when the target is a snapshot of a
//     replica.
//   - "addr": the address of the target, in a "connected" event only.
//   - "subsystem": the subsystem of the device, in a "connected" event
//     only. The block device of the target has its name from the
//     subsystem: the subsystem nvme1 has the block device nvme1n1.
//   - The fields of the message, such as "attempt".
//
// InferredFields names the fields that are not in the line:
//   - "subsystem". See subsystemOf.
//   - "target" and "snapshot", for a line that does not connect or remove
//     a device. Only those two lines name the target. For any other line,
//     Match takes the target from its list of devices.
//
// For a line about failed I/O on a block device, the object of the event
// is the block device. See blockError. For a line about a filesystem, the
// object is the device that the filesystem is on. See filesystemChange.
// When that device is a device-mapper device, the event has the field
// "target" only, in InferredFields. See eventOnDeviceMapperDevice.
//
// Match does not know which file the line came from. The caller must set
// the node, file, line number, and raw text of the event.
func (t *Tracker) Match(line Line) (event.Event, Result) {
	// A boot removes every device, but the kernel does not write a line
	// for each one. It also removes every device-mapper device. See
	// deviceMapperName.
	if IsBoot(line.Message) {
		clear(t.devices)
		t.lastBoot = line.Time
		return event.Event{}, ResultNone
	}
	if change, ok := parseDeviceChange(line.Message); ok {
		return t.deviceChanged(line, change)
	}
	if e, result, ok := t.blockError(line); ok {
		return e, result
	}
	if e, result, ok := t.filesystemChange(line); ok {
		return e, result
	}

	m := deviceMessage.FindStringSubmatch(line.Message)
	if m == nil {
		return event.Event{}, ResultNone
	}
	device, text := m[1], m[2]
	if ignoredDeviceMessage.MatchString(text) {
		return event.Event{}, ResultNone
	}
	found, connected := t.devices[device]
	nqn := found.nqn

	for _, state := range deviceStates {
		groups := state.message.FindStringSubmatch(text)
		if groups == nil {
			continue
		}
		if !connected {
			return event.Event{}, ResultNotLinked
		}
		fields, inferred, ok := t.targetFields(nqn)
		if !ok {
			return event.Event{}, ResultNone
		}
		fields["to"] = state.to
		for i, group := range state.message.SubexpNames() {
			if group != "" && groups[i] != "" {
				fields[group] = groups[i]
			}
		}
		e := kernelEvent(line, event.KindNVMe, device, fields)
		e.InferredFields = inferred
		if state.counter != "" {
			e.CounterFields = []string{state.counter}
		}
		return e, ResultEvent
	}

	// The message is not in deviceStates. It is left out if the device
	// belongs to the volume.
	if _, _, ok := t.targetFields(nqn); connected && ok {
		return event.Event{}, ResultLeftOut
	}
	return event.Event{}, ResultNone
}

// deviceChanged updates the list of devices after a device was connected
// or removed. It returns an event if the target belongs to the volume.
func (t *Tracker) deviceChanged(line Line, change deviceChange) (event.Event, Result) {
	subsystem := ""
	if change.to == deviceConnected {
		// Match empties the list at a boot. With that rule, a device that
		// a line connects is never on the list, in any bundle seen so far.
		//
		// If a device is on the list, the new target replaces the old one
		// and the old target is lost. Later lines for the device then go
		// to the new target.
		subsystem = t.subsystemOf(change.device, change.nqn)
		t.devices[change.device] = connectedDevice{nqn: change.nqn, subsystem: subsystem}
	} else {
		delete(t.devices, change.device)
	}

	fields, _, ok := t.targetFields(change.nqn)
	if !ok {
		return event.Event{}, ResultNone
	}
	fields["to"] = change.to
	if change.addr != "" {
		fields["addr"] = change.addr
	}
	e := kernelEvent(line, event.KindNVMe, change.device, fields)
	if subsystem != "" {
		fields["subsystem"] = subsystem
		e.InferredFields = []string{"subsystem"}
	}
	return e, ResultEvent
}

// subsystemOf returns the subsystem of a device that a line connects to
// the target with the given NQN.
//
// A subsystem is the group of all devices that are connected to the same
// target. The kernel names a block device after the subsystem, and not
// after the device that carries its I/O:
//
//	nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:volume-vol-1", ...
//	nvme nvme2: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:volume-vol-1", ...
//	block nvme1n1: no available path - failing I/O
//
// Here nvme1 and nvme2 are in one subsystem, and its block device is
// nvme1n1. There is no nvme2n1.
//
// The kernel uses these rules, and subsystemOf follows them:
//   - The first device that connects to a target starts a subsystem. The
//     subsystem takes the number of that device.
//   - A later device that connects to the same target joins the subsystem.
//   - The subsystem keeps its number until its last device is removed,
//     also when the first device is removed before the others.
//
// The result is the name of the device that the subsystem has its number
// from, for example nvme1.
//
// subsystemOf is wrong in two cases:
//
//   - The kernel writes "Removing ctrl" when it starts to remove a device,
//     and the subsystem ends a short time later. If the last device of a
//     subsystem is removed and a new device connects to the same target in
//     that time, the new device joins the old subsystem. subsystemOf starts
//     a new subsystem for it. No bundle seen so far shows this case.
//   - The node does not use NVMe multipath (nvme_core.multipath=N). The
//     kernel then names a block device after its own device, and the
//     subsystem has no meaning for the name. See targetOfBlockDevice.
func (t *Tracker) subsystemOf(device, nqn string) string {
	for name, other := range t.devices {
		// All devices with the same NQN are in the same subsystem, so the
		// first one found is enough.
		if name != device && other.nqn == nqn {
			return other.subsystem
		}
	}
	return device
}

// targetFields returns the event fields for a target: "target", and also
// "snapshot" if the target is a snapshot of a replica. It also returns the
// names of those fields in alphabetical order, for InferredFields.
//
// targetFields returns false if the target does not belong to the volume.
func (t *Tracker) targetFields(nqn string) (fields map[string]string, names []string, ok bool) {
	target, snapshot, ok := t.volume.FindNQN(nqn)
	if !ok {
		return nil, nil, false
	}
	if snapshot == "" {
		return map[string]string{"target": target.Name}, []string{"target"}, true
	}
	return map[string]string{"target": target.Name, "snapshot": snapshot}, []string{"snapshot", "target"}, true
}

// kernelEvent returns an event about an NVMe device, a block device, or a
// filesystem.
func kernelEvent(line Line, kind event.Kind, object string, fields map[string]string) event.Event {
	return event.Event{
		Time:   line.Time,
		Source: event.SourceKernel,
		Kind:   kind,
		Object: object,
		Type:   event.TypeState,
		Fields: fields,
	}
}
