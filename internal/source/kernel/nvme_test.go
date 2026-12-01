package kernel

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

const (
	discoveryNQN = "nqn.2014-08.org.nvmexpress.discovery"
	hostNQN      = ", hostnqn: nqn.2014-08.org.nvmexpress:uuid:1b4e28ba-2fa1-11d2-883f-0016d3cca427"
)

func TestParseDeviceChange(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    deviceChange
		wantOK  bool
	}{
		{
			name:    "connected",
			message: `nvme nvme1: new ctrl: NQN "` + longhornNQN + `vol-1-e-0", addr 10.42.1.21:20013`,
			want:    deviceChange{device: "nvme1", to: "connected", nqn: longhornNQN + "vol-1-e-0", addr: "10.42.1.21:20013"},
			wantOK:  true,
		},
		{
			name:    "connected, with the host NQN",
			message: `nvme nvme12: new ctrl: NQN "` + longhornNQN + `vol-1-e-0", addr 10.42.1.21:20013` + hostNQN,
			want:    deviceChange{device: "nvme12", to: "connected", nqn: longhornNQN + "vol-1-e-0", addr: "10.42.1.21:20013"},
			wantOK:  true,
		},
		{
			name:    "removed",
			message: `nvme nvme1: Removing ctrl: NQN "` + longhornNQN + `vol-1-e-0"`,
			want:    deviceChange{device: "nvme1", to: "removed", nqn: longhornNQN + "vol-1-e-0"},
			wantOK:  true,
		},
		{
			name:    "discovery",
			message: `nvme nvme0: new ctrl: NQN "` + discoveryNQN + `", addr 10.42.1.21:20013`,
			want:    deviceChange{device: "nvme0", to: "connected", nqn: discoveryNQN, addr: "10.42.1.21:20013"},
			wantOK:  true,
		},
		{name: "queues", message: "nvme nvme1: creating 2 I/O queues."},
		{name: "local disk", message: "nvme nvme0: pci function 0000:00:04.0"},
		{name: "text after the message", message: `nvme nvme1: Removing ctrl: NQN "` + longhornNQN + `vol-1-e-0" again`},
		{name: "empty", message: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseDeviceChange(tt.message)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("parseDeviceChange() = %+v, %t, want %+v, %t", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// A line that connects or removes a device names its target, so each line
// is tested on its own, with a new Tracker.
func TestTrackerDeviceChange(t *testing.T) {
	at := time.Date(2026, 11, 25, 7, 25, 17, 548123000, time.UTC)
	volume := &resolve.Volume{
		Name: "vol-1",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
			{Kind: event.KindReplica, Name: "vol-1-r-501dc78a", Node: "node-2"},
		},
	}
	connect := func(name string) string {
		return `nvme nvme1: new ctrl: NQN "` + longhornNQN + name + `", addr 10.42.1.21:20013`
	}
	remove := func(name string) string {
		return `nvme nvme1: Removing ctrl: NQN "` + longhornNQN + name + `"`
	}

	tests := []struct {
		name    string
		message string
		want    map[string]string // the event fields; nil when the line is not an event
	}{
		{
			name:    "volume",
			message: connect("volume-vol-1") + hostNQN,
			want:    map[string]string{"to": "connected", "target": "vol-1", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
		},
		{
			name:    "engine",
			message: connect("vol-1-e-0"),
			want:    map[string]string{"to": "connected", "target": "vol-1-e-0", "addr": "10.42.1.21:20013", "subsystem": "nvme1"},
		},
		{
			name:    "replica",
			message: remove("vol-1-r-501dc78a"),
			want:    map[string]string{"to": "removed", "target": "vol-1-r-501dc78a"},
		},
		{
			name:    "replica that is not in the bundle's YAML",
			message: remove("vol-1-r-0a1b2c3d"),
			want:    map[string]string{"to": "removed", "target": "vol-1-r-0a1b2c3d"},
		},
		{
			name:    "snapshot of a replica",
			message: connect("vol-1-r-501dc78a-snap-snap-0f1e2d3c"),
			want: map[string]string{
				"to": "connected", "target": "vol-1-r-501dc78a", "snapshot": "snap-0f1e2d3c",
				"addr": "10.42.1.21:20013", "subsystem": "nvme1",
			},
		},
		{
			name:    "snapshot with another name",
			message: remove("vol-1-r-0a1b2c3d-snap-before-upgrade"),
			want:    map[string]string{"to": "removed", "target": "vol-1-r-0a1b2c3d", "snapshot": "before-upgrade"},
		},

		// Another volume whose name has the name of this volume in it.
		{name: "other volume, longer name at the start", message: connect("volume-res-vol-1")},
		{name: "other volume, longer name at the end", message: connect("volume-vol-1-copy")},
		{name: "engine of another volume", message: connect("res-vol-1-e-0")},
		{name: "replica of another volume", message: remove("vol-10-r-501dc78a")},
		{name: "snapshot of a replica of another volume", message: connect("res-vol-1-r-501dc78a-snap-snap-0f1e2d3c")},

		{name: "discovery", message: `nvme nvme0: new ctrl: NQN "` + discoveryNQN + `", addr 10.42.1.21:20013`},
		{name: "not from Longhorn", message: `nvme nvme1: new ctrl: NQN "nqn.2016-06.io.spdk:vol-1-e-0", addr 10.42.1.21:20013`},
		{name: "not a device change", message: "nvme nvme1: creating 2 I/O queues."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, result := NewTracker(volume).Match(Line{Time: at, Message: tt.message})
			if tt.want == nil {
				if result != ResultNone {
					t.Fatalf("Match() = %+v, result %d, want no event", got, result)
				}
				return
			}
			if result != ResultEvent {
				t.Fatalf("Match() result = %d, want an event", result)
			}
			// The line names every field but the subsystem, which only a
			// "connected" event has.
			var wantInferred []string
			if tt.want["to"] == "connected" {
				wantInferred = []string{"subsystem"}
			}
			if !slices.Equal(got.InferredFields, wantInferred) {
				t.Errorf("InferredFields = %v, want %v", got.InferredFields, wantInferred)
			}
			if !maps.Equal(got.Fields, tt.want) {
				t.Errorf("Fields = %v, want %v", got.Fields, tt.want)
			}
			if !got.Time.Equal(at) || got.Source != event.SourceKernel || got.Kind != event.KindNVMe ||
				got.Object != "nvme1" || got.Type != event.TypeState {
				t.Errorf("event = %+v, want time %s, source kernel, kind nvme, object nvme1, type state", got, at)
			}
		})
	}
}
