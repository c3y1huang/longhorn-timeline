package kernel

import (
	"testing"
	"time"
)

// clock returns a time of day on the day of the tests, for example
// 07:05:00.
func clock(timeOfDay string) time.Time {
	t, err := time.Parse(time.TimeOnly, timeOfDay)
	if err != nil {
		panic(err)
	}
	return time.Date(2026, 11, 25, t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// at returns the step with the time of its line set.
func at(timeOfDay string, s step) step {
	s.at = clock(timeOfDay)
	return s
}

// mountedOn is a step for the line that ext4 writes after a mount on the
// device, with the given result. An event is an event of vol-1.
func mountedOn(device string, want Result) step {
	message := "EXT4-fs (" + device + "): mounted filesystem " + fsUUID + " r/w with ordered data mode. Quota mode: none."
	if want != ResultEvent {
		return step{message: message, want: want}
	}
	return filesystemEvent(message, device,
		map[string]string{"to": "mounted", "fs": "ext4", "uuid": fsUUID, "mode": "r/w", "journal": "with ordered data mode"})
}

// vol1TrackerWith returns a new Tracker for vol-1 that has the
// device-mapper devices.
func vol1TrackerWith(devices ...DeviceMapperDevice) *Tracker {
	tracker := vol1Tracker()
	tracker.SetDeviceMapperDevices(devices)
	return tracker
}

// The device-mapper device of vol-1 is dm-0. The lines name only dm-0.
func TestTrackerDeviceMapperDevice(t *testing.T) {
	tracker := vol1TrackerWith(DeviceMapperDevice{Device: "dm-0", Name: "vol-1", From: clock("07:00:00")})
	runTracker(t, tracker, []step{
		at("07:05:00", mountedOn("dm-0", ResultEvent)),
		at("07:05:01", filesystemEvent("EXT4-fs warning (device dm-0): ext4_end_bio:368: I/O error 10 writing to inode 12 starting block 34)", "dm-0",
			map[string]string{"to": "warning", "fs": "ext4", "function": "ext4_end_bio", "message": "I/O error 10 writing to inode 12 starting block 34)"})),

		// The line of the journal has the inode of the journal after the
		// device name.
		at("07:05:02", filesystemEvent("Aborting journal on device dm-0-8.", "dm-0",
			map[string]string{"to": "journal aborted"})),
		at("07:05:03", filesystemEvent("XFS (dm-0): log I/O error -5", "dm-0",
			map[string]string{"to": "log I/O error", "fs": "xfs", "error": "-5"})),

		at("07:05:04", blockEvent("Buffer I/O error on dev dm-0, logical block 0, async page read", "dm-0",
			map[string]string{"to": "buffer I/O error", "block": "0", "op": "async page read"})),
		at("07:05:05", blockEvent("Buffer I/O error on dev dm-0, logical block 7, lost async page write", "dm-0",
			map[string]string{"to": "buffer I/O error", "block": "7", "op": "lost async page write"})),

		// A device with no name known.
		at("07:05:06", mountedOn("dm-1", ResultNotLinked)),
		at("07:05:07", step{message: "Buffer I/O error on dev dm-1, logical block 0, async page read", want: ResultNotLinked}),
	})
}

// A device has its name from its start to its end. The time of a kernel
// line can be a little late, so a line at the end or just after it is not
// linked: the device may be gone, and the number may be free.
func TestTrackerDeviceMapperDeviceTimes(t *testing.T) {
	tracker := vol1TrackerWith(DeviceMapperDevice{Device: "dm-0", Name: "vol-1", From: clock("07:10:00"), To: clock("07:20:00")})
	runTracker(t, tracker, []step{
		at("07:09:59", mountedOn("dm-0", ResultNotLinked)),
		at("07:10:00", mountedOn("dm-0", ResultEvent)),
		at("07:19:59", mountedOn("dm-0", ResultEvent)),
		at("07:20:00", mountedOn("dm-0", ResultNotLinked)),
		at("07:20:01", mountedOn("dm-0", ResultNotLinked)),
	})
}

// The kernel gives the number of a removed device to the next device. A
// line about a device with another name is not an event, and it is not
// counted.
func TestTrackerDeviceMapperDeviceOtherName(t *testing.T) {
	tracker := vol1TrackerWith(
		DeviceMapperDevice{Device: "dm-0", Name: "vol-1", From: clock("07:00:00"), To: clock("07:10:00")},
		DeviceMapperDevice{Device: "dm-0", Name: "res-vol-1", From: clock("07:10:00"), To: clock("07:20:00")},
		DeviceMapperDevice{Device: "dm-0", Name: "vol-1", From: clock("07:20:00")},

		// The name of an object of vol-1 is not the name of vol-1.
		DeviceMapperDevice{Device: "dm-1", Name: "vol-1-r-501dc78a", From: clock("07:00:00")},
	)
	runTracker(t, tracker, []step{
		at("07:05:00", mountedOn("dm-0", ResultEvent)),
		at("07:15:00", mountedOn("dm-0", ResultNone)),
		at("07:15:01", step{message: "Buffer I/O error on dev dm-0, logical block 0, async page read"}),
		at("07:25:00", mountedOn("dm-0", ResultEvent)),

		at("07:25:01", mountedOn("dm-1", ResultNone)),
	})
}

// A boot removes every device-mapper device. The list has no end for the
// device, because the log that the list is from has no line for a boot.
func TestTrackerDeviceMapperDeviceBoot(t *testing.T) {
	const boot = "Linux version 6.12.0-160000.5-default (geeko@buildhost) (gcc (SUSE Linux) 15.1.1)"
	tracker := vol1TrackerWith(
		DeviceMapperDevice{Device: "dm-0", Name: "vol-1", From: clock("07:00:00")},

		// After the boot, the number goes to another volume, and vol-1
		// gets a new device.
		DeviceMapperDevice{Device: "dm-0", Name: "res-vol-1", From: clock("07:40:00")},
		DeviceMapperDevice{Device: "dm-1", Name: "vol-1", From: clock("07:41:00")},
	)
	runTracker(t, tracker, []step{
		at("07:05:00", mountedOn("dm-0", ResultEvent)),
		at("07:30:00", step{message: boot}),

		// The old device of vol-1 is gone, and no new device has the
		// number yet.
		at("07:31:00", mountedOn("dm-0", ResultNotLinked)),

		at("07:42:00", mountedOn("dm-0", ResultNone)),
		at("07:42:01", mountedOn("dm-1", ResultEvent)),
	})
}
