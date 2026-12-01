package kernel

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// step is one kernel message that a test gives to a Tracker, with the
// result that the test expects.
type step struct {
	message string
	want    Result

	// at is the time of the line. A zero time stands for stepTime.
	at time.Time

	// The next fields are for a step that wants ResultEvent.
	kind     event.Kind        // kind of the event; KindNVMe if empty
	device   string            // object of the event
	fields   map[string]string // fields of the event
	inferred []string          // InferredFields of the event
}

// longhornNQN is how the NQN of a Longhorn target starts.
const longhornNQN = resolve.LonghornNQN

func connected(device, name string) string {
	return "nvme " + device + `: new ctrl: NQN "` + longhornNQN + name + `", addr 10.42.1.21:20013`
}

func removed(device, name string) string {
	return "nvme " + device + `: Removing ctrl: NQN "` + longhornNQN + name + `"`
}

// stepTime is the time of a step that has no time of its own.
var stepTime = time.Date(2026, 11, 25, 7, 25, 17, 548123000, time.UTC)

// vol1Tracker returns a new Tracker for the volume vol-1.
func vol1Tracker() *Tracker {
	return NewTracker(&resolve.Volume{
		Name:    "vol-1",
		Objects: []resolve.Object{{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"}},
	})
}

// run gives the steps to a new Tracker for the volume vol-1, in order.
func run(t *testing.T, steps []step) {
	t.Helper()
	runTracker(t, vol1Tracker(), steps)
}

// runTracker gives the steps to the tracker, in order.
func runTracker(t *testing.T, tracker *Tracker, steps []step) {
	t.Helper()
	for i, s := range steps {
		at := s.at
		if at.IsZero() {
			at = stepTime
		}
		got, result := tracker.Match(Line{Time: at, Message: s.message})
		if result != s.want {
			t.Errorf("step %d %q: result = %d, want %d", i, s.message, result, s.want)
			continue
		}
		if result != ResultEvent {
			continue
		}
		if got.Object != s.device || !maps.Equal(got.Fields, s.fields) || !slices.Equal(got.InferredFields, s.inferred) {
			t.Errorf("step %d %q:\n got device %s, fields %v, inferred %v\nwant device %s, fields %v, inferred %v",
				i, s.message, got.Object, got.Fields, got.InferredFields, s.device, s.fields, s.inferred)
		}
		kind := s.kind
		if kind == "" {
			kind = event.KindNVMe
		}
		if !got.Time.Equal(at) || got.Source != event.SourceKernel || got.Kind != kind || got.Type != event.TypeState {
			t.Errorf("step %d %q: event = %+v, want time %s, source kernel, kind %s, type state", i, s.message, got, at, kind)
		}
	}
}

// The messages are in the order of a real log: nvme1 is first used for
// discovery and for another volume, then for vol-1. It loses its target
// and tries to connect again, while nvme2 connects to the same target.
func TestTrackerFollowsDevices(t *testing.T) {
	target := []string{"target"}
	subsystem := []string{"subsystem"}
	run(t, []step{
		{message: `nvme nvme1: new ctrl: NQN "` + discoveryNQN + `", addr 10.42.1.21:20007`},
		{message: `nvme nvme1: Removing ctrl: NQN "` + discoveryNQN + `"`},

		{message: "nvme nvme1: creating 4 I/O queues."},
		{message: "nvme nvme1: mapped 4/0/0 default/read/poll queues."},
		{message: connected("nvme1", "res-vol-1-r-501dc78a-snap-snap-0f1e2d3c")},
		{message: "nvme nvme1: starting error recovery in 2 seconds"},
		{message: removed("nvme1", "res-vol-1-r-501dc78a-snap-snap-0f1e2d3c")},

		{message: "nvme nvme1: creating 4 I/O queues."},
		{message: "nvme nvme1: mapped 4/0/0 default/read/poll queues."},
		{
			message: connected("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields:   map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
			inferred: subsystem,
		},
		{
			message: "nvme nvme1: starting error recovery in 2 seconds", want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "error recovery", "target": "vol-1"}, inferred: target,
		},
		{
			message: "nvme nvme1: failed nvme_keep_alive_end_io error=10", want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "keep-alive failed", "error": "10", "target": "vol-1"}, inferred: target,
		},
		{message: "nvme nvme1: Reconnecting in 2 seconds..."},
		{message: "nvme nvme1: failed to connect socket: -111"},
		{
			message: "nvme nvme1: Failed reconnect attempt 1/15", want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "reconnect failed", "attempt": "1/15", "target": "vol-1"}, inferred: target,
		},

		{message: "nvme nvme2: creating 4 I/O queues."},
		{
			// nvme2 joins the subsystem of nvme1.
			message: connected("nvme2", "volume-vol-1"), want: ResultEvent, device: "nvme2",
			fields:   map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
			inferred: subsystem,
		},
		{
			message: "nvme nvme1: Failed reconnect attempt 2", want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "reconnect failed", "attempt": "2", "target": "vol-1"}, inferred: target,
		},
		{
			message: "nvme nvme1: Successfully reconnected (attempt 3/15)", want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "reconnected", "attempt": "3/15", "target": "vol-1"}, inferred: target,
		},
		{
			message: "nvme nvme1: starting error recovery", want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "error recovery", "target": "vol-1"}, inferred: target,
		},

		{
			message: removed("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields: map[string]string{"to": "removed", "target": "vol-1"},
		},
		{message: "nvme nvme1: Property Set error: 880, offset 0x14"},
		{message: "nvme nvme1: failed nvme_keep_alive_end_io error=10", want: ResultNotLinked},
		{
			message: "nvme nvme2: starting error recovery in 2 seconds", want: ResultEvent, device: "nvme2",
			fields: map[string]string{"to": "error recovery", "target": "vol-1"}, inferred: target,
		},
	})
}

func TestTrackerSnapshotOfReplica(t *testing.T) {
	run(t, []step{
		{
			message: connected("nvme1", "vol-1-r-501dc78a-snap-snap-0f1e2d3c"), want: ResultEvent, device: "nvme1",
			fields: map[string]string{
				"to": "connected", "target": "vol-1-r-501dc78a", "snapshot": "snap-0f1e2d3c",
				"addr": "10.42.1.21:20013", "subsystem": "nvme1",
			},
			inferred: []string{"subsystem"},
		},
		{
			message: "nvme nvme1: starting error recovery in 2 seconds", want: ResultEvent, device: "nvme1",
			fields:   map[string]string{"to": "error recovery", "target": "vol-1-r-501dc78a", "snapshot": "snap-0f1e2d3c"},
			inferred: []string{"snapshot", "target"},
		},
	})
}

// A boot removes every device without a line for each one.
func TestTrackerBoot(t *testing.T) {
	run(t, []step{
		{
			message: connected("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields:   map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
			inferred: []string{"subsystem"},
		},
		{message: "Linux version 6.12.0-160000.5-default (geeko@buildhost) (gcc (SUSE Linux) 15.1.1)"},
		{message: "nvme nvme1: starting error recovery in 2 seconds", want: ResultNotLinked},
		{message: connected("nvme1", "res-vol-1-e-0")},
		{message: "nvme nvme1: starting error recovery in 2 seconds"},
	})
}

func TestTrackerLeftOut(t *testing.T) {
	run(t, []step{
		{
			message: connected("nvme1", "volume-vol-1"), want: ResultEvent, device: "nvme1",
			fields:   map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
			inferred: []string{"subsystem"},
		},
		{message: connected("nvme2", "volume-res-vol-1")},

		// A message that is not in deviceStates.
		{message: "nvme nvme1: rescanning namespaces.", want: ResultLeftOut},
		{message: "nvme nvme2: rescanning namespaces."},
		{message: "nvme nvme3: rescanning namespaces."},

		// A local disk is never connected with "new ctrl".
		{message: "nvme nvme0: pci function 0000:00:04.0"},
		{message: "nvme nvme0: 2/0/0 default/read/poll queues"},
	})
}

// subsystems gives the messages to a new Tracker for the volume vol-1, in
// order. It returns the subsystem of each device that is connected at the
// end.
func subsystems(messages ...string) map[string]string {
	tracker := NewTracker(&resolve.Volume{
		Name:    "vol-1",
		Objects: []resolve.Object{{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"}},
	})
	for _, message := range messages {
		tracker.Match(Line{Message: message})
	}

	got := map[string]string{}
	for name, device := range tracker.devices {
		got[name] = device.subsystem
	}
	return got
}

func TestTrackerSubsystem(t *testing.T) {
	const boot = "Linux version 6.12.0-160000.5-default (geeko@buildhost) (gcc (SUSE Linux) 15.1.1)"

	tests := []struct {
		name     string
		messages []string
		want     map[string]string
	}{
		{
			name: "each target has its own subsystem",
			messages: []string{
				connected("nvme0", "volume-vol-1"),
				connected("nvme1", "volume-res-vol-1"),
			},
			want: map[string]string{"nvme0": "nvme0", "nvme1": "nvme1"},
		},
		{
			// As in a real log: nvme1 loses its target and tries to
			// connect again, while nvme2 connects to the same target. The
			// block device stays nvme1n1.
			name: "second device joins the subsystem of the first",
			messages: []string{
				connected("nvme1", "volume-vol-1"),
				"nvme nvme1: starting error recovery in 2 seconds",
				"nvme nvme1: Failed reconnect attempt 1/15",
				connected("nvme2", "volume-vol-1"),
			},
			want: map[string]string{"nvme1": "nvme1", "nvme2": "nvme1"},
		},
		{
			name: "subsystem keeps its number after the first device is removed",
			messages: []string{
				connected("nvme1", "volume-vol-1"),
				connected("nvme2", "volume-vol-1"),
				removed("nvme1", "volume-vol-1"),
				connected("nvme3", "volume-vol-1"),
			},
			want: map[string]string{"nvme2": "nvme1", "nvme3": "nvme1"},
		},
		{
			// As in a real log: nvme1 is used for discovery and for a
			// snapshot before it is used for the volume.
			name: "device name is used again for another target",
			messages: []string{
				connected("nvme0", "volume-res-vol-1"),
				`nvme nvme1: new ctrl: NQN "` + discoveryNQN + `", addr 10.42.1.21:20007`,
				`nvme nvme1: Removing ctrl: NQN "` + discoveryNQN + `"`,
				connected("nvme1", "vol-1-r-501dc78a-snap-snap-0f1e2d3c"),
				removed("nvme1", "vol-1-r-501dc78a-snap-snap-0f1e2d3c"),
				connected("nvme1", "volume-vol-1"),
			},
			want: map[string]string{"nvme0": "nvme0", "nvme1": "nvme1"},
		},
		{
			// The subsystem of vol-1 has the number 1 and ends when nvme2
			// is removed. The next one for vol-1 starts with nvme2.
			name: "subsystem ends when its last device is removed",
			messages: []string{
				connected("nvme1", "volume-vol-1"),
				connected("nvme2", "volume-vol-1"),
				removed("nvme1", "volume-vol-1"),
				removed("nvme2", "volume-vol-1"),
				connected("nvme1", "volume-res-vol-1"),
				connected("nvme2", "volume-vol-1"),
			},
			want: map[string]string{"nvme1": "nvme1", "nvme2": "nvme2"},
		},
		{
			name: "boot ends every subsystem",
			messages: []string{
				connected("nvme1", "volume-vol-1"),
				connected("nvme2", "volume-vol-1"),
				boot,
				connected("nvme1", "volume-res-vol-1"),
			},
			want: map[string]string{"nvme1": "nvme1"},
		},
		{
			// The case where subsystemOf is wrong. In the kernel, nvme1 is
			// not gone yet when nvme2 connects, so nvme2 joins its
			// subsystem and the block device is nvme1n1.
			name: "known gap: device connects while the last one is being removed",
			messages: []string{
				connected("nvme1", "volume-vol-1"),
				removed("nvme1", "volume-vol-1"),
				connected("nvme2", "volume-vol-1"),
			},
			want: map[string]string{"nvme2": "nvme2"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := subsystems(test.messages...); !maps.Equal(got, test.want) {
				t.Errorf("subsystems = %v, want %v", got, test.want)
			}
		})
	}
}
