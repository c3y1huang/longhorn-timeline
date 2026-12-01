package manager

import (
	"maps"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
)

// testVolume is vol-1 with one engine, one engine frontend, and one replica.
func testVolume() *resolve.Volume {
	return &resolve.Volume{
		Name:       "vol-1",
		DataEngine: "v2",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
			{Kind: event.KindEngineFrontend, Name: "vol-1-ef-0", Node: "node-1"},
			{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-2"},
		},
	}
}

const logTime = `time="2026-11-25T07:24:36.986110769Z" `

// TestPatterns has one sample line for each pattern.
func TestPatterns(t *testing.T) {
	tests := []struct {
		pattern string
		line    string
		want    event.Event
	}{
		{
			pattern: "instance state",
			line:    `level=info msg="Instance vol-1-r-aaa state is updated from stopped to running" func="controller.(*InstanceHandler).ReconcileInstanceState.func1" file="instance_handler.go:365" dataEngine=v2 instance=vol-1-r-aaa instanceManager=instance-manager-abc specNodeID=node-2 volumeName=vol-1`,
			want:    event.Event{Kind: event.KindReplica, Object: "vol-1-r-aaa", Type: event.TypeState, Fields: map[string]string{"from": "stopped", "to": "running"}},
		},
		{
			pattern: "instance state, without an old state",
			line:    `level=info msg="Instance vol-1-e-0 state is updated from  to stopped" func="controller.(*InstanceHandler).ReconcileInstanceState.func1" file="instance_handler.go:365" dataEngine=v2 instance=vol-1-e-0 specNodeID= volumeName=vol-1`,
			want:    event.Event{Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeState, Fields: map[string]string{"to": "stopped"}},
		},
		{
			pattern: "volume owner",
			line:    `level=info msg="Volume got new owner node-2" func="controller.(*VolumeController).syncVolume" file="volume_controller.go:384" accessMode=rwo controller=longhorn-volume frontend=blockdev migratable=false node=node-2 owner=node-1 state=detached volume=vol-1`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeOwner, Fields: map[string]string{"from": "node-1", "to": "node-2"}},
		},
		{
			pattern: "engine owner",
			line:    `level=info msg="Engine got new owner node-1" func="controller.(*EngineController).syncEngine" file="engine_controller.go:349" controller=longhorn-engine engine=vol-1-e-0 node=node-1`,
			want:    event.Event{Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeOwner, Fields: map[string]string{"to": "node-1"}},
		},
		{
			pattern: "engine frontend owner",
			line:    `level=info msg="EngineFrontend got new owner node-1" func="controller.(*EngineFrontendController).syncEngineFrontend" file="engine_frontend_controller.go:330" controller=longhorn-engine-frontend engineFrontend=vol-1-ef-0 node=node-1`,
			want:    event.Event{Kind: event.KindEngineFrontend, Object: "vol-1-ef-0", Type: event.TypeOwner, Fields: map[string]string{"to": "node-1"}},
		},
		{
			pattern: "replica owner",
			line:    `level=info msg="Replica got new owner node-2" func="controller.(*ReplicaController).syncReplica" file="replica_controller.go:258" controller=longhorn-replica node=node-2 nodeID=node-2 ownerID=node-1 replica=vol-1-r-aaa`,
			want:    event.Event{Kind: event.KindReplica, Object: "vol-1-r-aaa", Type: event.TypeOwner, Fields: map[string]string{"from": "node-1", "to": "node-2"}},
		},
		{
			pattern: "volume created",
			line:    `level=info msg="Created volume vol-1: {Size:1073741824 Frontend:blockdev FromBackup: DataEngine:v2}" func="manager.(*VolumeManager).Create" file="volume.go:238"`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeState, Fields: map[string]string{"to": "created"}},
		},
		{
			pattern: "volume attached",
			line:    `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"vol-1\", UID:\"11111111-2222-3333-4444-555555555555\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"4075\", FieldPath:\"\"}): type: 'Normal' reason: 'Attached' volume vol-1 has been attached to node-1" func="record.(*eventBroadcasterImpl).StartLogging.func1" file="event.go:377"`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeState, Fields: map[string]string{"to": "attached", "node": "node-1"}},
		},
		{
			pattern: "volume detached",
			line:    `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"vol-1\", UID:\"11111111-2222-3333-4444-555555555555\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"3990\", FieldPath:\"\"}): type: 'Normal' reason: 'Detached' volume vol-1 has been detached" func="record.(*eventBroadcasterImpl).StartLogging.func1" file="event.go:377"`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeState, Fields: map[string]string{"to": "detached"}},
		},
		{
			pattern: "volume deleted",
			line:    `level=info msg="Deleted volume vol-1" func="manager.(*VolumeManager).Delete" file="volume.go:246"`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeState, Fields: map[string]string{"to": "deleted"}},
		},
		{
			pattern: "volume faulted, engine dead",
			line:    `level=warning msg="Engine of volume dead unexpectedly, setting v.Status.Robustness to faulted" func="controller.(*VolumeController).ReconcileVolumeState" file="volume_controller.go:1711" accessMode=rwo controller=longhorn-volume frontend=blockdev migratable=false node=node-1 owner=node-1 state=attached volume=vol-1`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeRobustness, Fields: map[string]string{"to": "faulted"}},
		},
		{
			pattern: "volume faulted, engine frontend dead",
			line:    `level=warning msg="EngineFrontend of volume dead unexpectedly, setting v.Status.Robustness to faulted" func="controller.(*VolumeController).ReconcileVolumeState" file="volume_controller.go:1722" accessMode=rwo controller=longhorn-volume frontend=blockdev migratable=false node=node-1 owner=node-1 state=attached volume=vol-1`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeRobustness, Fields: map[string]string{"to": "faulted"}},
		},
		{
			pattern: "volume degraded",
			line:    `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"vol-1\", UID:\"11111111-2222-3333-4444-555555555555\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"8793\", FieldPath:\"\"}): type: 'Normal' reason: 'Degraded' volume vol-1 became degraded" func="record.(*eventBroadcasterImpl).StartLogging.func1" file="event.go:383"`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeRobustness, Fields: map[string]string{"to": "degraded"}},
		},
		{
			pattern: "volume healthy",
			line:    `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"vol-1\", UID:\"11111111-2222-3333-4444-555555555555\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"9120\", FieldPath:\"\"}): type: 'Normal' reason: 'Healthy' volume vol-1 became healthy" func="record.(*eventBroadcasterImpl).StartLogging.func1" file="event.go:383"`,
			want:    event.Event{Kind: event.KindVolume, Object: "vol-1", Type: event.TypeRobustness, Fields: map[string]string{"to": "healthy"}},
		},
		{
			pattern: "restore started",
			line:    `level=info msg="Restoring backup" func="controller.(*EngineMonitor).restoreBackup" file="engine_controller.go:2193" backupTarget="nfs://backup.example:/store" backupVolume=src-vol-abc controller=longhorn-engine engine=vol-1-e-0 lastRestoredBackupName= node=node-1 requestedRestoredBackupName=backup-123`,
			want:    event.Event{Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeRestore, Fields: map[string]string{"to": "started", "backup": "backup-123"}},
		},
		{
			pattern: "restore restarted",
			line:    `level=warning msg="Restarted the backup restore after an engine-level error" func="controller.(*EngineMonitor).refresh" file="engine_controller.go:1511" backoffWindow=10s backup=backup-123 controller=longhorn-engine engine=vol-1-e-0 error="failed to read block 00f3.blk" node=node-1`,
			want:    event.Event{Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeRestore, Fields: map[string]string{"to": "restarted", "backup": "backup-123", "error": "failed to read block 00f3.blk"}},
		},
	}

	seen := map[string]bool{}
	for _, tt := range tests {
		t.Run(tt.pattern, func(t *testing.T) {
			entry, ok := logline.Parse(logTime + tt.line)
			if !ok {
				t.Fatal("Parse() returned false")
			}
			got, ok := Match(entry, testVolume())
			if !ok {
				t.Fatal("Match() returned false")
			}
			if !got.Time.Equal(entry.Time) || got.Source != event.SourceManager {
				t.Errorf("Match() time %v and source %q, want %v and %q", got.Time, got.Source, entry.Time, event.SourceManager)
			}
			if got.Kind != tt.want.Kind || got.Object != tt.want.Object || got.Type != tt.want.Type || !maps.Equal(got.Fields, tt.want.Fields) {
				t.Errorf("Match() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
		for _, p := range patterns {
			if p.message.MatchString(mustParse(t, logTime+tt.line).Message) {
				seen[p.name] = true
			}
		}
	}

	for _, p := range patterns {
		if !seen[p.name] {
			t.Errorf("pattern %q has no sample line", p.name)
		}
	}
}

func TestMatchIgnoresOtherLines(t *testing.T) {
	lines := map[string]string{
		"object of another volume":   `level=info msg="Instance res-vol-1-e-0 state is updated from stopped to running" instance=res-vol-1-e-0 volumeName=res-vol-1`,
		"volume with a longer name":  `level=info msg="Volume got new owner node-1" owner= state= volume=vol-10`,
		"event about another volume": `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"res-vol-1\", UID:\"1\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"1\", FieldPath:\"\"}): type: 'Normal' reason: 'Detached' volume res-vol-1 has been detached"`,
		"event about a replica":      `level=info msg="Event(v1.ObjectReference{Kind:\"Replica\", Namespace:\"longhorn-system\", Name:\"vol-1-r-aaa\", UID:\"1\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"1\", FieldPath:\"\"}): type: 'Normal' reason: 'Start' Starts vol-1-r-aaa"`,
		"instance manager owner":     `level=info msg="Instance Manager got new owner node-1" controller=longhorn-instance-manager instanceManager=instance-manager-abc node=node-1 nodeID=node-1`,
		"progress message":           `level=info msg="Creating new Replica" controller=longhorn-volume node=node-1 owner=node-1 replica=vol-1-r-aaa state= volume=vol-1`,

		// The Kubernetes event next to a "faulted" line. The line itself
		// is the event of the timeline.
		"event next to a faulted line":     `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"vol-1\", UID:\"1\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"1\", FieldPath:\"\"}): type: 'Warning' reason: 'DetachedUnexpectedly' Engine of volume vol-1 dead unexpectedly, setting v.Status.Robustness to faulted"`,
		"faulted line of another volume":   `level=warning msg="Engine of volume dead unexpectedly, setting v.Status.Robustness to faulted" controller=longhorn-volume node=node-1 owner=node-1 state=attached volume=res-vol-1`,
		"degraded event of another volume": `level=info msg="Event(v1.ObjectReference{Kind:\"Volume\", Namespace:\"longhorn-system\", Name:\"res-vol-1\", UID:\"1\", APIVersion:\"longhorn.io/v1beta2\", ResourceVersion:\"1\", FieldPath:\"\"}): type: 'Normal' reason: 'Degraded' volume res-vol-1 became degraded"`,
	}
	for name, line := range lines {
		if got, ok := Match(mustParse(t, logTime+line), testVolume()); ok {
			t.Errorf("%s: Match() = %+v, want false", name, got)
		}
	}
}

func TestMentions(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{"object in a field", `level=info msg="Creating new Replica" replica=vol-1-r-aaa volume=vol-1`, true},
		{"object in the message", `level=info msg="Creating instance vol-1-e-0"`, true},
		{"object in the message, before a colon", `level=info msg="Updating engine current replica address map to map[vol-1-r-aaa:10.0.0.1:20006]" engine=other-e-0`, true},
		{"deleted replica of the volume", `level=info msg="Cleaning up replica" replica=vol-1-r-501dc78a`, true},
		{"volume at the end of a sentence", `level=info msg="Cannot find a reusable failed replica for volume vol-1."`, true},
		{"another volume", `level=info msg="Creating instance res-vol-1-e-0" volume=res-vol-1`, false},
		{"name that only starts like the volume", `level=info msg="Failed to find the StorageClassName from the pvc vol-1-pvc"`, false},
		{"nothing about the volume", `level=info msg="Webhook leader elected: node-1"`, false},
	}
	for _, tt := range tests {
		if got := Mentions(mustParse(t, logTime+tt.line), testVolume()); got != tt.want {
			t.Errorf("%s: Mentions() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func mustParse(t *testing.T, line string) logline.Entry {
	t.Helper()
	entry, ok := logline.Parse(line)
	if !ok {
		t.Fatalf("Parse() returned false for %q", line)
	}
	return entry
}
