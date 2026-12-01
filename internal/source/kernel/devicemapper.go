package kernel

import (
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// DeviceMapperDevice says that a device-mapper device of the node, such as
// dm-0, had one name for some time.
//
// The kernel log names a device-mapper device only by its number, and the
// kernel gives the number to a new device after the old one is removed.
// The name comes from another log: Longhorn names the device-mapper device
// of a volume after the volume.
type DeviceMapperDevice struct {
	Device string // name of the device in the kernel, for example dm-0
	Name   string // name that the program that created the device gave it

	// From is when the program began to create the device. To is when it
	// began to remove the device, or when another device took its place.
	// To is zero if no end of the device is known.
	From time.Time
	To   time.Time
}

// SetDeviceMapperDevices tells the Tracker which device-mapper devices the
// node had. With them, the Tracker finds the lines about a device-mapper
// device of the volume. Without them, every such line is ResultNotLinked.
func (t *Tracker) SetDeviceMapperDevices(devices []DeviceMapperDevice) {
	t.deviceMapperDevices = devices
}

// deviceMapperName returns the name of a device-mapper device at the time
// of a kernel line. It returns false if the Tracker knows no name of the
// device for that time.
//
// A DeviceMapperDevice gives the name when all of these hold:
//   - It started at or before the time of the line.
//   - It has no end, or it ended after the time of the line.
//   - The node did not boot between its start and the line. A boot
//     removes every device-mapper device.
//
// The two logs do not take their times in the same way. The program that
// creates a device writes its line before it acts. The system log gives a
// kernel line its time when it gets the line, a short time after the
// kernel wrote it. So the time of a kernel line can be a little late, and
// a line that the kernel wrote just before the removal of a device can
// have a time after the end. deviceMapperName then returns false.
func (t *Tracker) deviceMapperName(device string, at time.Time) (name string, ok bool) {
	for _, d := range t.deviceMapperDevices {
		if d.Device != device {
			continue
		}
		started := !at.Before(d.From)
		ended := !d.To.IsZero() && !at.Before(d.To)
		goneInBoot := d.From.Before(t.lastBoot)
		if started && !ended && !goneInBoot {
			return d.Name, true
		}
	}
	return "", false
}

// eventOnDeviceMapperDevice returns an event of the given kind for a line
// that names a device-mapper device. The device is the object of the event.
//
// It adds the field "target" to the given fields, with the name of the
// volume, and names it in InferredFields. This is the same field that an
// event on an NVMe block device of the volume has.
//
// The Result is ResultEvent if the device is the device of the volume. It
// is ResultNotLinked if the tool does not know the name of the device at
// the time of the line, and ResultNone if the device has another name.
func (t *Tracker) eventOnDeviceMapperDevice(line Line, kind event.Kind, device string, fields map[string]string) (event.Event, Result) {
	name, ok := t.deviceMapperName(device, line.Time)
	if !ok {
		return event.Event{}, ResultNotLinked
	}
	if name != t.volume.Name {
		return event.Event{}, ResultNone
	}
	fields["target"] = t.volume.Name

	e := kernelEvent(line, kind, device, fields)
	e.InferredFields = []string{"target"}
	return e, ResultEvent
}
