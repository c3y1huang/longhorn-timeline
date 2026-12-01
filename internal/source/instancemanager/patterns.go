package instancemanager

import (
	"regexp"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
)

// pattern describes one log line that the timeline shows, and how to turn
// that line into an event.
type pattern struct {
	// message is the regular expression for the log message.
	//
	// A named group such as (?P<from>...) is saved as the event field
	// "from". Two groups are different:
	//   - "object" is the name of the object of the event. A pattern
	//     without it takes the name from a log field. See objectFields.
	//   - "url" is the URL of a backup. The event gets the name of the
	//     backup from it, in the field "backup".
	message *regexp.Regexp

	// objectField is the log field that has the name of the program
	// object that wrote the line, such as "engineFrontendName". Set it
	// when a line has more than one name field, so that the pattern
	// says which one it means.
	//
	// Leave it empty to use objectFields. This is not the same as in
	// the patterns of longhorn-manager, where an empty objectField
	// means that the name is in the message.
	objectField string

	// nameInMessage says that the line has no log field with a name,
	// and that the group "object" of the message is the only name. The
	// instance-manager writes such lines about an engine frontend, not
	// the engine frontend itself.
	//
	// A pattern sets objectField or nameInMessage, and not both.
	nameInMessage bool

	eventType event.Type

	// to is the new value. Leave it empty when a group named "to" has
	// it.
	to string

	// toIfCancelled is the new value when the log field "error" says
	// that the restore was cancelled. It is empty if the line is never
	// about a cancel.
	toIfCancelled string

	// fields are event fields that the line implies, such as the mode of
	// a restore.
	fields map[string]string

	// copyFields are log fields that the event gets too, with the same
	// name, if the line has them.
	copyFields []string

	// noEvent says that the line is not an event. The pattern is in the
	// list so that no later pattern takes the line: a later pattern has
	// the same message for another kind of object.
	noEvent bool
}

// objectFields are the log fields that can have the name of the program
// object that wrote the line, in the order to look at them. The engine
// writes its name in engineName on every line, and the replica writes its
// name in replicaName.
//
// A pattern uses this list when it does not set objectField. The engine
// and the replica write the same messages about a restore, so the patterns
// for a restore need both fields.
//
// For a pattern without the group "object", this is the object of the
// event.
var objectFields = []string{"engineName", "replicaName"}

// cancelledError is in the error of a restore that was cancelled. The
// instance-manager looks for the same text to tell a cancel from a
// failure.
const cancelledError = "backup restoration is cancelled"

// backupName matches the name of a backup in the URL of the backup:
//
//	nfs://host/store?backup=backup-ba133131779e49e7&volume=vol-1
//
// The volume in the URL is the volume that the backup was made from. It is
// not the volume that the backup is restored into.
var backupName = regexp.MustCompile(`[?&]backup=([^&]+)`)

// patterns is the list of log lines that become events.
//
// Every event has the field "to", which is the new value.
// An event also has the field "from" when the line gives the old value.
//
// # Restore of a backup
//
// The engine restores a backup of the v2 data engine, and its lines look
// like this:
//
//	msg="Starting a new full restore for backup nfs://host/store?backup=backup-1&volume=vol-1" engineName=res-vol-1-e-0 volumeName=res-vol-1
//	msg="Found backup restoration error" engineName=res-vol-1-e-0 error="failed to decompress and verify block ..."
//	msg="Failed to complete backup restore" engineName=res-vol-1-e-0 error="failed to wait for engine restore complete: ..."
//
// A restore ends in one of these ways:
//   - "completed".
//   - "failed", after an "error" that says what went wrong. The engine
//     writes the "error" line when it sees the problem, and the "failed"
//     line after it took the target of the restore away. The kernel
//     writes its lines about the lost target between the two.
//   - "cancelled". The engine has no line of its own for a cancel: it
//     writes the same line as for a failure, with an error that says that
//     the restore was cancelled.
//
// A restore can also fail early, when the engine sets it up or opens the
// device. The engine then writes another line:
//
//	msg="Cleaning up temporary NVMe-TCP target nqn.2023-01.io.longhorn.spdk:volume-res-vol-1 after restore flow failure" engineName=res-vol-1-e-0
//
// It is a "failed" event too, with no error: the line does not say what
// went wrong. The reason is on a line before it that names no object,
// such as "Failed to restore delta block backup". Such a restore can be
// "failed" with no "started" from the instance-manager before it.
//
// A replica can restore a backup too, and writes the same lines with its
// own name. It has its own lines for "completed" and "cancelled". It has no
// line for "failed": on a replica, a restore that fails ends with "error".
//
// The restore frontend also writes "Backup restore complete, tearing down
// NVMe-TCP frontend". That line is not an event of the restore: the
// restore frontend writes it after a restore that failed too. It is a
// lifecycle event of the restore frontend. See below.
//
// The patterns are from the source of longhorn-spdk-engine, v1.14.0-dev.
// The lines of the engine for "started", "error", "failed", and
// "cancelled" are tested against real logs. The line of a restore that
// fails early is from one real log, and not from the source. No bundle
// seen so far has the
// other lines: a restore that completed, a restore on a replica, an
// incremental restore, and an idle restore.
//
// # Mode of a replica
//
// An engine keeps a mode for each of its replicas: RW for a replica that
// has all the data, WO for a replica that is being rebuilt, and ERR for a
// replica that the engine does not use. The engine writes a line when it
// changes the mode, and the line says why:
//
//	msg="Engine failed to get backend vol-1-r-aaa with address 10.42.1.17:20025, mark the mode from RW to ERR" engineName=vol-1-e-0 error="... connection refused"
//
// The event is an event of the replica, with the type "mode". The name of
// the replica is in the message, at a place that depends on the message.
// So each message has its own pattern. Some messages name two replicas, and
// the one whose mode changes is not always the first.
//
// Some things to know about these lines:
//   - The old mode can be empty, when the engine did not have the replica
//     before. The line then has two spaces: "mode from  to ERR".
//   - A line can give the same mode as the old and the new one, such as
//     "from ERR to ERR". Nothing changed, so the line is not an event.
//   - No line says that a mode changes to WO. The engine sets WO when a
//     rebuild starts.
//   - The engine writes most of these lines when it checks its replicas,
//     every 3 seconds, and not at the time when a replica was lost. So a
//     kernel line about the path to the same replica can be a few seconds
//     before or after the event.
//
// The patterns are the twelve lines in engine.go of longhorn-spdk-engine,
// v1.14.0-dev, that give the mode change in the message of an engine log
// line. Four of them are tested against real
// logs: "failed to get backend", "failed to start replica ... rebuilding",
// "failed to finish rebuilding dst replica", and "succeeded to finish
// rebuilding dst replica". TestModePatternsCoverSource has the full list.
//
// Two changes to ERR are not in the list:
//   - A replica that is being rebuilt reports an error. The engine writes
//     "Skip WO replica during info update", and the sentence about the
//     mode is in the log field "error".
//   - "Dst replica ... is not RW (mode=...), marking it ERR for
//     linked-clone". The line does not have the old mode.
//
// # Rebuild of a replica
//
// The engine rebuilds a replica with the data of a healthy replica, and
// writes a line at the start and at the end:
//
//	msg="Engine started to rebuild replica vol-1-r-bbb from healthy replica vol-1-r-aaa with fastSync true" engineName=vol-1-e-0
//	msg="Engine finished rebuilding replica vol-1-r-bbb from healthy replica vol-1-r-aaa" engineName=vol-1-e-0
//	msg="Engine failed to finish rebuilding replica vol-1-r-bbb from healthy replica vol-1-r-aaa (dstErr=...)" engineName=vol-1-e-0
//
// The event is an event of the replica that is rebuilt, with the type
// "rebuild". The field "healthyReplica" is the replica that the data
// comes from. For "failed", the field "error" is the dstErr of the
// message.
//
// Some things to know about these lines:
//   - A rebuild can be "failed" with no "started" before it. The engine
//     writes "started" after the setup of the rebuild, and a rebuild whose
//     setup fails goes to the end without it.
//   - The mode event is written first: "mode: WO -> RW" is a few
//     milliseconds before "rebuild: completed".
//   - The engine has one more line for the end: "Engine finished
//     rebuilding RPC cleanup for replica ... but replica mode is ERR due
//     to concurrent downgrade during unlocked phase". It is not in the
//     list. No bundle seen so far has it.
//
// The three patterns are tested against real logs.
//
// # Recovery of an engine frontend
//
// When the instance-manager starts, it looks for the engine frontends
// that it had before, and tries to take over the NVMe device that each of
// them left on the node. The lines of a recovery that fails look like
// this:
//
//	msg="Recovered engine frontend vol-1-ef-0 for volume vol-1 from persisted record"
//	msg="Failed to recover engine frontend vol-1-ef-0 from host" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0 error="NVMe/TCP target 10.42.2.22:20006 is not reachable during recovery: ..."
//	msg="Removing engine frontend vol-1-ef-0 from map: recovery failed" error="NVMe/TCP target 10.42.2.22:20006 is not reachable during recovery: ..."
//
// The event is an event of the engine frontend, with the type "recovery".
// Two programs write these lines:
//   - The engine frontend writes the result: "failed" or "completed".
//     These lines have the name of the engine too, so the patterns say
//     that the object is in engineFrontendName.
//   - The instance-manager writes the other lines. They have no log field
//     with a name, so the patterns take the name from the message. See
//     nameInMessage.
//
// A recovery starts with "started", and ends in one of these ways:
//   - "completed".
//   - "failed", and then "removed" with the reason "recovery failed": the
//     instance-manager drops the engine frontend. Both lines have the same
//     error, so the timeline shows it two times.
//   - "removed" with the reason "device not found on host". There is no
//     "failed" before it.
//   - "cancelled": something else took the engine frontend during the
//     recovery. There is no "failed" before it.
//   - "completed", and then "superseded": the recovery worked, but a new
//     engine frontend with the same name was made during it, and the
//     instance-manager threw the result away. So "completed" is not always
//     the last word.
//
// The message of "started" says "Recovered engine frontend". Do not read
// it as the end: the instance-manager writes it when it has read the
// saved record of the engine frontend, before it tries the recovery.
//
// A recovery is "started" only for an engine frontend that has a saved
// record. So after the instance-manager starts again, a volume can have
// no recovery events at all.
//
// Some lines about a recovery are not in the list:
//   - "Recovering ... engine frontend(s) from persisted records". It does
//     not name an engine frontend.
//   - "Engine frontend ... already exists in map, skipping recovery", and
//     the line like it for a volume. No recovery starts.
//   - The warnings before a recovery fails, such as "NVMe/TCP target ...
//     is not reachable during recovery of engine frontend ...". The error
//     of the "failed" line has the same reason.
//
// After a recovery fails, the instance-manager deletes the engine
// frontend. Those lines are lifecycle events. See the next part.
//
// The patterns for "started", "failed", and "removed" with the reason
// "recovery failed" are tested against a real log. No bundle seen so far
// has the other lines: they are from the source of longhorn-spdk-engine,
// v1.14.0-dev.
//
// # Lifecycle of an engine frontend
//
// The instance-manager makes an engine frontend when a volume is attached,
// and deletes it when the volume is detached. The engine frontend writes a
// line before and after each step:
//
//	msg="Creating engine frontend" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0 targetAddress="10.42.2.22:20006"
//	msg="Created engine frontend" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0
//	msg="Deleting engine frontend" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0
//	msg="Deleted engine frontend" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0
//
// The event is an event of the engine frontend, with the type "lifecycle".
// Its values are "creating", "created", "create failed", "deleting",
// "deleted", and "delete failed". A "creating" event has the field
// "targetAddress": the address of the engine that the engine frontend
// connects to.
//
// The type is not "state". The state of an engine frontend is what
// Longhorn reports for it, such as "running", and it comes from the
// longhorn-manager log. These lines say that the object is there in the
// instance-manager or not.
//
// The engine frontend writes "Created engine frontend" two times, one
// right after the other, from two places in its code. Both lines are
// events, and the timeline shows them as one event with the count 2.
//
// The four lines of the example are tested against real logs. The two
// lines for a failure are from the source of longhorn-spdk-engine,
// v1.14.0-dev.
//
// A restore frontend has other lines. It is the engine frontend that the
// instance-manager makes for the time of one backup restore, with the
// name of the engine and "-restore". See resolve.Find. Its lines look
// like this:
//
//	msg="Creating temporary engine frontend for backup restore request" engine=vol-1-e-0 enginefrontend=vol-1-e-0-restore
//	msg="Created engine frontend" engineFrontendName=vol-1-e-0-restore engineName=vol-1-e-0
//	msg="Backup restore complete, tearing down NVMe-TCP frontend" engineFrontendName=vol-1-e-0-restore engineName=vol-1-e-0
//	msg="Unregistering the restore frontend after the successful data path teardown; the engine can accept a new restore" engineFrontendName=vol-1-e-0-restore engineName=vol-1-e-0
//
// They are the events "creating", "created", "deleting", and "deleted".
// Some things to know about these lines:
//   - The instance-manager writes the first line, and the name of the
//     restore frontend is in the log field "enginefrontend". The event
//     has no "targetAddress".
//   - "deleting" does not say that the restore completed, whatever the
//     message says. See the part about a restore above.
//   - A restore that fails early has no "deleting" and no "deleted": the
//     engine cleans up, and writes "Cleaning up temporary NVMe-TCP target
//     ... after restore flow failure" with its own name. That line is a
//     "failed" event of the restore, on the engine. The next restore
//     starts with "creating" again.
//   - The restore frontend writes "Created engine frontend" one time.
//
// The four lines are tested against real logs. The restore frontend may
// have a line for a teardown that fails. It is not in the list: no bundle
// seen so far has it.
//
// # Expansion of a volume
//
// To make a volume larger, the instance-manager tells the engine frontend
// to expand. The engine frontend tells the engine, and the engine makes
// its replicas and its own device larger. Both write a line at the start
// and at the end. The lines of an expansion that fails look like this:
//
//	msg="Expanding engine frontend" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0
//	msg="Expanding engine via backend-reset raid1 resize from size 1073741824 to 2147483648" engineName=vol-1-e-0
//	msg="Engine vol-1-e-0 failed to expand" engineName=vol-1-e-0 error="failed to get raid bdev ..."
//	msg="Engine vol-1-ef-0 failed to expand from size 1073741824 to 2147483648" engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0 error="..."
//
// The event is an event of the engine frontend or of the engine, with
// the type "expansion". The fields "fromSize" and "size" are the old and
// the new size in bytes, if the line has them. The values are:
//   - "started". The engine has two ways to expand, with a line for each.
//   - "completed".
//   - "failed".
//   - "completed with replica failures": the size changed, but not on
//     every replica. The engine took the replicas that failed out.
//   - "partly failed", of an engine frontend: the engine did not expand
//     in full, and the engine frontend keeps its old size.
//   - "failed after backend expanded", of an engine frontend: the engine
//     has the new size, but a step of the engine frontend after that
//     failed.
//
// The engine frontend and the engine write the same message for
// "completed". See the order of the patterns below.
//
// Some lines about an expansion are not in the list:
//   - "Failed to expand from size ... to ...", at the level info. Both
//     write it after the line of the failure, which has the error.
//   - "Engine vol-1-ef-0 failed to expand", the second line that the
//     engine frontend writes for one failure. It has a pattern with
//     noEvent, so that the pattern of the engine does not take it.
//   - "Expanding volume to size ..." and "Expanding engine completed".
//     The lines in the list say the same.
//   - The lines of the check before an expansion, such as "Prechecking
//     engine expansion". The engine writes them every few seconds.
//   - The lines about the parts of a volume with erasure coding, such as
//     "Expanding shard to size ...".
//
// The lines "started", "completed", and "failed" of the engine frontend,
// and "started" by backend-reset, "completed", and "failed" of the
// engine, are tested against a real log. The other lines are from the
// source of longhorn-spdk-engine, v1.14.0-dev.
//
// # Order of the patterns
//
// Match uses the first pattern that fits the line. Two kinds of objects
// can write the same message, and then the list has one pattern for each,
// with its objectField. Put the pattern of the engine frontend first: a
// line of an engine frontend has engineFrontendName and engineName, so
// the pattern of the engine fits it too. A line of an engine has no
// engineFrontendName, so Match goes on to the next pattern.
var patterns = []pattern{
	{
		message:   regexp.MustCompile(`^Starting a new full restore for backup (?P<url>\S+)$`),
		eventType: event.TypeRestore,
		to:        "started",
		fields:    map[string]string{"mode": "full"},
	},
	{
		message:   regexp.MustCompile(`^Starting an incremental restore for backup (?P<url>\S+)$`),
		eventType: event.TypeRestore,
		to:        "started",
		fields:    map[string]string{"mode": "incremental"},
	},
	{
		message:   regexp.MustCompile(`^Found backup restoration error$`),
		eventType: event.TypeRestore,
		to:        "error",
	},
	{
		// No block of the backup was restored for a long time.
		message:   regexp.MustCompile(`^Aborting idle restore$`),
		eventType: event.TypeRestore,
		to:        "error",
	},
	{
		message:       regexp.MustCompile(`^Failed to complete backup restore$`),
		eventType:     event.TypeRestore,
		to:            "failed",
		toIfCancelled: "cancelled",
	},
	{
		// The engine writes the line after a restore that failed
		// early. The line has no reason.
		message:     regexp.MustCompile(`^Cleaning up temporary NVMe-TCP target \S+ after restore flow failure$`),
		objectField: "engineName",
		eventType:   event.TypeRestore,
		to:          "failed",
	},
	{
		message:   regexp.MustCompile(`^Backup restoration is cancelled$`),
		eventType: event.TypeRestore,
		to:        "cancelled",
	},
	{
		message:   regexp.MustCompile(`^Background backup restore completion finished$`),
		eventType: event.TypeRestore,
		to:        "completed",
	},
	{
		message:   regexp.MustCompile(`^Backup restoration completed successfully$`),
		eventType: event.TypeRestore,
		to:        "completed",
	},

	modePattern(`^Failed to get bdev from replica (?P<object>\S+) with address \S* during engine creation, will mark the mode to (?P<to>ERR) and continue$`),
	modePattern(`^Engine failed to disconnect replica (?P<object>\S+) with bdev \S* during deletion, will update the mode from (?P<from>\S*) to (?P<to>ERR)$`),
	modePattern(`^Engine failed to start replica (?P<object>\S+) rebuilding, will mark the rebuilding replica mode from (?P<from>\S*) to (?P<to>ERR)$`),
	// The mode that changes is the mode of the second replica.
	modePattern(`^Engine failed to do shallow copy from src replica \S+ to dst replica (?P<object>\S+), will mark the rebuilding replica mode from (?P<from>\S*) to (?P<to>ERR)$`),
	modePattern(`^Engine failed to finish rebuilding dst replica (?P<object>\S+), will update the mode from (?P<from>\S*) to (?P<to>ERR) then continue rebuilding src replica \S+ finish$`),
	modePattern(`^Engine succeeded to finish rebuilding dst replica (?P<object>\S+), will update the mode from (?P<from>\S*) to (?P<to>RW)$`),
	modePattern(`^Engine failed to issue operation \S+ for replica (?P<object>\S+) snapshot \S*, will mark the replica mode from (?P<from>\S*) to (?P<to>ERR)$`),
	modePattern(`^Engine marked replica (?P<object>\S+) mode from (?P<from>\S*) to (?P<to>ERR) since its address \S* or bdev name \S* is empty during ValidateAndUpdate$`),
	modePattern(`^Engine found valid NVMe for replica (?P<object>\S+), will update the mode from (?P<from>\S*) to (?P<to>ERR) during ValidateAndUpdate$`),
	modePattern(`^Engine found unexpected mode for replica (?P<object>\S+) with address \S* during info update from replica, mark the mode from (?P<from>\S*) to (?P<to>ERR) and continue info update for other replicas$`),
	modePattern(`^Engine failed to get backend (?P<object>\S+) with address \S*, mark the mode from (?P<from>\S*) to (?P<to>ERR)$`),
	// The replica is the third name, after a backing image and a disk.
	modePattern(`^Failed to get backing image \S* with disk UUID \S* from replica (?P<object>\S+) head parent \S*, will mark the mode from (?P<from>\S*) to (?P<to>ERR) and continue info update for other replicas$`),

	{
		message:   regexp.MustCompile(`^Engine started to rebuild replica (?P<object>\S+) from healthy replica (?P<healthyReplica>\S+) with fastSync (?P<fastSync>\S+)$`),
		eventType: event.TypeRebuild,
		to:        "started",
	},
	{
		message:   regexp.MustCompile(`^Engine finished rebuilding replica (?P<object>\S+) from healthy replica (?P<healthyReplica>\S+)$`),
		eventType: event.TypeRebuild,
		to:        "completed",
	},
	{
		message:   regexp.MustCompile(`^Engine failed to finish rebuilding replica (?P<object>\S+) from healthy replica (?P<healthyReplica>\S+) \(dstErr=(?P<error>.*)\)$`),
		eventType: event.TypeRebuild,
		to:        "failed",
	},

	{
		// The message says "Recovered", but the recovery did not start
		// yet: the instance-manager has only read the saved record.
		message:       regexp.MustCompile(`^Recovered engine frontend (?P<object>\S+) for volume \S+ from persisted record$`),
		nameInMessage: true,
		eventType:     event.TypeRecovery,
		to:            "started",
	},
	{
		message:     regexp.MustCompile(`^Failed to recover engine frontend \S+ from host$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeRecovery,
		to:          "failed",
	},
	{
		message:     regexp.MustCompile(`^Successfully recovered engine frontend from host$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeRecovery,
		to:          "completed",
	},
	{
		message:       regexp.MustCompile(`^Removing engine frontend (?P<object>\S+) from map: (?P<reason>recovery failed|device not found on host)$`),
		nameInMessage: true,
		eventType:     event.TypeRecovery,
		to:            "removed",
	},
	{
		message:       regexp.MustCompile(`^Recovery of engine frontend (?P<object>\S+) cancelled: evicted by concurrent operation$`),
		nameInMessage: true,
		eventType:     event.TypeRecovery,
		to:            "cancelled",
	},
	{
		// The line comes after "completed".
		message:       regexp.MustCompile(`^Engine frontend (?P<object>\S+) was superseded during recovery, cleaning up recovered resources$`),
		nameInMessage: true,
		eventType:     event.TypeRecovery,
		to:            "superseded",
	},

	{
		message:     regexp.MustCompile(`^Creating engine frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "creating",
		copyFields:  []string{"targetAddress"},
	},
	{
		message:     regexp.MustCompile(`^Created engine frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "created",
	},
	{
		message:     regexp.MustCompile(`^Failed to create engine frontend \S+$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "create failed",
	},
	{
		message:     regexp.MustCompile(`^Deleting engine frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "deleting",
	},
	{
		message:     regexp.MustCompile(`^Deleted engine frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "deleted",
	},
	{
		message:     regexp.MustCompile(`^Failed to delete engine frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "delete failed",
	},
	{
		// The instance-manager writes the line, with the name of the
		// restore frontend in a log field of its own.
		message:     regexp.MustCompile(`^Creating temporary engine frontend for backup restore request$`),
		objectField: "enginefrontend",
		eventType:   event.TypeLifecycle,
		to:          "creating",
	},
	{
		// The message says "complete", but the restore frontend writes
		// it after a restore that failed too.
		message:     regexp.MustCompile(`^Backup restore complete, tearing down NVMe-TCP frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "deleting",
	},
	{
		message:     regexp.MustCompile(`^Unregistering the restore frontend after the successful data path teardown; the engine can accept a new restore$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeLifecycle,
		to:          "deleted",
	},

	// The patterns of the engine frontend are first. See the order of
	// the patterns above.
	{
		message:     regexp.MustCompile(`^Expanding engine frontend$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeExpansion,
		to:          "started",
	},
	{
		message:     regexp.MustCompile(`^Succeeded to expand from size (?P<fromSize>\d+) to (?P<size>\d+)$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeExpansion,
		to:          "completed",
	},
	{
		message:     regexp.MustCompile(`^Engine \S+ failed to expand from size (?P<fromSize>\d+) to (?P<size>\d+)$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeExpansion,
		to:          "failed",
	},
	{
		// The engine frontend writes this line after the "failed"
		// line, about the same failure.
		message:     regexp.MustCompile(`^Engine \S+ failed to expand$`),
		objectField: "engineFrontendName",
		noEvent:     true,
	},
	{
		message:     regexp.MustCompile(`^Expanded from size (?P<fromSize>\d+) to (?P<size>\d+), but some replicas failed: (?P<error>.*)$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeExpansion,
		to:          "completed with replica failures",
	},
	{
		message:     regexp.MustCompile(`^Partially failed to expand from size (?P<fromSize>\d+) to (?P<size>\d+); keeping engine frontend size at \d+: (?P<error>.*)$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeExpansion,
		to:          "partly failed",
	},
	{
		message:     regexp.MustCompile(`^Expanded from size (?P<fromSize>\d+) to (?P<size>\d+) but encountered post-expansion error$`),
		objectField: "engineFrontendName",
		eventType:   event.TypeExpansion,
		to:          "failed after backend expanded",
	},

	{
		message:     regexp.MustCompile(`^Expanding engine from size (?P<fromSize>\d+) to (?P<size>\d+) without tearing down raid bdev$`),
		objectField: "engineName",
		eventType:   event.TypeExpansion,
		to:          "started",
	},
	{
		message:     regexp.MustCompile(`^Expanding engine via backend-reset raid1 resize from size (?P<fromSize>\d+) to (?P<size>\d+)$`),
		objectField: "engineName",
		eventType:   event.TypeExpansion,
		to:          "started",
	},
	{
		message:     regexp.MustCompile(`^Succeeded to expand from size (?P<fromSize>\d+) to (?P<size>\d+)$`),
		objectField: "engineName",
		eventType:   event.TypeExpansion,
		to:          "completed",
	},
	{
		message:     regexp.MustCompile(`^Engine \S+ failed to expand$`),
		objectField: "engineName",
		eventType:   event.TypeExpansion,
		to:          "failed",
	},
	{
		message:     regexp.MustCompile(`^Expanded from size (?P<fromSize>\d+) to (?P<size>\d+), but some replicas failed and were removed from the raid bdev: (?P<error>.*)$`),
		objectField: "engineName",
		eventType:   event.TypeExpansion,
		to:          "completed with replica failures",
	},
}

// modePattern returns the pattern for a message that changes the mode of a
// replica. The message has the groups "object" and "to", and "from" if it
// gives the old mode.
func modePattern(message string) pattern {
	return pattern{message: regexp.MustCompile(message), eventType: event.TypeMode}
}

// Match turns a log line into an event. It returns false when the line is
// not in patterns, or when the line is about another volume.
//
// Match uses the first pattern whose message fits the line. A pattern
// with an objectField fits only a line that has that log field.
//
// The object of the event is one of these:
//   - The engine, the engine frontend, or the replica that wrote the line.
//     Match takes its name from a log field, and not from the message: a
//     line about a restore also has the name of the volume that the backup
//     was made from, and the line is not about that volume.
//   - The replica that the pattern finds in the message, for a line that an
//     engine wrote about one of its replicas. The engine and the replica
//     must both belong to the volume.
//   - The engine frontend that the pattern finds in the message, for a
//     line that the instance-manager wrote with no name in a log field.
//     See nameInMessage.
//
// The event has the log field "error", if the line has it.
//
// Match returns false for a line that gives the same value as the old and
// the new one: nothing changed. It also returns false for a line whose
// pattern has noEvent.
//
// Match does not know which file the line came from. The caller must set
// the node, file, line number, and raw text of the event.
//
// The lines about a device-mapper device are not in patterns. They need to
// be read in order. See DMTracker.
func Match(e logline.Entry, v *resolve.Volume) (event.Event, bool) {
	for _, p := range patterns {
		groups, ok := namedGroups(p.message, e.Message)
		if !ok {
			continue
		}

		// Skip the line when the object does not belong to this volume.
		var object resolve.Object
		if p.nameInMessage {
			object, ok = v.Find(groups["object"])
		} else {
			name := e.Fields[p.objectField]
			if p.objectField != "" && name == "" {
				// Another kind of object wrote the line, with the same
				// message. A later pattern can be for it.
				continue
			}
			if p.objectField == "" {
				for _, field := range objectFields {
					if name = e.Fields[field]; name != "" {
						break
					}
				}
			}
			object, ok = v.Find(name)
			if inMessage := groups["object"]; ok && inMessage != "" {
				object, ok = v.Find(inMessage)
			}
		}
		if !ok || p.noEvent {
			return event.Event{}, false
		}

		fields := map[string]string{}
		if err := e.Fields["error"]; err != "" {
			fields["error"] = err
		}
		for key, value := range p.fields {
			fields[key] = value
		}
		for _, key := range p.copyFields {
			if value := e.Fields[key]; value != "" {
				fields[key] = value
			}
		}
		for key, value := range groups {
			switch {
			case key == "object" || value == "":
				// Skip the object, and a group that matched nothing.
			case key == "url":
				if m := backupName.FindStringSubmatch(value); m != nil {
					fields["backup"] = m[1]
				}
			default:
				fields[key] = value
			}
		}
		if p.to != "" {
			fields["to"] = p.to
		}
		if p.toIfCancelled != "" && strings.Contains(e.Fields["error"], cancelledError) {
			fields["to"] = p.toIfCancelled
		}
		if fields["from"] == fields["to"] {
			return event.Event{}, false
		}
		return event.Event{
			Time:   e.Time,
			Source: event.SourceIM,
			Kind:   object.Kind,
			Object: object.Name,
			Type:   p.eventType,
			Fields: fields,
		}, true
	}
	return event.Event{}, false
}

// namedGroups returns the named groups of the pattern in the text, by
// name. It returns false if the text does not match the pattern.
func namedGroups(pattern *regexp.Regexp, text string) (map[string]string, bool) {
	m := pattern.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	groups := map[string]string{}
	for i, name := range pattern.SubexpNames() {
		if name != "" {
			groups[name] = m[i]
		}
	}
	return groups, true
}
