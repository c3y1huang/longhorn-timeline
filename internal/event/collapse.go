package event

import (
	"slices"
	"strconv"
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
//     inferred fields. A counter field can differ, if it counts up. See
//     below.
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
// # Counter fields
//
// Some lines have a number that counts up, for example "Failed reconnect
// attempt 3/15". The lines of all attempts are one fact: the reconnect
// failed this many times. Such a field is in CounterFields, and a run can
// have events with different values of it. The collapsed event then has
// the value of the first event in Fields, and the value of the last one
// in LastFields.
//
// The value must count up: the number at its start must be higher than
// in the event before. A value that is the same or lower starts a new
// run, because the program started to count again. So does a value that
// does not start with a number.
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
			// The run has its own map, so that the events that Collapse
			// was given do not change.
			if len(e.CounterFields) > 0 {
				run.LastFields = make(map[string]string, len(e.CounterFields))
				for _, field := range e.CounterFields {
					run.LastFields[field] = e.Fields[field]
				}
			}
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

// sameFact reports whether an event says the same thing as a run about the
// same object, from the same log source on the same node. run is the
// first event of the run, with LastFields if the run has more events.
//
// A counter field of the event must count up from the last event of the
// run. See Collapse.
func sameFact(run, e Event) bool {
	if run.Node != e.Node || run.Source != e.Source || run.Kind != e.Kind || run.Object != e.Object || run.Type != e.Type ||
		!slices.Equal(run.InferredFields, e.InferredFields) || !slices.Equal(run.CounterFields, e.CounterFields) ||
		len(run.Fields) != len(e.Fields) {
		return false
	}
	for field, value := range e.Fields {
		before, ok := run.Fields[field]
		if !ok {
			return false
		}
		if !slices.Contains(e.CounterFields, field) {
			if value != before {
				return false
			}
			continue
		}
		if last, ok := run.LastFields[field]; ok {
			before = last
		}
		count, isNumber := leadingNumber(value)
		countBefore, wasNumber := leadingNumber(before)
		if !isNumber || !wasNumber || count <= countBefore {
			return false
		}
	}
	return true
}

// leadingNumber returns the number that a value starts with, for example
// 3 for "3/15". It returns false if the value does not start with a
// number.
func leadingNumber(value string) (int, bool) {
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	number, err := strconv.Atoi(value[:end])
	return number, err == nil
}
