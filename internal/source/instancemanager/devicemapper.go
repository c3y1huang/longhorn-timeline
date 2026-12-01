package instancemanager

import (
	"regexp"
	"time"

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
	// device.
	Start LogPosition

	// End is the line that ended the time of the device: the line where
	// the instance-manager began to remove it, or the Start of the
	// device that took its place. End is zero if the device was still
	// there at the end of the log.
	End LogPosition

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

// The messages that the instance-manager writes about a device-mapper
// device. Each line has the name of the device in the field name.
const (
	creatingDMDeviceNVMe = "Creating linear dm device for NVMe/TCP initiator"
	creatingDMDeviceUblk = "Creating linear dm device for ublk initiator"
	skippingDMDeviceNVMe = "Skipping creating linear dm device for NVMe/TCP initiator"
	skippingDMDeviceUblk = "Skipping creating linear dm device for ublk initiator"
	removingDMDevice     = "Removing linear dm device"
	dmDeviceStillBusy    = "Linear dm device is still busy, the stop left it in place"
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
func (t *DMTracker) Add(entry logline.Entry, file string, line int) {
	at := LogPosition{Time: entry.Time, File: file, Line: line}
	name := entry.Fields["name"]

	switch entry.Message {
	case creatingDMDeviceNVMe, creatingDMDeviceUblk:
		if name == "" {
			return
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

	case skippingDMDeviceNVMe, skippingDMDeviceUblk:
		delete(t.waiting, name)

	case removingDMDevice:
		delete(t.waiting, name)
		if i, ok := t.present[name]; ok {
			t.devices[i].End = at
			delete(t.present, name)
			t.removing[name] = i
		}

	case dmDeviceStillBusy:
		if i, ok := t.removing[name]; ok {
			t.devices[i].End = LogPosition{}
			t.present[name] = i
			delete(t.removing, name)
		}

	default:
		m := creatingDeviceNode.FindStringSubmatch(entry.Message)
		if m == nil {
			return
		}
		device, waits := t.waiting[m[1]]
		if !waits {
			return
		}
		delete(t.waiting, device.Name)
		device.Device = "dm-" + m[2]
		t.start(device)
	}
}

// start adds a device that is there now. It ends the devices that cannot
// be there any more: the ones with the same name or the same number.
func (t *DMTracker) start(device DMDevice) {
	replaces := func(i int) bool {
		return t.devices[i].Name == device.Name || t.devices[i].Device == device.Device
	}
	for name, i := range t.present {
		if replaces(i) {
			t.devices[i].End = device.Start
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
