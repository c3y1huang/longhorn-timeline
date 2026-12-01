package timeline

import (
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/source/instancemanager"
)

// clockTime returns a time of day on the day of the tests, for example
// 07:24:39.
func clockTime(clock string) time.Time {
	t, err := time.Parse(time.TimeOnly, clock)
	if err != nil {
		panic(err)
	}
	return time.Date(2026, 11, 25, t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// nvmeEvent is a kernel event of node-1 about an NVMe device.
func nvmeEvent(clock, device string, fields map[string]string) event.Event {
	return event.Event{
		Time: clockTime(clock), Node: "node-1", Source: event.SourceKernel, Kind: event.KindNVMe,
		Object: device, Type: event.TypeState, Fields: fields,
	}
}

// connectedTo is the event of a line that connects the device to the
// target. subsystem is what the tool inferred.
func connectedTo(clock, device, target, subsystem string) event.Event {
	return nvmeEvent(clock, device, map[string]string{"to": "connected", "target": target, "subsystem": subsystem})
}

func removedFrom(clock, device, target string) event.Event {
	return nvmeEvent(clock, device, map[string]string{"to": "removed", "target": target})
}

// The line that creates the device-mapper device of vol-1 is from 07:24:39
// on node-1.
func TestCheckSubsystem(t *testing.T) {
	agrees := func(subsystem string) *SubsystemCheck {
		return &SubsystemCheck{Result: SubsystemAgrees, KernelSubsystem: subsystem}
	}
	notChecked := func(reason string) *SubsystemCheck {
		return &SubsystemCheck{Result: SubsystemNotChecked, Reason: reason}
	}
	snapshotOfReplica := nvmeEvent("07:24:00", "nvme1", map[string]string{
		"to": "connected", "target": "vol-1-r-aaa", "snapshot": "snap-1", "subsystem": "nvme1",
	})
	otherNode := connectedTo("07:24:38", "nvme1", "vol-1", "nvme1")
	otherNode.Node = "node-2"

	tests := []struct {
		name         string
		controller   string
		namespace    string
		ublk         bool
		events       []event.Event
		noKernelLog  bool
		want         *SubsystemCheck
		wantNoResult bool
	}{
		{
			name: "the controller started the subsystem", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{connectedTo("07:24:38", "nvme1", "vol-1", "nvme1")},
			want:   agrees("nvme1"),
		},
		{
			name: "the controller joined the subsystem of another one", controller: "nvme2", namespace: "nvme1n1",
			events: []event.Event{
				connectedTo("07:20:00", "nvme1", "vol-1", "nvme1"),
				connectedTo("07:24:38", "nvme2", "vol-1", "nvme1"),
			},
			want: agrees("nvme1"),
		},
		{
			name: "the tool inferred another subsystem", controller: "nvme2", namespace: "nvme2n1",
			events: []event.Event{connectedTo("07:24:38", "nvme2", "vol-1", "nvme1")},
			want:   &SubsystemCheck{Result: SubsystemDiffers, KernelSubsystem: "nvme1"},
		},
		{
			name: "connect line at the time of the creation line", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{connectedTo("07:24:39", "nvme1", "vol-1", "nvme1")},
			want:   agrees("nvme1"),
		},
		{
			// A state line does not change the subsystem.
			name: "state line between the connect line and the creation line", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{
				connectedTo("07:24:30", "nvme1", "vol-1", "nvme1"),
				nvmeEvent("07:24:35", "nvme1", map[string]string{"to": "error recovery", "target": "vol-1"}),
				nvmeEvent("07:24:37", "nvme1", map[string]string{"to": "reconnected", "target": "vol-1"}),
			},
			want: agrees("nvme1"),
		},
		{
			name: "later connect lines do not count", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{
				connectedTo("07:24:38", "nvme1", "vol-1", "nvme1"),
				removedFrom("07:30:00", "nvme1", "vol-1"),
				connectedTo("07:31:00", "nvme1", "vol-1", "nvme5"),
			},
			want: agrees("nvme1"),
		},

		{
			name: "controller removed before the creation line", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{
				connectedTo("07:20:00", "nvme1", "vol-1", "nvme1"),
				removedFrom("07:22:00", "nvme1", "vol-1"),
			},
			want: notChecked(noConnectLine),
		},
		{
			name: "connect line with a time after the creation line", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{
				connectedTo("07:20:00", "nvme1", "vol-1", "nvme1"),
				removedFrom("07:22:00", "nvme1", "vol-1"),
				connectedTo("07:24:40", "nvme1", "vol-1", "nvme1"),
			},
			want: notChecked(connectLineLater),
		},
		{
			name: "only a connect line after the creation line", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{connectedTo("07:24:40", "nvme1", "vol-1", "nvme1")},
			want:   notChecked(connectLineLater),
		},
		{
			// The next line removes the controller, so the connect
			// line is not in the log. The connect after it is for a
			// new connection.
			name: "removal after the creation line, then a connect", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{
				removedFrom("07:30:00", "nvme1", "vol-1"),
				connectedTo("09:00:00", "nvme1", "vol-1", "nvme1"),
			},
			want: notChecked(noConnectLine),
		},
		{
			// The name nvme1 was used for a snapshot of a replica of
			// the same volume.
			name: "controller connected to a snapshot of a replica", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{snapshotOfReplica},
			want:   notChecked(noConnectLine),
		},
		{
			name: "snapshot of a replica before, the volume after", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{snapshotOfReplica, connectedTo("07:24:40", "nvme1", "vol-1", "nvme1")},
			want:   notChecked(connectLineLater),
		},
		{
			name: "connect to a replica after the creation line", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{connectedTo("07:24:40", "nvme1", "vol-1-r-aaa", "nvme1")},
			want:   notChecked(noConnectLine),
		},
		{
			name: "events of another controller and of another node", controller: "nvme1", namespace: "nvme1n1",
			events: []event.Event{connectedTo("07:24:38", "nvme2", "vol-1", "nvme1"), otherNode},
			want:   notChecked(noConnectLine),
		},
		{
			name: "no kernel events", controller: "nvme1", namespace: "nvme1n1",
			want: notChecked(noConnectLine),
		},

		{
			name: "no kernel log of the node", controller: "nvme1", namespace: "nvme1n1", noKernelLog: true,
			want: notChecked(noKernelLogOfNode),
		},
		{
			name: "no controller on the creation line", namespace: "nvme1n1",
			events: []event.Event{connectedTo("07:24:38", "nvme1", "vol-1", "nvme1")},
			want:   notChecked(noControllerOnLine),
		},
		{
			name: "no namespace on the creation line", controller: "nvme1",
			events: []event.Event{connectedTo("07:24:38", "nvme1", "vol-1", "nvme1")},
			want:   notChecked(noControllerOnLine),
		},
		{
			name: "namespace is not an NVMe block device", controller: "nvme1", namespace: "sda",
			events: []event.Event{connectedTo("07:24:38", "nvme1", "vol-1", "nvme1")},
			want:   notChecked(noControllerOnLine),
		},

		{name: "ublk device", ublk: true, wantNoResult: true},
		{
			// The message of the line says that it is a ublk device.
			// The fields do not.
			name: "ublk device with a controller on the line", ublk: true, controller: "nvme1", namespace: "nvme1n1",
			events:       []event.Event{connectedTo("07:24:38", "nvme1", "vol-1", "nvme1")},
			wantNoResult: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			device := instancemanager.DMDevice{
				Node: "node-1", Device: "dm-0", Name: "vol-1",
				Start:             instancemanager.LogPosition{Time: clockTime("07:24:39")},
				ControllerAtStart: tt.controller, NamespaceAtStart: tt.namespace, Ublk: tt.ublk,
			}
			got := checkSubsystem(device, "vol-1", tt.events, !tt.noKernelLog)

			switch {
			case tt.wantNoResult:
				if got != nil {
					t.Errorf("checkSubsystem() = %+v, want no result", *got)
				}
			case got == nil:
				t.Errorf("checkSubsystem() = no result, want %+v", *tt.want)
			case *got != *tt.want:
				t.Errorf("checkSubsystem() = %+v, want %+v", *got, *tt.want)
			}
		})
	}
}
