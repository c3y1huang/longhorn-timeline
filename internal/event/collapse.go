package event

import (
	"maps"
	"slices"
	"time"
)

// Collapse replaces each run of events that say the same thing about one
// object with the first event of the run. That event gets the number of
// events in the run in Count, and the time of the last one in LastTime.
//
// A program that tries again and again writes the same line many times.
// The lines are one fact: it happened this many times, from the first time
// to the last.
//
// Two events are in the same run when all of these hold:
//   - They have the same node, source, kind, object, type, fields, and
//     inferred fields.
//   - No other event about the object is between them. The object is the
//     kind and the name, on any node and from any source: another event
//     about it means that something changed, so the next event starts a
//     new run.
//   - The second one is at most gap after the first one. Two failures of
//     the same kind that are hours apart are two facts, also when the logs
//     have nothing else about the object between them.
//
// An event about another object does not end a run. So a collapsed event
// can have a LastTime that is after the time of the events that follow it.
//
// An event from the YAML of the bundle does not end a run either, and is
// never part of one. It is not a change: it says what the object was like
// when the bundle was collected. See SourceYAML.
//
// The events must be in timeline order. See Sort. Collapse returns a new
// list and does not change the events that it was given. An event that is
// not part of a run stays as it is, with no Count.
func Collapse(events []Event, gap time.Duration) []Event {
	type object struct {
		kind Kind
		name string
	}
	collapsed := make([]Event, 0, len(events))
	last := map[object]int{} // position in collapsed of the last event about an object

	for _, e := range events {
		if e.Source == SourceYAML {
			collapsed = append(collapsed, e)
			continue
		}
		key := object{e.Kind, e.Object}
		if i, ok := last[key]; ok && sameFact(collapsed[i], e) && e.Time.Sub(collapsed[i].lastTime()) <= gap {
			run := &collapsed[i]
			if run.Count == 0 {
				run.Count = 1
			}
			run.Count++
			// An event that is out of order has an earlier time. The
			// run then keeps the later time.
			run.LastTime = run.lastTime()
			if e.Time.After(run.LastTime) {
				run.LastTime = e.Time
			}
			continue
		}
		last[key] = len(collapsed)
		collapsed = append(collapsed, e)
	}
	return collapsed
}

// lastTime returns the time of the last event that the event stands for.
func (e Event) lastTime() time.Time {
	if e.LastTime.IsZero() {
		return e.Time
	}
	return e.LastTime
}

// sameFact reports whether two events say the same thing about the same
// object, from the same log source on the same node.
func sameFact(a, b Event) bool {
	return a.Node == b.Node && a.Source == b.Source && a.Kind == b.Kind && a.Object == b.Object && a.Type == b.Type &&
		maps.Equal(a.Fields, b.Fields) && slices.Equal(a.InferredFields, b.InferredFields)
}
