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

	// The next fields are for a step that wants ResultEvent.
	device   string            // object of the event
	fields   map[string]string // fields of the event
	inferred []string          // InferredFields of the event
}

func connected(device, name string) string {
	return "nvme " + device + `: new ctrl: NQN "` + longhornNQN + name + `", addr 10.42.1.21:20013`
}

func removed(device, name string) string {
	return "nvme " + device + `: Removing ctrl: NQN "` + longhornNQN + name + `"`
}

// run gives the steps to a new Tracker for the volume vol-1, in order.
func run(t *testing.T, steps []step) {
	t.Helper()
	at := time.Date(2026, 11, 25, 7, 25, 17, 548123000, time.UTC)
	tracker := NewTracker(&resolve.Volume{
		Name:    "vol-1",
		Objects: []resolve.Object{{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"}},
	})

	for i, s := range steps {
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
		if !got.Time.Equal(at) || got.Source != event.SourceKernel || got.Kind != event.KindNVMe || got.Type != event.TypeState {
			t.Errorf("step %d %q: event = %+v, want time %s, source kernel, kind nvme, type state", i, s.message, got, at)
		}
	}
}

// The messages are in the order of a real log: nvme1 is first used for
// discovery and for another volume, then for vol-1. It loses its target
// and tries to connect again, while nvme2 connects to the same target.
func TestTrackerFollowsDevices(t *testing.T) {
	target := []string{"target"}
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
			fields: map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013"},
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
			message: connected("nvme2", "volume-vol-1"), want: ResultEvent, device: "nvme2",
			fields: map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013"},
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
			fields: map[string]string{"to": "connected", "target": "vol-1-r-501dc78a", "snapshot": "snap-0f1e2d3c", "addr": "10.42.1.21:20013"},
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
			fields: map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013"},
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
			fields: map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013"},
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

func TestTrackerBlockDevice(t *testing.T) {
	run(t, []step{
		{message: "block nvme0n1: no available path - failing I/O", want: ResultNotLinked},
		{message: "block nvme0n1: no usable path - requeuing I/O", want: ResultNotLinked},
		{message: "Buffer I/O error on dev nvme0n1, logical block 0, async page read", want: ResultNotLinked},
		{message: "block nvme0n1: the capability attribute has been deprecated."},
		{message: "nvme0n1: p1 p2 p3"},
		{message: "EXT4-fs (nvme0n1p2): mounted filesystem"},
	})
}
