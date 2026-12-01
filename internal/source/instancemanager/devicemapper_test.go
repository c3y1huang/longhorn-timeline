package instancemanager

import (
	"slices"
	"testing"
	"time"
)

const dmLogFile = "nodes/node-1.zip/node-1/logs/instance-manager-v2.log"

// The helpers below make the lines of a node file. clock is the time of
// day, for example 07:24:39.

func dmLine(clock, message, fields string) string {
	return linePrefix + `time="2026-11-25T` + clock + `Z" level=info msg="` + message + `"` + fields
}

func nameField(name string) string { return " name=" + name }

func creatingLine(clock, name, controller, namespace string) string {
	return dmLine(clock, creatingDMDeviceNVMe, " controllerName="+controller+nameField(name)+" namespaceName="+namespace)
}

func deviceNodeLine(clock, name, numbers string) string {
	return dmLine(clock, "Creating device /dev/longhorn/"+name+" "+numbers, ` func=util.mknod file="device.go:248"`)
}

// at returns the position of a line in dmLogFile.
func at(clock string, line int) LogPosition {
	t, err := time.Parse(time.TimeOnly, clock)
	if err != nil {
		panic(err)
	}
	return LogPosition{
		Time: time.Date(2026, 11, 25, t.Hour(), t.Minute(), t.Second(), 0, time.UTC),
		File: dmLogFile,
		Line: line,
	}
}

// track gives the lines to a new tracker, as the lines of dmLogFile.
func track(t *testing.T, lines ...string) []DMDevice {
	t.Helper()
	tracker := NewDMTracker("node-1")
	for i, line := range lines {
		entry, ok := Parse(line)
		if !ok {
			t.Fatalf("Parse(%q) = false, want true", line)
		}
		tracker.Add(entry, dmLogFile, i+1)
	}
	return tracker.Devices()
}

func checkDMDevices(t *testing.T, got, want []DMDevice) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("devices =\n%+v\nwant\n%+v", got, want)
	}
}

// The lines of the node ip-10-0-1-73 in a support bundle of Longhorn
// v1.13.1, with fewer fields and with the seconds rounded.
func TestDMTracker(t *testing.T) {
	const (
		volume   = "longhorn-testvol-jpi5wz"
		restored = "res-longhorn-testvol-jpi5wz"
		snapshot = "longhorn-testvol-jpi5wz-r-501dc78a-snap-snap-e1d08e80a9da455e"
	)
	got := track(t,
		creatingLine("07:24:39", volume, "nvme0", "nvme0n1"),
		dmLine("07:24:39", "Creating linear dm device with table '0 2097152 linear /dev/nvme0n1 0'", nameField(volume)),
		dmLine("07:24:39", "Device /dev/mapper/"+volume+" is created and ready", nameField(volume)),
		deviceNodeLine("07:24:39", volume, "254:0"),
		dmLine("07:24:53", "Suspending linear dm device", nameField(volume)),
		dmLine("07:24:54", "Resuming linear dm device", nameField(volume)),

		// The device file of a snapshot has the NVMe block device behind
		// it, and no device-mapper device.
		dmLine("07:25:02", skippingDMDeviceNVMe, nameField(snapshot)),
		deviceNodeLine("07:25:02", snapshot, "259:3"),

		creatingLine("07:25:17", restored, "nvme1", "nvme1n1"),
		deviceNodeLine("07:25:17", restored, "254:1"),

		// The instance-manager removes the device and creates it again.
		// The block device has the same name, on a new controller.
		dmLine("07:33:57", removingDMDevice, nameField(restored)),
		creatingLine("07:34:03", restored, "nvme2", "nvme1n1"),
		deviceNodeLine("07:34:03", restored, "254:1"),
	)
	checkDMDevices(t, got, []DMDevice{
		{Node: "node-1", Device: "dm-0", Name: volume, Start: at("07:24:39", 1), ControllerAtStart: "nvme0", NamespaceAtStart: "nvme0n1"},
		{Node: "node-1", Device: "dm-1", Name: restored, Start: at("07:25:17", 9), End: at("07:33:57", 11), ControllerAtStart: "nvme1", NamespaceAtStart: "nvme1n1"},
		{Node: "node-1", Device: "dm-1", Name: restored, Start: at("07:34:03", 12), ControllerAtStart: "nvme2", NamespaceAtStart: "nvme1n1"},
	})
}

// A removal fails when the device is busy. The device stays, and the
// instance-manager puts the new block device under it. It then creates the
// device file again, with no line that it creates a device-mapper device.
func TestDMTrackerRemovalFailsOnBusyDevice(t *testing.T) {
	got := track(t,
		creatingLine("07:00:00", "vol-1", "nvme0", "nvme0n1"),
		deviceNodeLine("07:00:00", "vol-1", "254:0"),
		dmLine("07:10:00", removingDMDevice, nameField("vol-1")),
		dmLine("07:10:00", dmDeviceStillBusy, nameField("vol-1")+` error="device or resource busy"`),
		dmLine("07:10:01", "Linear dm device is busy, replacing the target device for NVMe/TCP initiator", nameField("vol-1")),
		deviceNodeLine("07:10:01", "vol-1", "254:0"),
	)
	checkDMDevices(t, got, []DMDevice{
		{Node: "node-1", Device: "dm-0", Name: "vol-1", Start: at("07:00:00", 1), ControllerAtStart: "nvme0", NamespaceAtStart: "nvme0n1"},
	})
}

// The busy line takes back only the removal right before it.
func TestDMTrackerBusyLineAfterNewDevice(t *testing.T) {
	got := track(t,
		creatingLine("07:00:00", "vol-1", "nvme0", "nvme0n1"),
		deviceNodeLine("07:00:00", "vol-1", "254:0"),
		dmLine("07:10:00", removingDMDevice, nameField("vol-1")),
		creatingLine("07:20:00", "vol-2", "nvme1", "nvme1n1"),
		deviceNodeLine("07:20:00", "vol-2", "254:0"),
		dmLine("07:30:00", dmDeviceStillBusy, nameField("vol-1")),
	)
	checkDMDevices(t, got, []DMDevice{
		{Node: "node-1", Device: "dm-0", Name: "vol-1", Start: at("07:00:00", 1), End: at("07:10:00", 3), ControllerAtStart: "nvme0", NamespaceAtStart: "nvme0n1"},
		{Node: "node-1", Device: "dm-0", Name: "vol-2", Start: at("07:20:00", 4), ControllerAtStart: "nvme1", NamespaceAtStart: "nvme1n1"},
	})
}

// A new device ends the device that had the same number or the same name,
// when the log has no line for its removal.
func TestDMTrackerNewDeviceEndsOldDevice(t *testing.T) {
	got := track(t,
		creatingLine("07:00:00", "vol-1", "nvme0", "nvme0n1"),
		deviceNodeLine("07:00:00", "vol-1", "254:0"),
		creatingLine("07:10:00", "vol-2", "nvme1", "nvme1n1"),
		deviceNodeLine("07:10:00", "vol-2", "254:0"), // the number of vol-1
		creatingLine("07:20:00", "vol-2", "nvme2", "nvme2n1"),
		deviceNodeLine("07:20:00", "vol-2", "254:3"), // the name of the device before
	)
	checkDMDevices(t, got, []DMDevice{
		{Node: "node-1", Device: "dm-0", Name: "vol-1", Start: at("07:00:00", 1), End: at("07:10:00", 3), ControllerAtStart: "nvme0", NamespaceAtStart: "nvme0n1"},
		{Node: "node-1", Device: "dm-0", Name: "vol-2", Start: at("07:10:00", 3), End: at("07:20:00", 5), ControllerAtStart: "nvme1", NamespaceAtStart: "nvme1n1"},
		{Node: "node-1", Device: "dm-3", Name: "vol-2", Start: at("07:20:00", 5), ControllerAtStart: "nvme2", NamespaceAtStart: "nvme2n1"},
	})
}

// The line with the numbers starts a device only when the instance-manager
// said before that it creates a device-mapper device with that name.
func TestDMTrackerNoDevice(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
	}{
		{"only the line with the numbers", []string{
			deviceNodeLine("07:00:00", "vol-1", "254:0"),
		}},
		{"creation was skipped after all", []string{
			creatingLine("07:00:00", "vol-1", "nvme0", "nvme0n1"),
			dmLine("07:00:01", skippingDMDeviceNVMe, nameField("vol-1")),
			deviceNodeLine("07:00:01", "vol-1", "259:3"),
		}},
		{"creation failed and the device was removed", []string{
			creatingLine("07:00:00", "vol-1", "nvme0", "nvme0n1"),
			dmLine("07:00:05", removingDMDevice, nameField("vol-1")),
			deviceNodeLine("07:00:06", "vol-1", "259:3"),
		}},
		{"numbers of another name", []string{
			creatingLine("07:00:00", "vol-1", "nvme0", "nvme0n1"),
			deviceNodeLine("07:00:00", "vol-2", "254:0"),
		}},
		{"line without a name", []string{
			dmLine("07:00:00", creatingDMDeviceNVMe, ""),
			deviceNodeLine("07:00:00", "vol-1", "254:0"),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkDMDevices(t, track(t, tt.lines...), nil)
		})
	}
}

// A ublk device has no NVMe controller. The message says that the device
// is a ublk device.
func TestDMTrackerUblk(t *testing.T) {
	got := track(t,
		dmLine("07:00:00", creatingDMDeviceUblk, nameField("vol-1")),
		deviceNodeLine("07:00:00", "vol-1", "254:0"),
	)
	checkDMDevices(t, got, []DMDevice{
		{Node: "node-1", Device: "dm-0", Name: "vol-1", Start: at("07:00:00", 1), Ublk: true},
	})
}

// An NVMe/TCP line without a controller is not a ublk device.
func TestDMTrackerNVMeWithoutController(t *testing.T) {
	got := track(t,
		dmLine("07:00:00", creatingDMDeviceNVMe, nameField("vol-1")),
		deviceNodeLine("07:00:00", "vol-1", "254:0"),
	)
	checkDMDevices(t, got, []DMDevice{
		{Node: "node-1", Device: "dm-0", Name: "vol-1", Start: at("07:00:00", 1)},
	})
}
