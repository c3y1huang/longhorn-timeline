package instancemanager

import (
	"maps"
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
