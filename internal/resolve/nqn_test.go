package resolve

import (
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

func TestFindNQN(t *testing.T) {
	v, err := Resolve(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		nqn          string
		want         Object
		wantSnapshot string
		wantOK       bool
	}{
		{
			name:   "volume",
			nqn:    LonghornNQN + "volume-vol-1",
			want:   Object{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
			wantOK: true,
		},
		{
			name:   "engine",
			nqn:    LonghornNQN + "vol-1-e-0",
			want:   Object{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
			wantOK: true,
		},
		{
			name:   "replica that is not in the YAML",
			nqn:    LonghornNQN + "vol-1-r-501dc78a",
			want:   Object{Kind: event.KindReplica, Name: "vol-1-r-501dc78a", NameOnly: true},
			wantOK: true,
		},
		{
			name:         "snapshot of a replica",
			nqn:          LonghornNQN + "vol-1-r-501dc78a-snap-snap-0f1e2d3c",
			want:         Object{Kind: event.KindReplica, Name: "vol-1-r-501dc78a", NameOnly: true},
			wantSnapshot: "snap-0f1e2d3c",
			wantOK:       true,
		},
		{
			name:   "replica while it is rebuilt",
			nqn:    LonghornNQN + "vol-1-r-501dc78a-rebuilding",
			want:   Object{Kind: event.KindReplica, Name: "vol-1-r-501dc78a", NameOnly: true},
			wantOK: true,
		},

		{
			name:   "restore frontend of an engine",
			nqn:    LonghornNQN + "vol-1-e-0-restore",
			want:   Object{Kind: event.KindEngineFrontend, Name: "vol-1-e-0-restore", NameOnly: true},
			wantOK: true,
		},

		// The name has more text than the name of an object.
		{name: "engine with more text", nqn: LonghornNQN + "vol-1-e-0-snapshot"},
		{name: "part of a volume with erasure coding", nqn: LonghornNQN + "shard-vol-1-0"},

		// The name of the volume is part of another name.
		{name: "another volume", nqn: LonghornNQN + "volume-res-vol-1"},
		{name: "engine of another volume", nqn: LonghornNQN + "res-vol-1-e-0"},

		{name: "volume name without the prefix for a volume", nqn: LonghornNQN + "vol-1", want: Object{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"}, wantOK: true},
		{name: "not from Longhorn", nqn: "nqn.2014-08.org.nvmexpress.discovery"},
		{name: "name only", nqn: "vol-1-e-0"},
		{name: "empty", nqn: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, snapshot, ok := v.FindNQN(tt.nqn)
			if got != tt.want || snapshot != tt.wantSnapshot || ok != tt.wantOK {
				t.Errorf("FindNQN(%q) = %+v, %q, %v, want %+v, %q, %v", tt.nqn, got, snapshot, ok, tt.want, tt.wantSnapshot, tt.wantOK)
			}
		})
	}
}
