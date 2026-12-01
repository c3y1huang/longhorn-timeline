package instancemanager

import (
	"regexp"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
)

// LogPosition is a line in an instance-manager log, and the time on it.
type LogPosition struct {
	Time time.Time
	File string // path of the file in the bundle
	Line int    // starts at 1
}

// DMDevice says that a device-mapper device of a node, such as dm-0, was
// the device of one volume for some time.
//
// The instance-manager of the v2 data engine puts a device-mapper device
// on top of the NVMe block device of a volume. The kernel names the
// device-mapper device dm-N, and its log lines use only that name. The
// number N is free again when the device is removed, so another volume can
// get it later.
type DMDevice struct {
	Node   string
	Device string // name of the device in the kernel, for example dm-0

	// Name is the name that the instance-manager gave the device. For
	// the device of a volume, it is the name of the volume.
	Name string

	// Start is the line where the instance-manager began to create the
	// device. The event "created" of the device is from a later line,
	// the one that has the number of the device. See DMTracker.Add.
	Start LogPosition

	// End is the line that ended the time of the device: the line where
	// the instance-manager began to remove it, or the Start of the
	// device that took its place. End is zero if the device was still
	// there at the end of the log.
	End LogPosition

	// EndReason says which of the two End is: EndRemoving or EndReplaced.
	// It is empty if End is zero.
	EndReason string

	// ControllerAtStart and NamespaceAtStart are the NVMe controller and
	// the NVMe block device under the device when it was created, for
	// example nvme0 and nvme0n1. The instance-manager can put another
	// block device under the device later, so they can be out of date.
	ControllerAtStart string
	NamespaceAtStart  string

	// Ublk says that the device is on top of a ublk device, and not on
	// top of an NVMe block device. The line that creates the device says
	// which one it is. A ublk device has no NVMe controller.
	Ublk bool
}

// The values of DMDevice.EndReason.
const (
	// EndRemoving: the instance-manager began to remove the device. The
	// log has no line that says that the removal worked.
	EndRemoving = "removing"

	// EndReplaced: a new device started with the same name or with the
	// same number, and the log has no line that removes this one.
	EndReplaced = "replaced"
)

// The messages that the instance-manager writes about a device-mapper
// device. Each line has the name of the device in the field name.
const (
	creatingDMDeviceNVMe = "Creating linear dm device for NVMe/TCP initiator"
	creatingDMDeviceUblk = "Creating linear dm device for ublk initiator"
	skippingDMDeviceNVMe = "Skipping creating linear dm device for NVMe/TCP initiator"
	skippingDMDeviceUblk = "Skipping creating linear dm device for ublk initiator"
	removingDMDevice     = "Removing linear dm device"
	dmDeviceStillBusy    = "Linear dm device is still busy, the stop left it in place"
	suspendingDMDevice   = "Suspending linear dm device"
	resumingDMDevice     = "Resuming linear dm device"
)

// creatingDeviceNode matches the message that the instance-manager writes
// when it creates the device file of a volume in /dev/longhorn:
//
//	Creating device /dev/longhorn/vol-1 254:0
//
// The two numbers are the major and the minor number of the device behind
// the file. The pattern has two groups: the name and the minor number.
//
// The major number does not say that the device is a device-mapper
// device: the kernel chooses the major number of device-mapper when it
// boots.
var creatingDeviceNode = regexp.MustCompile(`^Creating device /dev/longhorn/([^/ ]+) \d+:(\d+)$`)

// DMTracker collects the device-mapper devices that one instance-manager
// created, from the lines of its log.
//
// To use a DMTracker:
//   - Make one DMTracker for each instance-manager. A node has one
//     instance-manager for each data engine, and each one has its own log.
//   - Give it every line of the instance-manager, in the order of
//     LogFiles.
//
// A DMTracker does not see a device that another program created. It also
// does not know about a boot of the node: the instance-manager log has no
// line for it. So a device with no End was there at the end of the log, or
// it went away in a boot.
type DMTracker struct {
	node    string
	devices []DMDevice

	// waiting has the devices that the instance-manager began to create,
	// by name. Such a device waits for the line with its number.
	waiting map[string]DMDevice

	// present has the devices that are there now, by name. The value is
	// the position of the device in devices.
	present map[string]int

	// removing has the devices that the instance-manager began to remove,
	// by name. The removal can still fail. The value is the position of
	// the device in devices.
	removing map[string]int
}

// NewDMTracker returns a DMTracker for an instance-manager of the node. It
// has no devices.
func NewDMTracker(node string) *DMTracker {
	return &DMTracker{
		node:     node,
		waiting:  map[string]DMDevice{},
		present:  map[string]int{},
		removing: map[string]int{},
	}
}

// Devices returns the devices found so far, in the order of their Start.
func (t *DMTracker) Devices() []DMDevice {
	return t.devices
}

// Add reads one line of the log. file and line say where the line is: the
// path of the file in the bundle, and the line number.
//
// A device starts with two lines:
//
//	msg="Creating linear dm device for NVMe/TCP initiator" name=vol-1 ...
//	msg="Creating device /dev/longhorn/vol-1 254:0"
//
// The first line has the name, and the second line has the number: the
// device is dm-0 here. The second line alone does not start a device,
// because the instance-manager also writes it for a device file that has
// no device-mapper device behind it.
//
// A device ends with this line:
//
//	msg="Removing linear dm device" name=vol-1 ...
//
// The instance-manager writes it before it removes the device. If the
// device is busy, the removal fails and the device stays. The
// instance-manager then writes dmDeviceStillBusy, and Add takes the end
// back.
//
// A device also ends when a new device starts with the same name or with
// the same number.
//
// A restart of the instance-manager changes nothing: the device stays in
// the kernel.
//
// Add returns an event if the line reports a change of a device that the
// DMTracker knows. The object of the event is the device, for example
// dm-0. The event has these fields:
//   - "to": "created", "suspending", "resuming", "removing", or "still
//     busy". The instance-manager writes the lines for "suspending",
//     "resuming", and "removing" before it acts, so the event says that
//     it began, and not that it is done.
//   - "target": the name of the device, which is the name of the volume.
//   - "controller" and "namespace", in a "created" event only: the NVMe
//     controller and the NVMe block device under the device. They are in
//     InferredFields, because they are from the first of the two lines
//     that start a device, and the event is the second one.
//   - "error", in a "still busy" event only.
//
// The "created" event is the line with the number, and DMDevice.Start is
// the line before it. The second line can be seconds after the first one,
// when the instance-manager has to wait for the device.
//
// Only the line with the number names the device. For the other lines, Add
// takes the device from the name on the line. It returns no event if it
// knows no device with that name, for example when the log starts after
// the device was created.
//
// Add does not know which node the log is from. The caller must set the
// node, file, line number, and raw text of the event.
func (t *DMTracker) Add(entry logline.Entry, file string, line int) (event.Event, bool) {
	at := LogPosition{Time: entry.Time, File: file, Line: line}
	name := entry.Fields["name"]

	switch entry.Message {
	case creatingDMDeviceNVMe, creatingDMDeviceUblk:
		if name == "" {
			return event.Event{}, false
		}
		t.waiting[name] = DMDevice{
			Node:              t.node,
			Name:              name,
			Start:             at,
			ControllerAtStart: entry.Fields["controllerName"],
			NamespaceAtStart:  entry.Fields["namespaceName"],
			Ublk:              entry.Message == creatingDMDeviceUblk,
		}
		// When a removal finds the device busy, the instance-manager
		// keeps the device and does not create a new one. So the removal
		// before this line was not such a removal.
		delete(t.removing, name)
		return event.Event{}, false

	case skippingDMDeviceNVMe, skippingDMDeviceUblk:
		delete(t.waiting, name)
		return event.Event{}, false

	case suspendingDMDevice:
		return t.deviceEvent(entry, name, "suspending")

	case resumingDMDevice:
		return t.deviceEvent(entry, name, "resuming")

	case removingDMDevice:
		// Make the event first: it needs the device that is there now.
		e, ok := t.deviceEvent(entry, name, "removing")
		delete(t.waiting, name)
		if i, present := t.present[name]; present {
			t.devices[i].End, t.devices[i].EndReason = at, EndRemoving
			delete(t.present, name)
			t.removing[name] = i
		}
		return e, ok

	case dmDeviceStillBusy:
		e, ok := t.deviceEvent(entry, name, "still busy")
		if ok && entry.Fields["error"] != "" {
			e.Fields["error"] = entry.Fields["error"]
		}
		if i, removing := t.removing[name]; removing {
			t.devices[i].End, t.devices[i].EndReason = LogPosition{}, ""
			t.present[name] = i
			delete(t.removing, name)
		}
		return e, ok

	default:
		m := creatingDeviceNode.FindStringSubmatch(entry.Message)
		if m == nil {
			return event.Event{}, false
		}
		device, waits := t.waiting[m[1]]
		if !waits {
			return event.Event{}, false
		}
		delete(t.waiting, device.Name)
		device.Device = "dm-" + m[2]
		t.start(device)

		e, _ := t.deviceEvent(entry, device.Name, "created")
		if device.ControllerAtStart != "" {
			e.Fields["controller"] = device.ControllerAtStart
			e.InferredFields = append(e.InferredFields, "controller")
		}
		if device.NamespaceAtStart != "" {
			e.Fields["namespace"] = device.NamespaceAtStart
			e.InferredFields = append(e.InferredFields, "namespace")
		}
		return e, true
	}
}

// deviceEvent returns an event about the device with the given name. It
// returns false if the DMTracker knows no device with that name.
//
// A device that the instance-manager began to remove is still known: the
// removal can fail, and the instance-manager can try again.
func (t *DMTracker) deviceEvent(entry logline.Entry, name, to string) (event.Event, bool) {
	i, ok := t.present[name]
	if !ok {
		i, ok = t.removing[name]
	}
	if !ok {
		return event.Event{}, false
	}
	return event.Event{
		Time:   entry.Time,
		Source: event.SourceIM,
		Kind:   event.KindBlockDevice,
		Object: t.devices[i].Device,
		Type:   event.TypeState,
		Fields: map[string]string{"to": to, "target": name},
	}, true
}

// start adds a device that is there now. It ends the devices that cannot
// be there any more: the ones with the same name or the same number.
func (t *DMTracker) start(device DMDevice) {
	replaces := func(i int) bool {
		return t.devices[i].Name == device.Name || t.devices[i].Device == device.Device
	}
	for name, i := range t.present {
		if replaces(i) {
			t.devices[i].End, t.devices[i].EndReason = device.Start, EndReplaced
			delete(t.present, name)
		}
	}
	for name, i := range t.removing {
		if replaces(i) {
			delete(t.removing, name) // its removal did not fail
		}
	}
	t.present[device.Name] = len(t.devices)
	t.devices = append(t.devices, device)
}
