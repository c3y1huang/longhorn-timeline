package timeline

import (
	"slices"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// durationTypes are the types of events that are about a piece of work
// with a start and an end.
var durationTypes = []event.Type{event.TypeRestore, event.TypeRebuild, event.TypeRecovery, event.TypeExpansion}

// The values of the field "to" that addDurations knows.
const (
	workStarted = "started"
	workError   = "error"
)

// addDurations gives the event that ends a piece of work the field
// "duration": the time from the "started" event to this one. The field
// is in InferredFields, because no log line has it.
//
// It is for the events of the instance-manager logs with a type in
// durationTypes: a restore, a rebuild, a recovery, and an expansion. The
// longhorn-manager has a "started" event for a restore too, from the
// time when it asked for the restore. That event does not count here.
//
// It applies these rules, for the events of one object and one type:
//   - "started" is the start. A second "started" with no end between
//     them is the new start: the logs do not have the end of the first.
//   - "error" is not the end. A restore writes "error" when it sees the
//     problem, and "failed" when it has cleaned up.
//   - Any other event is the end, for example "completed", "failed", or
//     "cancelled". It uses the start up: an event after it has no
//     duration, until the next "started". So "failed" and then "removed"
//     of one recovery give one duration, on "failed".
//   - An end with no start before it has no duration. The start can be
//     before the log begins, or the work can fail before it writes
//     "started".
//   - An end with a time before its start has no duration. That is an
//     event that is out of order.
//
// The duration is in whole seconds from one minute, for example "8m40s",
// and in milliseconds below that, for example "2.345s" or "153ms".
//
// The events must be in timeline order. See event.Sort. addDurations
// changes the events in the list.
func addDurations(events []event.Event) {
	type work struct {
		kind      event.Kind
		object    string
		eventType event.Type
	}
	started := map[work]time.Time{}

	for i := range events {
		e := &events[i]
		if e.Source != event.SourceIM || !slices.Contains(durationTypes, e.Type) {
			continue
		}
		key := work{e.Kind, e.Object, e.Type}
		switch e.Fields["to"] {
		case workStarted:
			started[key] = e.Time
		case workError:
		default:
			start, ok := started[key]
			delete(started, key)
			if !ok || e.Time.Before(start) {
				continue
			}
			e.Fields["duration"] = formatDuration(e.Time.Sub(start))
			e.InferredFields = append(slices.Clone(e.InferredFields), "duration")
			slices.Sort(e.InferredFields)
		}
	}
}

// formatDuration returns a duration in whole seconds if it is a minute or
// longer, and in milliseconds if it is shorter.
func formatDuration(d time.Duration) string {
	if d >= time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(time.Millisecond).String()
}
