package spdk

import (
	"maps"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// The lines in these tests are from two support bundles, of Longhorn
// v1.14.0-dev, with shorter names.

func TestMatch(t *testing.T) {
	tests := []struct {
		name    string
		message string
		kind    event.Kind
		object  string
		fields  map[string]string
	}{
		{
			"reset failed",
			"[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.",
			event.KindReplica, "vol-1-r-501dc78a",
			map[string]string{"to": "reconnect failed", "addr": "10.42.1.17:20030"},
		},
		{
			"reset successful",
			"[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:2] Resetting controller successful.",
			event.KindReplica, "vol-1-r-501dc78a",
			map[string]string{"to": "reconnected", "addr": "10.42.1.17:20030"},
		},
		{
			"reset of a replica that is not in the YAML",
			"[nqn.2023-01.io.longhorn.spdk:vol-1-r-0a1b2c3d,10.42.2.7:20019,cntlid:1] Resetting controller failed.",
			event.KindReplica, "vol-1-r-0a1b2c3d",
			map[string]string{"to": "reconnect failed", "addr": "10.42.2.7:20019"},
		},
		{
			"reset of a snapshot of a replica",
			"[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a-snap-snap-0f1e2d3c,10.42.1.17:20031,cntlid:1] Resetting controller failed.",
			event.KindReplica, "vol-1-r-501dc78a",
			map[string]string{"to": "reconnect failed", "addr": "10.42.1.17:20031", "snapshot": "snap-0f1e2d3c"},
		},
		{
			"reset of a target with the volume name only",
			"[nqn.2023-01.io.longhorn.spdk:vol-1,10.42.1.22:20011,cntlid:2] Resetting controller successful.",
			event.KindVolume, "vol-1",
			map[string]string{"to": "reconnected", "addr": "10.42.1.22:20011"},
		},
		{
			"keep alive timeout of the kernel",
			"Disconnecting host nqn.2014-08.org.nvmexpress:uuid:ec267396-b7a7-8607-8f40-9cd9be1eec20 from subsystem nqn.2023-01.io.longhorn.spdk:volume-vol-1 due to keep alive timeout.",
			event.KindVolume, "vol-1",
			map[string]string{"to": "host disconnected", "reason": "keep alive timeout"},
		},
		{
			"keep alive timeout of another spdk_tgt",
			"Disconnecting host nqn.2023-01.io.longhorn.spdk:internal-host from subsystem nqn.2023-01.io.longhorn.spdk:vol-1 due to keep alive timeout.",
			event.KindVolume, "vol-1",
			map[string]string{"to": "host disconnected", "reason": "keep alive timeout"},
		},
	}
	at := time.Date(2026, 10, 30, 2, 34, 3, 282877000, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Match(Line{Time: at, Message: tt.message}, vol1())
			if !ok {
				t.Fatal("Match() returned no event")
			}
			if !got.Time.Equal(at) || got.Source != event.SourceSPDK || got.Type != event.TypeConnection {
				t.Errorf("event = %+v, want an spdk connection event at %s", got, at)
			}
			if got.Kind != tt.kind || got.Object != tt.object || !maps.Equal(got.Fields, tt.fields) {
				t.Errorf("event is of %s %s with %v, want %s %s with %v", got.Kind, got.Object, got.Fields, tt.kind, tt.object, tt.fields)
			}
		})
	}
}

func TestMatchNoEvent(t *testing.T) {
	tests := []struct {
		name    string
		message string
	}{
		{"reset of another volume", "[nqn.2023-01.io.longhorn.spdk:res-vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed."},
		{"reset of a part of a volume with erasure coding", "[nqn.2023-01.io.longhorn.spdk:shard-vol-1-0,10.42.3.17:20001,cntlid:1] Resetting controller failed."},
		{"keep alive timeout of another volume", "Disconnecting host nqn.2023-01.io.longhorn.spdk:internal-host from subsystem nqn.2023-01.io.longhorn.spdk:volume-res-vol-1 due to keep alive timeout."},
		{"reason why a connection failed", "[nqn.2023-01.io.longhorn.spdk:internal-host,nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17,cntlid:1,qid:0,qpair:0x16a4d490,CONNECTING] [SOCK_CONNECTING,AWAIT_PDU_CH] sock connection error -111 (Connection refused)"},
		{"step before the result of a reset", "[nqn.2023-01.io.longhorn.spdk:internal-host,nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17,cntlid:1] controller reinitialization failed"},
		{"start of a reset", "[nqn.2023-01.io.longhorn.spdk:internal-host,nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17,cntlid:1] resetting controller"},
		{"failover that did not start", "[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20025,cntlid:1] Unable to perform failover, already in progress."},
		{"bdev that is not there", "Currently unable to find bdev with name: vol-1-e-0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := Match(Line{Message: tt.message}, vol1()); ok {
				t.Errorf("Match() = %+v, want no event", got)
			}
		})
	}
}
