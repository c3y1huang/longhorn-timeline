package spdk

import (
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// vol1 is a volume with one engine and one replica in the YAML of the
// bundle. The bundle also has the volume res-vol-1.
func vol1() *resolve.Volume {
	return &resolve.Volume{
		Name: "vol-1",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0"},
			{Kind: event.KindReplica, Name: "vol-1-r-501dc78a"},
		},
	}
}

func TestMentions(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    bool
	}{
		{"NQN of a replica", "[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.", true},
		{"NQN of a replica after the NQN of the host", "[nqn.2023-01.io.longhorn.spdk:internal-host,nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17,cntlid:1] in failed state.", true},
		{"NQN of a replica that is not in the YAML", "[nqn.2023-01.io.longhorn.spdk:vol-1-r-0a1b2c3d,10.42.1.17:20030,cntlid:1] Resetting controller failed.", true},
		{"NQN of the volume", "Disconnecting host nqn.2014-08.org.nvmexpress:uuid:ec267396 from subsystem nqn.2023-01.io.longhorn.spdk:volume-vol-1 due to keep alive timeout.", true},
		{"NQN with the volume name only", "Disconnecting host nqn.2023-01.io.longhorn.spdk:internal-host from subsystem nqn.2023-01.io.longhorn.spdk:vol-1 due to keep alive timeout.", true},
		{"bdev of an engine", "Currently unable to find bdev with name: vol-1-e-0", true},
		{"bdev of a replica in a disk", "Currently unable to find bdev with name: block-disk/vol-1-r-501dc78a", true},
		{"bdev of a snapshot", "Currently unable to find bdev with name: block-disk/vol-1-r-501dc78a-snap-rebuild-313dd0e1", true},
		{"bdev of a replica on another node", "Currently unable to find bdev with name: vol-1-r-501dc78an1", true},
		{"bdev of a snapshot on another node", "Currently unable to find bdev with name: vol-1-r-501dc78a-snap-rebuild-313dd0e1n1", true},
		{"bdev of the volume on another node, in quotes", "base_bdev 'vol-1n1' was resized: old size 2097152, new size 4194304", true},
		{"bdev of an engine, in quotes", "raid bdev 'vol-1-e-0': block count was changed from 2097152 to 4194304", true},

		{"NQN of another volume", "[nqn.2023-01.io.longhorn.spdk:res-vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.", false},
		{"NQN of a volume with a longer name", "[nqn.2023-01.io.longhorn.spdk:vol-10-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.", false},
		{"bdev of another volume", "Currently unable to find bdev with name: block-disk/res-vol-1-r-501dc78a", false},
		{"bdev of another volume on another node", "base_bdev 'res-vol-1n1' was resized: old size 2097152, new size 4194304", false},
		{"part of a volume with erasure coding", "Opening base bdev shard-vol-1-0n1 for EC bdev vol-1-ec", false},
		{"no name", "connect() failed, err = 111", false},
		{"empty bdev name", "Currently unable to find bdev with name: ", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Mentions(tt.message, vol1()); got != tt.want {
				t.Errorf("Mentions() = %v, want %v", got, tt.want)
			}
		})
	}
}
