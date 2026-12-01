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
	// message is the regular expression for the log message. The group
	// named "url" is the URL of a backup. The event gets the name of the
	// backup from it, in the field "backup".
	message *regexp.Regexp

	eventType event.Type

	// to is the new value.
	to string

	// toIfCancelled is the new value when the log field "error" says
	// that the restore was cancelled. It is empty if the line is never
	// about a cancel.
	toIfCancelled string

	// fields are event fields that the line implies, such as the mode of
	// a restore.
	fields map[string]string
}

// objectFields are the log fields that can have the name of the object, in
// the order to look at them. The engine writes its name in engineName on
// every line, and the replica writes its name in replicaName.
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
//
// The lines so far are about the restore of a backup. The engine restores
// a backup of the v2 data engine, and its lines look like this:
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
// A replica can restore a backup too, and writes the same lines with its
// own name. It has its own lines for "completed" and "cancelled". It has no
// line for "failed": on a replica, a restore that fails ends with "error".
//
// The instance-manager also writes "Backup restore complete, tearing down
// NVMe-TCP frontend". That line is not in the list: the instance-manager
// writes it after a restore that failed too.
//
// The patterns are from the source of longhorn-spdk-engine, v1.14.0-dev.
// The lines of the engine for "started", "error", "failed", and
// "cancelled" are tested against real logs. No bundle seen so far has the
// other lines: a restore that completed, a restore on a replica, an
// incremental restore, and an idle restore.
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
}

// Match turns a log line into an event. It returns false when the line is
// not in patterns, or when the line is about another volume.
//
// The object of the event is the engine or the replica that wrote the
// line. Match takes its name from a log field, and not from the message: a
// line about a restore also has the name of the volume that the backup was
// made from, and the line is not about that volume.
//
// The event has the log field "error", if the line has it.
//
// Match does not know which file the line came from. The caller must set
// the node, file, line number, and raw text of the event.
//
// The lines about a device-mapper device are not in patterns. They need to
// be read in order. See DMTracker.
func Match(e logline.Entry, v *resolve.Volume) (event.Event, bool) {
	for _, p := range patterns {
		groups := p.message.FindStringSubmatch(e.Message)
		if groups == nil {
			continue
		}

		name := ""
		for _, field := range objectFields {
			if name = e.Fields[field]; name != "" {
				break
			}
		}
		// Skip the line when the object does not belong to this volume.
		object, ok := v.Find(name)
		if !ok {
			return event.Event{}, false
		}

		fields := map[string]string{"to": p.to}
		for key, value := range p.fields {
			fields[key] = value
		}
		if i := p.message.SubexpIndex("url"); i >= 0 {
			if m := backupName.FindStringSubmatch(groups[i]); m != nil {
				fields["backup"] = m[1]
			}
		}
		if err := e.Fields["error"]; err != "" {
			fields["error"] = err
			if p.toIfCancelled != "" && strings.Contains(err, cancelledError) {
				fields["to"] = p.toIfCancelled
			}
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
