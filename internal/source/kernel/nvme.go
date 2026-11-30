package kernel

import (
	"regexp"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// An event about an NVMe device has one of these values in its field "to".
const (
	deviceConnected = "connected"
	deviceRemoved   = "removed"
)

// deviceChange is the content of a kernel message that says that an NVMe
// device was connected or removed.
type deviceChange struct {
	device string // device name, for example nvme1
	to     string // deviceConnected or deviceRemoved
	nqn    string // NQN of the target; an NQN is the name of an NVMe target
	addr   string // address of the target; empty for a removed device
}

// connectMessage and removeMessage match the messages that the kernel
// writes when it connects a device and when it removes a device:
//
//	nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1-e-0", addr 10.42.1.21:20013
//	nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1-e-0", addr 10.42.1.21:20013, hostnqn: nqn.2014-08.org.nvmexpress:uuid:1b4e28ba-2fa1-11d2-883f-0016d3cca427
//	nvme nvme1: Removing ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1-e-0"
//
// Some kernels add the hostnqn part to the first message. A comma then
// follows the address. The comma is not part of the address.
var (
	connectMessage = regexp.MustCompile(`^nvme (nvme\d+): new ctrl: NQN "([^"]*)", addr ([^, ]+)(?:, hostnqn: \S+)?$`)
	removeMessage  = regexp.MustCompile(`^nvme (nvme\d+): Removing ctrl: NQN "([^"]*)"$`)
)

// parseDeviceChange reads a kernel message about an NVMe device that was
// connected or removed. It returns false for any other message.
//
// It reads the message for every device, whichever volume the device
// belongs to.
func parseDeviceChange(message string) (deviceChange, bool) {
	if m := connectMessage.FindStringSubmatch(message); m != nil {
		return deviceChange{device: m[1], to: deviceConnected, nqn: m[2], addr: m[3]}, true
	}
	if m := removeMessage.FindStringSubmatch(message); m != nil {
		return deviceChange{device: m[1], to: deviceRemoved, nqn: m[2]}, true
	}
	return deviceChange{}, false
}

const (
	// longhornNQN is how the NQN of a Longhorn target starts. A name
	// follows it. See findTarget for the forms of the name.
	longhornNQN = "nqn.2023-01.io.longhorn.spdk:"

	// volumeTarget is in front of the volume name when the target is the
	// volume itself.
	volumeTarget = "volume-"
)

// replicaSnapshot matches the name of a target that is a snapshot of a
// replica:
//
//	vol-1-r-501dc78a-snap-snap-0f1e2d3c
//
// The pattern has two groups:
//  1. The replica name, which ends in -r- and eight hex digits.
//  2. The snapshot name. It often starts with "snap-", and then the
//     target name has "-snap-snap-" in it.
var replicaSnapshot = regexp.MustCompile(`^(.+?-r-[0-9a-f]{8})-snap-(.+)$`)

// findTarget returns the Longhorn object that an NQN names. It returns
// false if the object does not belong to the volume.
//
// The NQN is longhornNQN followed by a name in one of these forms:
//
//	volume-vol-1                          the volume vol-1
//	vol-1-e-0                             an engine
//	vol-1-r-501dc78a                      a replica
//	vol-1-r-501dc78a-snap-snap-0f1e2d3c   a snapshot of a replica
//
// For a snapshot of a replica, findTarget returns the replica and the
// snapshot name.
//
// findTarget compares whole names. It does not look for the volume name
// inside a longer name: a bundle can have the volumes vol-1 and res-vol-1,
// and a device of res-vol-1 does not belong to vol-1.
//
// findTarget also returns false for an NQN that is not from Longhorn, such
// as the discovery NQN nqn.2014-08.org.nvmexpress.discovery.
func findTarget(nqn string, v *resolve.Volume) (target resolve.Object, snapshot string, ok bool) {
	name, ok := strings.CutPrefix(nqn, longhornNQN)
	if !ok {
		return resolve.Object{}, "", false
	}

	if name == volumeTarget+v.Name {
		name = v.Name
	} else if m := replicaSnapshot.FindStringSubmatch(name); m != nil {
		name, snapshot = m[1], m[2]
	}

	target, ok = v.Find(name)
	if !ok {
		return resolve.Object{}, "", false
	}
	return target, snapshot, true
}

// Match turns a kernel line into an event. It returns false in two cases:
//   - The line does not say that an NVMe device was connected or removed.
//   - The device belongs to another volume.
//
// The object of the event is the device, for example nvme1. The event has
// these fields:
//   - "to": "connected" or "removed".
//   - "target": the Longhorn object that the device connects to.
//   - "addr": the address of the target, for a connected device only.
//   - "snapshot": the snapshot name, when the target is a snapshot of a
//     replica.
//
// Match does not know which file the line came from. The caller must set
// the node, file, line number, and raw text of the event.
func Match(line Line, v *resolve.Volume) (event.Event, bool) {
	change, ok := parseDeviceChange(line.Message)
	if !ok {
		return event.Event{}, false
	}
	target, snapshot, ok := findTarget(change.nqn, v)
	if !ok {
		return event.Event{}, false
	}

	fields := map[string]string{"to": change.to, "target": target.Name}
	if change.addr != "" {
		fields["addr"] = change.addr
	}
	if snapshot != "" {
		fields["snapshot"] = snapshot
	}
	return event.Event{
		Time:   line.Time,
		Source: event.SourceKernel,
		Kind:   event.KindNVMe,
		Object: change.device,
		Type:   event.TypeState,
		Fields: fields,
	}, true
}
