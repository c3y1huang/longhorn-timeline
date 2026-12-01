package instancemanager

import (
	"maps"
	"regexp"
	"strings"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// The lines in these tests are from two support bundles, of Longhorn
// v1.13.1 and v1.14.0-dev, with shorter names and fewer fields. The lines
// of a replica, and the lines of a restore that completed, are from the
// source of longhorn-spdk-engine: no bundle seen so far has them.

// backupURL is the URL of a backup of vol-1. The backup is restored into
// res-vol-1.
const backupURL = "nfs://host/store?backup=backup-1&volume=vol-1"

// resVol1 is the volume that the backup is restored into.
func resVol1() *resolve.Volume {
	return &resolve.Volume{
		Name: "res-vol-1",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "res-vol-1"},
			{Kind: event.KindEngine, Name: "res-vol-1-e-0"},
			{Kind: event.KindReplica, Name: "res-vol-1-r-aaa"},
		},
	}
}

// engineLine is a line that the engine of res-vol-1 wrote.
func engineLine(clock, level, message, fields string) string {
	return linePrefix + `time="2026-11-25T` + clock + `Z" level=` + level + ` msg="` + message + `"` +
		` engineName=res-vol-1-e-0` + fields + ` volumeName=res-vol-1`
}

// replicaLine is a line that a replica of res-vol-1 wrote.
func replicaLine(clock, level, message, fields string) string {
	return linePrefix + `time="2026-11-25T` + clock + `Z" level=` + level + ` msg="` + message + `"` +
		fields + ` lvsName=disk-1 replicaName=res-vol-1-r-aaa`
}

func TestMatch(t *testing.T) {
	const (
		blockError  = "failed to decompress and verify block backupstore/volumes/d9/29/vol-1/blocks/46/f8/46f8.blk"
		failedError = "failed to wait for engine restore complete: " + blockError
		cancelError = "failed to wait for engine restore complete: backup restoration is cancelled"
		idleError   = "restore idle: no block completed for 10m0s at 40%, timeout 10m0s"
	)
	tests := []struct {
		name       string
		line       string
		wantKind   event.Kind
		wantObject string
		wantFields map[string]string
	}{
		{
			name:       "engine starts a full restore",
			line:       engineLine("07:25:17", "info", "Starting a new full restore for backup "+backupURL, ""),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "started", "mode": "full", "backup": "backup-1"},
		},
		{
			name:       "engine starts an incremental restore",
			line:       engineLine("07:25:17", "info", "Starting an incremental restore for backup "+backupURL, ""),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "started", "mode": "incremental", "backup": "backup-1"},
		},
		{
			name:       "engine finds an error",
			line:       engineLine("07:33:57", "error", "Found backup restoration error", ` error="`+blockError+`"`),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "error", "error": blockError},
		},
		{
			name:       "engine gives up an idle restore",
			line:       engineLine("07:43:57", "error", "Aborting idle restore", ` error="`+idleError+`"`),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "error", "error": idleError},
		},
		{
			name:       "restore failed",
			line:       engineLine("07:33:57", "warning", "Failed to complete backup restore", ` error="`+failedError+`"`),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "failed", "error": failedError},
		},
		{
			// The line has no error.
			name:       "restore failed early",
			line:       engineLine("02:34:15", "info", "Cleaning up temporary NVMe-TCP target nqn.2023-01.io.longhorn.spdk:volume-res-vol-1 after restore flow failure", ""),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "failed"},
		},
		{
			// The engine has no line of its own for a cancel.
			name:       "restore cancelled",
			line:       engineLine("11:02:24", "warning", "Failed to complete backup restore", ` error="`+cancelError+`"`),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "cancelled", "error": cancelError},
		},
		{
			name:       "restore completed",
			line:       engineLine("07:40:00", "info", "Background backup restore completion finished", " snapshotName=snap-1"),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "completed"},
		},

		{
			name:       "replica starts a full restore",
			line:       replicaLine("07:25:17", "info", "Starting a new full restore for backup "+backupURL, ""),
			wantKind:   event.KindReplica,
			wantObject: "res-vol-1-r-aaa",
			wantFields: map[string]string{"to": "started", "mode": "full", "backup": "backup-1"},
		},
		{
			name:       "replica finds an error",
			line:       replicaLine("07:33:57", "error", "Found backup restoration error", ` error="`+blockError+`"`),
			wantKind:   event.KindReplica,
			wantObject: "res-vol-1-r-aaa",
			wantFields: map[string]string{"to": "error", "error": blockError},
		},
		{
			name:       "restore on a replica cancelled",
			line:       replicaLine("07:33:57", "info", "Backup restoration is cancelled", ""),
			wantKind:   event.KindReplica,
			wantObject: "res-vol-1-r-aaa",
			wantFields: map[string]string{"to": "cancelled"},
		},
		{
			name:       "restore on a replica completed",
			line:       replicaLine("07:40:00", "info", "Backup restoration completed successfully", ""),
			wantKind:   event.KindReplica,
			wantObject: "res-vol-1-r-aaa",
			wantFields: map[string]string{"to": "completed"},
		},

		{
			name:       "URL without the name of the backup",
			line:       engineLine("07:25:17", "info", "Starting a new full restore for backup nfs://host/store", ""),
			wantKind:   event.KindEngine,
			wantObject: "res-vol-1-e-0",
			wantFields: map[string]string{"to": "started", "mode": "full"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, resVol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			if got.Kind != tt.wantKind || got.Object != tt.wantObject || !maps.Equal(got.Fields, tt.wantFields) {
				t.Errorf("event = %s %s with fields %v, want %s %s with fields %v",
					got.Kind, got.Object, got.Fields, tt.wantKind, tt.wantObject, tt.wantFields)
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceIM || got.Type != event.TypeRestore || got.InferredFields != nil {
				t.Errorf("event = %+v, want the time of the line, source im, type restore, and no inferred fields", got)
			}
		})
	}
}

// A line about a restore names two volumes. The backup was made from vol-1,
// and it is restored into res-vol-1. The line is an event of res-vol-1
// only: the name of vol-1 is in the URL of the backup.
func TestMatchSourceVolumeOfBackup(t *testing.T) {
	vol1 := &resolve.Volume{
		Name: "vol-1",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0"},
		},
	}
	lines := []string{
		engineLine("07:25:17", "info", "Starting a new full restore for backup "+backupURL, ""),
		engineLine("07:33:57", "error", "Found backup restoration error", ` error="failed to decompress and verify block backupstore/volumes/d9/29/vol-1/blocks/46/f8/46f8.blk"`),
	}
	for _, line := range lines {
		entry, ok := Parse(line)
		if !ok {
			t.Fatalf("Parse(%q) = false, want true", line)
		}
		if !vol1.MentionedIn(line) {
			t.Fatalf("the line does not mention vol-1: %q", line)
		}
		if e, ok := Match(entry, vol1); ok {
			t.Errorf("Match(%q) for vol-1 = %+v, want no event", line, e)
		}
		if _, ok := Match(entry, resVol1()); !ok {
			t.Errorf("Match(%q) for res-vol-1 = false, want an event", line)
		}
	}
}

func TestMatchOtherLines(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		// The instance-manager writes this line after a restore that
		// failed too.
		{"teardown after a restore", engineLine("07:33:57", "info", "Backup restore complete, tearing down NVMe-TCP frontend", "")},

		{"restore requested", linePrefix + `time="2026-11-25T07:25:17Z" level=info msg="Restoring backup" backup="` + backupURL + `" engine=res-vol-1-e-0`},
		{"restore initiated", engineLine("07:25:19", "info", "Successfully initiated full restore for "+backupURL+" to res-vol-1-e-0", "")},
		{"waiting", engineLine("07:25:19", "info", "Waiting for restore to complete", "")},

		// The line of the backup store names the volume that the backup
		// was made from, and not the engine.
		{"backup store fails", linePrefix + `time="2026-11-25T07:33:56Z" level=error msg="Failed to delta restore volume vol-1 backup backup-1" backup_url="` + backupURL + `" destination_volume_dev= error="failed"`},

		{"line without the name of an object", linePrefix + `time="2026-11-25T07:33:57Z" level=error msg="Found backup restoration error" error="failed"`},
		{"engine of another volume", linePrefix + `time="2026-11-25T07:33:57Z" level=error msg="Found backup restoration error" engineName=vol-2-e-0 error="failed"`},
		{"longer message", engineLine("07:33:57", "error", "Found backup restoration error again", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if e, ok := Match(entry, resVol1()); ok {
				t.Errorf("Match(%q) = %+v, want no event", tt.line, e)
			}
		})
	}
}

// The lines of a support bundle of Longhorn v1.14.0-dev. The first restore
// fails, and the second one is cancelled.
func TestMatchRestoreCycles(t *testing.T) {
	lines := []string{
		engineLine("10:45:51", "info", "Engine marked as restoring", ` requestedBackup="`+backupURL+`"`),
		engineLine("10:45:51", "info", "Starting a new full restore for backup "+backupURL, ""),
		engineLine("10:45:51", "info", "Starting full backup restore", ` backupURL="`+backupURL+`"`),
		engineLine("10:45:53", "info", "Successfully initiated full restore for "+backupURL+" to res-vol-1-e-0", ""),
		engineLine("10:45:53", "info", "Waiting for restore to complete", ""),
		engineLine("10:54:32", "error", "Found backup restoration error", ` error="failed to decompress and verify block"`),
		engineLine("10:54:32", "info", "Finalizing backup restore state", ""),
		engineLine("10:54:32", "warning", "Failed to complete backup restore", ` error="failed to wait for engine restore complete: failed to decompress and verify block"`),
		engineLine("10:54:32", "info", "Backup restore complete, tearing down NVMe-TCP frontend", ""),

		engineLine("10:54:37", "warning", "There is a restore record but last restored backup is empty with restore state in_progress, will do full restore instead", ""),
		engineLine("10:54:37", "info", "Starting a new full restore for backup "+backupURL, ""),
		engineLine("10:54:39", "info", "Waiting for restore to complete", ""),
		engineLine("11:02:24", "info", "Finalizing backup restore state", ""),
		engineLine("11:02:24", "error", "Found error during engine validation and update", ` error="cannot find a raid bdev for engine res-vol-1-e-0"`),
		engineLine("11:02:24", "warning", "Failed to complete backup restore", ` error="failed to wait for engine restore complete: backup restoration is cancelled"`),
		engineLine("11:02:24", "info", "Backup restore complete, tearing down NVMe-TCP frontend", ""),
	}
	var got []string
	for _, line := range lines {
		entry, ok := Parse(line)
		if !ok {
			t.Fatalf("Parse(%q) = false, want true", line)
		}
		if e, ok := Match(entry, resVol1()); ok {
			got = append(got, e.Fields["to"])
		}
	}
	want := []string{"started", "error", "failed", "started", "cancelled"}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
}

// vol1 is a volume with an engine frontend and two replicas.
func vol1() *resolve.Volume {
	return &resolve.Volume{
		Name: "vol-1",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0"},
			{Kind: event.KindEngineFrontend, Name: "vol-1-ef-0"},
			{Kind: event.KindReplica, Name: "vol-1-r-aaa"},
			{Kind: event.KindReplica, Name: "vol-1-r-bbb"},
		},
	}
}

// modeLine is a line that the engine with this name wrote.
func modeLine(engine, level, message, fields string) string {
	return linePrefix + `time="2026-10-30T02:34:03Z" level=` + level + ` msg="` + message + `"` +
		` engineName=` + engine + fields + ` volumeName=vol-1`
}

// The first three lines are from a support bundle of Longhorn v1.14.0-dev,
// with shorter names. The other lines are from the source of
// longhorn-spdk-engine. The bundle has the "rebuild failed" line only with
// "from ERR to ERR": see TestMatchModeNoEvent.
func TestMatchMode(t *testing.T) {
	const (
		refused  = "connection refused"
		notReady = "failed to start rebuilding"
	)
	tests := []struct {
		name       string
		line       string
		wantObject string
		wantFields map[string]string
	}{
		{
			name:       "replica lost",
			line:       modeLine("vol-1-e-0", "warning", "Engine failed to get backend vol-1-r-aaa with address 10.42.1.17:20025, mark the mode from RW to ERR", ` error="`+refused+`"`),
			wantObject: "vol-1-r-aaa",
			wantFields: map[string]string{"from": "RW", "to": "ERR", "error": refused},
		},
		{
			// The engine did not have the replica before, so the old
			// mode is empty.
			name:       "rebuild did not start",
			line:       modeLine("vol-1-e-0", "error", "Engine failed to start replica vol-1-r-bbb rebuilding, will mark the rebuilding replica mode from  to ERR", ` error="`+notReady+`"`),
			wantObject: "vol-1-r-bbb",
			wantFields: map[string]string{"to": "ERR", "error": notReady},
		},
		{
			name:       "rebuild completed",
			line:       modeLine("vol-1-e-0", "info", "Engine succeeded to finish rebuilding dst replica vol-1-r-bbb, will update the mode from WO to RW", ""),
			wantObject: "vol-1-r-bbb",
			wantFields: map[string]string{"from": "WO", "to": "RW"},
		},
		{
			name:       "rebuild failed",
			line:       modeLine("vol-1-e-0", "error", "Engine failed to finish rebuilding dst replica vol-1-r-bbb, will update the mode from WO to ERR then continue rebuilding src replica vol-1-r-aaa finish", ` error="`+refused+`"`),
			wantObject: "vol-1-r-bbb",
			wantFields: map[string]string{"from": "WO", "to": "ERR", "error": refused},
		},

		{
			// The replica whose mode changes is the second one.
			name:       "shallow copy failed",
			line:       modeLine("vol-1-e-0", "error", "Engine failed to do shallow copy from src replica vol-1-r-aaa to dst replica vol-1-r-bbb, will mark the rebuilding replica mode from WO to ERR", ""),
			wantObject: "vol-1-r-bbb",
			wantFields: map[string]string{"from": "WO", "to": "ERR"},
		},
		{
			// The replica is the third name in the message.
			name:       "backing image not found",
			line:       modeLine("vol-1-e-0", "warning", "Failed to get backing image bi-1 with disk UUID 1234 from replica vol-1-r-aaa head parent snap-1, will mark the mode from RW to ERR and continue info update for other replicas", ""),
			wantObject: "vol-1-r-aaa",
			wantFields: map[string]string{"from": "RW", "to": "ERR"},
		},
		{
			// The line does not have the old mode.
			name:       "engine creation",
			line:       modeLine("vol-1-e-0", "warning", "Failed to get bdev from replica vol-1-r-aaa with address 10.42.1.17:20025 during engine creation, will mark the mode to ERR and continue", ""),
			wantObject: "vol-1-r-aaa",
			wantFields: map[string]string{"to": "ERR"},
		},
		{
			// The address and the name of the bdev are empty.
			name:       "empty address",
			line:       modeLine("vol-1-e-0", "error", "Engine marked replica vol-1-r-aaa mode from RW to ERR since its address  or bdev name  is empty during ValidateAndUpdate", ""),
			wantObject: "vol-1-r-aaa",
			wantFields: map[string]string{"from": "RW", "to": "ERR"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			if got.Kind != event.KindReplica || got.Object != tt.wantObject || !maps.Equal(got.Fields, tt.wantFields) {
				t.Errorf("event = %s %s with fields %v, want replica %s with fields %v",
					got.Kind, got.Object, got.Fields, tt.wantObject, tt.wantFields)
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceIM || got.Type != event.TypeMode || got.InferredFields != nil {
				t.Errorf("event = %+v, want the time of the line, source im, type mode, and no inferred fields", got)
			}
		})
	}
}

func TestMatchModeNoEvent(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		// From a real log: the replica was in ERR already.
		{"mode did not change", modeLine("vol-1-e-0", "error", "Engine failed to finish rebuilding dst replica vol-1-r-bbb, will update the mode from ERR to ERR then continue rebuilding src replica vol-1-r-aaa finish", "")},

		{"replica of another volume", modeLine("vol-1-e-0", "warning", "Engine failed to get backend vol-2-r-aaa with address 10.42.1.17:20025, mark the mode from RW to ERR", "")},
		{"engine of another volume", modeLine("vol-2-e-0", "warning", "Engine failed to get backend vol-1-r-aaa with address 10.42.1.17:20025, mark the mode from RW to ERR", "")},
		{"line without the name of the engine", linePrefix + `time="2026-10-30T02:34:03Z" level=warning msg="Engine failed to get backend vol-1-r-aaa with address 10.42.1.17:20025, mark the mode from RW to ERR"`},

		// Only the replica whose mode changes is the object. Here it is
		// the dst replica, which is not a replica of vol-1.
		{"src replica of this volume only", modeLine("vol-1-e-0", "error", "Engine failed to do shallow copy from src replica vol-1-r-aaa to dst replica vol-2-r-aaa, will mark the rebuilding replica mode from WO to ERR", "")},

		{"longer message", modeLine("vol-1-e-0", "warning", "Engine failed to get backend vol-1-r-aaa with address 10.42.1.17:20025, mark the mode from RW to ERR again", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if e, ok := Match(entry, vol1()); ok {
				t.Errorf("Match(%q) = %+v, want no event", tt.line, e)
			}
		})
	}
}

// The lines are from a support bundle of Longhorn v1.14.0-dev, with
// shorter names and a shorter error.
func TestMatchRebuild(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		wantFields map[string]string
	}{
		{
			name:       "started",
			line:       modeLine("vol-1-e-0", "info", "Engine started to rebuild replica vol-1-r-bbb from healthy replica vol-1-r-aaa with fastSync true", ""),
			wantFields: map[string]string{"to": "started", "healthyReplica": "vol-1-r-aaa", "fastSync": "true"},
		},
		{
			name:       "completed",
			line:       modeLine("vol-1-e-0", "info", "Engine finished rebuilding replica vol-1-r-bbb from healthy replica vol-1-r-aaa", ""),
			wantFields: map[string]string{"to": "completed", "healthyReplica": "vol-1-r-aaa"},
		},
		{
			// The error is in the message, and it has quotes in it.
			name: "failed",
			line: modeLine("vol-1-e-0", "error", `Engine failed to finish rebuilding replica vol-1-r-bbb from healthy replica vol-1-r-aaa (dstErr=failed to finish replica rebuilding dst vol-1-r-bbb: rpc error: desc = \"connect: no route to host\")`, ""),
			wantFields: map[string]string{
				"to":             "failed",
				"healthyReplica": "vol-1-r-aaa",
				"error":          `failed to finish replica rebuilding dst vol-1-r-bbb: rpc error: desc = "connect: no route to host"`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			// The event is an event of the replica that is rebuilt, and
			// not of the healthy replica.
			if got.Kind != event.KindReplica || got.Object != "vol-1-r-bbb" || !maps.Equal(got.Fields, tt.wantFields) {
				t.Errorf("event = %s %s with fields %v, want replica vol-1-r-bbb with fields %v",
					got.Kind, got.Object, got.Fields, tt.wantFields)
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceIM || got.Type != event.TypeRebuild || got.InferredFields != nil {
				t.Errorf("event = %+v, want the time of the line, source im, type rebuild, and no inferred fields", got)
			}
		})
	}
}

func TestMatchRebuildNoEvent(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{"replica of another volume", modeLine("vol-1-e-0", "info", "Engine started to rebuild replica vol-2-r-bbb from healthy replica vol-1-r-aaa with fastSync true", "")},
		{"engine of another volume", modeLine("vol-2-e-0", "info", "Engine started to rebuild replica vol-1-r-bbb from healthy replica vol-1-r-aaa with fastSync true", "")},

		// The engine writes this line when the replica went to ERR
		// during the end of the rebuild. It is not in the list.
		{"finished with the replica in ERR", modeLine("vol-1-e-0", "warning", "Engine finished rebuilding RPC cleanup for replica vol-1-r-bbb from healthy replica vol-1-r-aaa, but replica mode is ERR due to concurrent downgrade during unlocked phase", "")},

		{"step of a rebuild", modeLine("vol-1-e-0", "info", "Engine shallow copied all snapshots from rebuilding src replica vol-1-r-aaa to rebuilding dst replica vol-1-r-bbb", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if e, ok := Match(entry, vol1()); ok {
				t.Errorf("Match(%q) = %+v, want no event", tt.line, e)
			}
		})
	}
}

// frontendLine is a line that the engine frontend with this name wrote. It
// has the name of the engine of vol-1 too, like the real lines.
func frontendLine(frontend, level, message, fields string) string {
	return linePrefix + `time="2026-10-30T02:16:51Z" level=` + level + ` msg="` + message + `"` +
		` engineFrontendName=` + frontend + ` engineName=vol-1-e-0` + fields + ` frontend=spdk-tcp-blockdev volumeName=vol-1`
}

// serverLine is a line that the instance-manager wrote, with no name of an
// object in a log field.
func serverLine(level, message, fields string) string {
	return linePrefix + `time="2026-10-30T02:16:51Z" level=` + level + ` msg="` + message + `"` + fields
}

// The "started" line, the "failed" line, and the "removed" line with the
// reason "recovery failed" are from a support bundle of Longhorn
// v1.14.0-dev, with shorter names. The other lines are from the source of
// longhorn-spdk-engine.
//
// The lines of the engine frontend have the name of the engine frontend
// and the name of the engine. The lines of the instance-manager have a
// name in the message only. The event is an event of the engine frontend.
func TestMatchRecovery(t *testing.T) {
	const unreachable = "NVMe/TCP target 10.42.2.22:20006 is not reachable during recovery: dial tcp 10.42.2.22:20006: connect: no route to host"
	tests := []struct {
		name       string
		line       string
		wantFields map[string]string
	}{
		{
			// The message says "Recovered", but the recovery starts
			// after this line.
			name:       "started",
			line:       serverLine("info", "Recovered engine frontend vol-1-ef-0 for volume vol-1 from persisted record", ""),
			wantFields: map[string]string{"to": "started"},
		},
		{
			name:       "failed",
			line:       frontendLine("vol-1-ef-0", "error", "Failed to recover engine frontend vol-1-ef-0 from host", ` error="`+unreachable+`"`),
			wantFields: map[string]string{"to": "failed", "error": unreachable},
		},
		{
			name:       "removed after it failed",
			line:       serverLine("warning", "Removing engine frontend vol-1-ef-0 from map: recovery failed", ` error="`+unreachable+`"`),
			wantFields: map[string]string{"to": "removed", "reason": "recovery failed", "error": unreachable},
		},
		{
			name:       "completed",
			line:       frontendLine("vol-1-ef-0", "info", "Successfully recovered engine frontend from host", ""),
			wantFields: map[string]string{"to": "completed"},
		},
		{
			name:       "removed with no device",
			line:       serverLine("warning", "Removing engine frontend vol-1-ef-0 from map: device not found on host", ""),
			wantFields: map[string]string{"to": "removed", "reason": "device not found on host"},
		},
		{
			name:       "cancelled",
			line:       serverLine("info", "Recovery of engine frontend vol-1-ef-0 cancelled: evicted by concurrent operation", ""),
			wantFields: map[string]string{"to": "cancelled"},
		},
		{
			name:       "superseded",
			line:       serverLine("warning", "Engine frontend vol-1-ef-0 was superseded during recovery, cleaning up recovered resources", ""),
			wantFields: map[string]string{"to": "superseded"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			if got.Kind != event.KindEngineFrontend || got.Object != "vol-1-ef-0" || !maps.Equal(got.Fields, tt.wantFields) {
				t.Errorf("event = %s %s with fields %v, want enginefrontend vol-1-ef-0 with fields %v",
					got.Kind, got.Object, got.Fields, tt.wantFields)
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceIM || got.Type != event.TypeRecovery || got.InferredFields != nil {
				t.Errorf("event = %+v, want the time of the line, source im, type recovery, and no inferred fields", got)
			}
		})
	}
}

func TestMatchRecoveryNoEvent(t *testing.T) {
	const unreachable = ` error="dial tcp 10.42.2.22:20006: connect: no route to host"`
	tests := []struct {
		name string
		line string
	}{
		// The engine of the line is the engine of vol-1, but the engine
		// frontend is not. The pattern looks at the engine frontend only.
		{"engine frontend of another volume", frontendLine("vol-2-ef-0", "error", "Failed to recover engine frontend vol-2-ef-0 from host", unreachable)},
		{"line with the name of the engine only", modeLine("vol-1-e-0", "error", "Failed to recover engine frontend vol-1-ef-0 from host", unreachable)},

		// The lines of the instance-manager, with the name of an engine
		// frontend of another volume in the message.
		{"start for another volume", serverLine("info", "Recovered engine frontend vol-2-ef-0 for volume vol-2 from persisted record", "")},
		{"removal for another volume", serverLine("warning", "Removing engine frontend vol-2-ef-0 from map: recovery failed", unreachable)},

		// A pattern with nameInMessage does not look at the log fields.
		// This line has the engine of vol-1 in a field, and the engine
		// frontend of another volume in the message.
		{"start for another volume, with the engine of this one", modeLine("vol-1-e-0", "info", "Recovered engine frontend vol-2-ef-0 for volume vol-2 from persisted record", "")},

		{"removal for another reason", serverLine("warning", "Removing engine frontend vol-1-ef-0 from map: not needed", "")},

		// These lines do not start a recovery.
		{"all recoveries", serverLine("info", "Recovering 1 engine frontend(s) from persisted records", "")},
		{"recovery skipped", serverLine("info", "Engine frontend vol-1-ef-0 already exists in map, skipping recovery", "")},

		// The error of the "failed" line has the same reason.
		{"target not reachable", frontendLine("vol-1-ef-0", "warning", "NVMe/TCP target 10.42.2.22:20006 is not reachable during recovery of engine frontend vol-1-ef-0, skipping reconnect retries", unreachable)},
		{"device info not loaded", frontendLine("vol-1-ef-0", "warning", "Failed to load NVMe device info with persisted target 10.42.2.22:20006 for engine frontend vol-1-ef-0, falling back to any available controller", unreachable)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if e, ok := Match(entry, vol1()); ok {
				t.Errorf("Match(%q) = %+v, want no event", tt.line, e)
			}
		})
	}
}

// The first four lines are from a support bundle of Longhorn v1.14.0-dev,
// with shorter names and fewer fields. The two lines of a failure are from
// the source of longhorn-spdk-engine.
//
// The lines have the name of the engine frontend and the name of the
// engine. The event is an event of the engine frontend.
func TestMatchLifecycle(t *testing.T) {
	const noDevice = "failed to start NVMe/TCP initiator: no route to host"
	tests := []struct {
		name       string
		line       string
		wantFields map[string]string
	}{
		{
			name:       "creating",
			line:       frontendLine("vol-1-ef-0", "info", "Creating engine frontend", ` specSize=2147483648 targetAddress="10.42.2.22:20006"`),
			wantFields: map[string]string{"to": "creating", "targetAddress": "10.42.2.22:20006"},
		},
		{
			name:       "created",
			line:       frontendLine("vol-1-ef-0", "info", "Created engine frontend", " endpoint=/dev/longhorn/vol-1"),
			wantFields: map[string]string{"to": "created"},
		},
		{
			name:       "deleting",
			line:       frontendLine("vol-1-ef-0", "info", "Deleting engine frontend", " hasInitiator=true"),
			wantFields: map[string]string{"to": "deleting"},
		},
		{
			name:       "deleted",
			line:       frontendLine("vol-1-ef-0", "info", "Deleted engine frontend", ""),
			wantFields: map[string]string{"to": "deleted"},
		},
		{
			name:       "create failed",
			line:       frontendLine("vol-1-ef-0", "error", "Failed to create engine frontend vol-1-ef-0", ` error="`+noDevice+`"`),
			wantFields: map[string]string{"to": "create failed", "error": noDevice},
		},
		{
			name:       "delete failed",
			line:       frontendLine("vol-1-ef-0", "error", "Failed to delete engine frontend", ` error="device is busy"`),
			wantFields: map[string]string{"to": "delete failed", "error": "device is busy"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			if got.Kind != event.KindEngineFrontend || got.Object != "vol-1-ef-0" || !maps.Equal(got.Fields, tt.wantFields) {
				t.Errorf("event = %s %s with fields %v, want enginefrontend vol-1-ef-0 with fields %v",
					got.Kind, got.Object, got.Fields, tt.wantFields)
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceIM || got.Type != event.TypeLifecycle || got.InferredFields != nil {
				t.Errorf("event = %+v, want the time of the line, source im, type lifecycle, and no inferred fields", got)
			}
		})
	}
}

// The lines of a restore frontend are from two support bundles, of
// Longhorn v1.13.1 and v1.14.0-dev, with shorter names and fewer fields.
// The instance-manager writes the first one, with the name of the restore
// frontend in the log field "enginefrontend". The events are events of
// the restore frontend, and not of the engine that the lines also name.
func TestMatchLifecycleOfRestoreFrontend(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		wantTo string
	}{
		{"creating", serverLine("info", "Creating temporary engine frontend for backup restore request", " engine=vol-1-e-0 enginefrontend=vol-1-e-0-restore replicas=3 volume=vol-1"), "creating"},
		{"created", frontendLine("vol-1-e-0-restore", "info", "Created engine frontend", ""), "created"},
		{"deleting", frontendLine("vol-1-e-0-restore", "info", "Backup restore complete, tearing down NVMe-TCP frontend", ""), "deleting"},
		{"deleted", frontendLine("vol-1-e-0-restore", "info", "Unregistering the restore frontend after the successful data path teardown; the engine can accept a new restore", ""), "deleted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			wantFields := map[string]string{"to": tt.wantTo}
			if got.Kind != event.KindEngineFrontend || got.Object != "vol-1-e-0-restore" || got.Type != event.TypeLifecycle || !maps.Equal(got.Fields, wantFields) {
				t.Errorf("event = %s %s %s with fields %v, want enginefrontend vol-1-e-0-restore lifecycle with fields %v",
					got.Kind, got.Object, got.Type, got.Fields, wantFields)
			}
		})
	}
}

func TestMatchLifecycleNoEvent(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		// The lines of a restore frontend, with the name of the engine
		// only, or with the restore frontend of another volume.
		{"teardown line with the name of the engine only", modeLine("vol-1-e-0", "info", "Backup restore complete, tearing down NVMe-TCP frontend", "")},
		{"restore frontend of another volume", frontendLine("vol-2-e-0-restore", "info", "Backup restore complete, tearing down NVMe-TCP frontend", "")},
		{"new restore frontend of another volume", serverLine("info", "Creating temporary engine frontend for backup restore request", " engine=vol-2-e-0 enginefrontend=vol-2-e-0-restore replicas=3 volume=vol-2")},

		// The engine cleans up after a restore that failed early. The
		// line is an event of the restore, on the engine of its volume.
		{"cleanup by the engine of another volume", modeLine("vol-2-e-0", "info", "Cleaning up temporary NVMe-TCP target nqn.2023-01.io.longhorn.spdk:volume-vol-2 after restore flow failure", "")},

		// Steps of a restore on the restore frontend.
		{"restore starting", frontendLine("vol-1-e-0-restore", "info", "Starting backup restore for backup nfs://host/store?backup=backup-1&volume=vol-0", "")},
		{"endpoint of the restore", frontendLine("vol-1-e-0-restore", "info", "Using endpoint /dev/longhorn/vol-1 for backup restore", "")},
		{"engine frontend of another volume", frontendLine("vol-2-ef-0", "info", "Created engine frontend", "")},
		{"line with the name of the engine only", modeLine("vol-1-e-0", "info", "Created engine frontend", "")},

		// Steps of the same work. They are not the start or the end.
		{"handling the frontend", frontendLine("vol-1-ef-0", "info", "Handling frontend during engine frontend creation", "")},
		{"new initiator", frontendLine("vol-1-ef-0", "info", "Creating new initiator for NVMe/TCP frontend: targetAddress: 10.42.2.22:20006", "")},

		// The same words about another kind of object.
		{"replica created", replicaLine("02:05:23", "info", "Created replica", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if e, ok := Match(entry, vol1()); ok {
				t.Errorf("Match(%q) = %+v, want no event", tt.line, e)
			}
		})
	}
}

// The lines "started", "completed", and "failed" of the engine frontend,
// and "started" by backend-reset, "completed", and "failed" of the engine,
// are from a support bundle of Longhorn v1.14.0-dev, with shorter names
// and fewer fields. The other lines are from the source of
// longhorn-spdk-engine.
//
// The engine frontend and the engine write the same "Succeeded to expand"
// message. The line with engineFrontendName is an event of the engine
// frontend, and the line without it is an event of the engine.
func TestMatchExpansion(t *testing.T) {
	const (
		noDevice     = `failed to get raid bdev vol-1-e-0 during backend-reset expand: No such device`
		replicaError = "replica vol-1-r-bbb: no space left"
	)
	sizes := func(to string) map[string]string {
		return map[string]string{"to": to, "fromSize": "1073741824", "size": "2147483648"}
	}
	withError := func(fields map[string]string, err string) map[string]string {
		fields["error"] = err
		return fields
	}
	tests := []struct {
		name       string
		line       string
		wantKind   event.Kind
		wantObject string
		wantFields map[string]string
	}{
		{
			name:     "frontend started",
			line:     frontendLine("vol-1-ef-0", "info", "Expanding engine frontend", " specSize=1073741824"),
			wantKind: event.KindEngineFrontend, wantObject: "vol-1-ef-0",
			wantFields: map[string]string{"to": "started"},
		},
		{
			name:     "frontend completed",
			line:     frontendLine("vol-1-ef-0", "info", "Succeeded to expand from size 1073741824 to 2147483648", ""),
			wantKind: event.KindEngineFrontend, wantObject: "vol-1-ef-0",
			wantFields: sizes("completed"),
		},
		{
			name:     "frontend failed",
			line:     frontendLine("vol-1-ef-0", "error", "Engine vol-1-ef-0 failed to expand from size 1073741824 to 2147483648", ` error="`+noDevice+`"`),
			wantKind: event.KindEngineFrontend, wantObject: "vol-1-ef-0",
			wantFields: withError(sizes("failed"), noDevice),
		},
		{
			name:     "frontend completed with replica failures",
			line:     frontendLine("vol-1-ef-0", "warning", "Expanded from size 1073741824 to 2147483648, but some replicas failed: "+replicaError, ""),
			wantKind: event.KindEngineFrontend, wantObject: "vol-1-ef-0",
			wantFields: withError(sizes("completed with replica failures"), replicaError),
		},
		{
			name:     "frontend partly failed",
			line:     frontendLine("vol-1-ef-0", "error", "Partially failed to expand from size 1073741824 to 2147483648; keeping engine frontend size at 1073741824: "+replicaError, ""),
			wantKind: event.KindEngineFrontend, wantObject: "vol-1-ef-0",
			wantFields: withError(sizes("partly failed"), replicaError),
		},
		{
			name:     "frontend failed after the backend expanded",
			line:     frontendLine("vol-1-ef-0", "error", "Expanded from size 1073741824 to 2147483648 but encountered post-expansion error", ` error="failed to reload device mapper"`),
			wantKind: event.KindEngineFrontend, wantObject: "vol-1-ef-0",
			wantFields: withError(sizes("failed after backend expanded"), "failed to reload device mapper"),
		},

		{
			name:     "engine started without tearing down",
			line:     modeLine("vol-1-e-0", "info", "Expanding engine from size 1073741824 to 2147483648 without tearing down raid bdev", ""),
			wantKind: event.KindEngine, wantObject: "vol-1-e-0",
			wantFields: sizes("started"),
		},
		{
			name:     "engine started by backend-reset",
			line:     modeLine("vol-1-e-0", "info", "Expanding engine via backend-reset raid1 resize from size 1073741824 to 2147483648", ""),
			wantKind: event.KindEngine, wantObject: "vol-1-e-0",
			wantFields: sizes("started"),
		},
		{
			name:     "engine completed",
			line:     modeLine("vol-1-e-0", "info", "Succeeded to expand from size 1073741824 to 2147483648", ""),
			wantKind: event.KindEngine, wantObject: "vol-1-e-0",
			wantFields: sizes("completed"),
		},
		{
			name:     "engine failed",
			line:     modeLine("vol-1-e-0", "error", "Engine vol-1-e-0 failed to expand", ` error="`+noDevice+`"`),
			wantKind: event.KindEngine, wantObject: "vol-1-e-0",
			wantFields: map[string]string{"to": "failed", "error": noDevice},
		},
		{
			name:     "engine completed with replica failures",
			line:     modeLine("vol-1-e-0", "warning", "Expanded from size 1073741824 to 2147483648, but some replicas failed and were removed from the raid bdev: "+replicaError, ""),
			wantKind: event.KindEngine, wantObject: "vol-1-e-0",
			wantFields: withError(sizes("completed with replica failures"), replicaError),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok {
				t.Fatalf("Match(%q) = false, want an event", tt.line)
			}
			if got.Kind != tt.wantKind || got.Object != tt.wantObject || !maps.Equal(got.Fields, tt.wantFields) {
				t.Errorf("event = %s %s with fields %v, want %s %s with fields %v",
					got.Kind, got.Object, got.Fields, tt.wantKind, tt.wantObject, tt.wantFields)
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceIM || got.Type != event.TypeExpansion || got.InferredFields != nil {
				t.Errorf("event = %+v, want the time of the line, source im, type expansion, and no inferred fields", got)
			}
		})
	}
}

func TestMatchExpansionNoEvent(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		// The engine frontend writes two lines for one failure. The
		// second one has the name of the engine in a log field too, but
		// it is not an event of the engine.
		{"second line of a frontend failure", frontendLine("vol-1-ef-0", "error", "Engine vol-1-ef-0 failed to expand", ` error="no such device"`)},

		// Both write this line after the line of the failure.
		{"frontend line after a failure", frontendLine("vol-1-ef-0", "info", "Failed to expand from size 1073741824 to 2147483648", "")},
		{"engine line after a failure", modeLine("vol-1-e-0", "info", "Failed to expand from size 1073741824 to 2147483648", "")},

		// The engine of the line is the engine of vol-1, but the engine
		// frontend is not.
		{"engine frontend of another volume", frontendLine("vol-2-ef-0", "info", "Succeeded to expand from size 1073741824 to 2147483648", "")},
		{"engine of another volume", modeLine("vol-2-e-0", "info", "Succeeded to expand from size 1073741824 to 2147483648", "")},

		// The lines in the list say the same.
		{"volume expanding", modeLine("vol-1-e-0", "info", "Expanding volume to size 2147483648", "")},
		{"engine expanded, from the frontend", frontendLine("vol-1-ef-0", "info", "Expanding engine completed", "")},

		// The check before an expansion.
		{"precheck", modeLine("vol-1-e-0", "info", "Prechecking engine expansion", "")},
		{"precheck result", modeLine("vol-1-e-0", "info", "Engine precheck expansion result: requireExpansion=true", "")},
		{"nothing to expand", modeLine("vol-1-e-0", "info", "Replicas already at requested size 1073741824, skipping expansion", "")},

		// A part of a volume with erasure coding.
		{"shard", modeLine("vol-1-e-0", "info", "Expanding shard to size 2147483648", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if e, ok := Match(entry, vol1()); ok {
				t.Errorf("Match(%q) = %+v, want no event", tt.line, e)
			}
		})
	}
}

// An engine frontend and an engine write the same message. The list has a
// pattern for each, and the pattern of the engine frontend is first. A
// line of the engine has no engineFrontendName, so Match goes on to the
// pattern of the engine.
func TestMatchTriesNextPatternWithoutObjectField(t *testing.T) {
	saved := patterns
	t.Cleanup(func() { patterns = saved })
	patterns = []pattern{
		{message: regexp.MustCompile(`^Did the work$`), objectField: "engineFrontendName", eventType: event.TypeLifecycle, to: "frontend did it"},
		{message: regexp.MustCompile(`^Did the work$`), objectField: "engineName", eventType: event.TypeLifecycle, to: "engine did it"},
	}

	tests := []struct {
		name       string
		line       string
		wantObject string
		wantTo     string
	}{
		{"line of the engine frontend", frontendLine("vol-1-ef-0", "info", "Did the work", ""), "vol-1-ef-0", "frontend did it"},
		{"line of the engine", modeLine("vol-1-e-0", "info", "Did the work", ""), "vol-1-e-0", "engine did it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			got, ok := Match(entry, vol1())
			if !ok || got.Object != tt.wantObject || got.Fields["to"] != tt.wantTo {
				t.Errorf("Match() = %s %q, %v; want %s %q", got.Object, got.Fields["to"], ok, tt.wantObject, tt.wantTo)
			}
		})
	}

	// The engine frontend of the line belongs to another volume. The
	// line is not an event of the engine of vol-1, which it also names.
	entry, ok := Parse(frontendLine("vol-2-ef-0", "info", "Did the work", ""))
	if !ok {
		t.Fatal("Parse() = false, want true")
	}
	if e, ok := Match(entry, vol1()); ok {
		t.Errorf("Match() = %+v, want no event for the engine frontend of another volume", e)
	}

	// A line with neither log field is not an event.
	entry, ok = Parse(serverLine("info", "Did the work", ""))
	if !ok {
		t.Fatal("Parse() = false, want true")
	}
	if e, ok := Match(entry, vol1()); ok {
		t.Errorf("Match() = %+v, want no event for a line without a name", e)
	}
}

// Every pattern has one place for the name of the object: a log field, or
// the message alone. A pattern that takes the name from the message alone
// must have the group "object", and must not name a log field.
//
// A pattern with neither objectField nor nameInMessage uses objectFields,
// so it always has a log field.
func TestPatternsHaveOneObjectSource(t *testing.T) {
	for _, p := range patterns {
		if !p.nameInMessage {
			continue
		}
		if p.objectField != "" {
			t.Errorf("the pattern %s has nameInMessage and the object field %q, want one of them", p.message, p.objectField)
		}
		if p.message.SubexpIndex("object") < 0 {
			t.Errorf("the pattern %s has nameInMessage, but no group for the object", p.message)
		}
	}
}

// modeFormats are the format strings of the lines in engine.go of
// longhorn-spdk-engine, v1.14.0-dev, that give a change of the mode of a
// replica in the message of a log line. If the engine changes one of them,
// copy the new string here, and the test shows which pattern to change.
var modeFormats = []string{
	"Failed to get bdev from replica %s with address %s during engine creation, will mark the mode to ERR and continue",
	"Engine failed to disconnect replica %s with bdev %s during deletion, will update the mode from %v to ERR",
	"Engine failed to start replica %s rebuilding, will mark the rebuilding replica mode from %v to ERR",
	"Engine failed to do shallow copy from src replica %s to dst replica %s, will mark the rebuilding replica mode from %v to ERR",
	"Engine failed to finish rebuilding dst replica %s, will update the mode from %v to ERR then continue rebuilding src replica %s finish",
	"Engine succeeded to finish rebuilding dst replica %s, will update the mode from %v to RW",
	"Engine failed to issue operation %s for replica %s snapshot %s, will mark the replica mode from %v to ERR",
	"Engine marked replica %s mode from %v to ERR since its address %s or bdev name %s is empty during ValidateAndUpdate",
	"Engine found valid NVMe for replica %v, will update the mode from %s to ERR during ValidateAndUpdate",
	"Engine found unexpected mode for replica %s with address %s during info update from replica, mark the mode from %v to ERR and continue info update for other replicas",
	"Engine failed to get backend %s with address %s, mark the mode from %v to ERR",
	"Failed to get backing image %s with disk UUID %s from replica %s head parent %s, will mark the mode from %v to ERR and continue info update for other replicas",
}

// Every format string matches one pattern, and every pattern for a mode
// matches one format string.
func TestModePatternsCoverSource(t *testing.T) {
	used := map[int]string{}
	for _, format := range modeFormats {
		message := strings.NewReplacer("%s", "name-1", "%v", "name-1").Replace(format)
		var matched []int
		for i, p := range patterns {
			if p.message.MatchString(message) {
				matched = append(matched, i)
			}
		}
		if len(matched) != 1 {
			t.Errorf("%q matches %d patterns, want 1", format, len(matched))
			continue
		}
		p := patterns[matched[0]]
		if p.eventType != event.TypeMode {
			t.Errorf("%q matches a pattern of the type %s, want mode", format, p.eventType)
		}
		if p.message.SubexpIndex("object") < 0 || p.message.SubexpIndex("to") < 0 {
			t.Errorf("the pattern for %q has no group for the object or the new mode", format)
		}
		if other, ok := used[matched[0]]; ok {
			t.Errorf("%q and %q match the same pattern", format, other)
		}
		used[matched[0]] = format
	}
	for i, p := range patterns {
		if _, ok := used[i]; p.eventType == event.TypeMode && !ok {
			t.Errorf("no format string matches the pattern %s", p.message)
		}
	}
}
