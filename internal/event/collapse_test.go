package event

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// fact is an event of the collapse tests: "I/O failed" on a device of
// node-1 from the kernel log, at the given second.
func fact(second int, object, to string) Event {
	return Event{
		Time:   time.Date(2026, 11, 25, 7, 0, 0, 0, time.UTC).Add(time.Duration(second) * time.Second),
		Node:   "node-1",
		Source: SourceKernel,
		Kind:   KindBlockDevice,
		Object: object,
		Type:   TypeState,
		Fields: map[string]string{"to": to},
		File:   "messages",
		Line:   second,
	}
}

// runs describes the events as "object to line", with "xN until SECOND"
// for a collapsed event. A counter field follows, as "attempt FIRST" or
// "attempt FIRST to LAST".
func runs(events []Event) []string {
	var all []string
	for _, e := range events {
		text := fmt.Sprintf("%s %s line %d", e.Object, e.Fields["to"], e.Line)
		if e.Count != 0 || !e.LastTime.IsZero() {
			text += fmt.Sprintf(" x%d until %d", e.Count, e.LastTime.Minute()*60+e.LastTime.Second())
		}
		if attempt, ok := e.Fields["attempt"]; ok {
			text += " attempt " + attempt
			if last, ok := e.LastFields["attempt"]; ok {
				text += " to " + last
			}
		}
		all = append(all, text)
	}
	return all
}

// attempt is a fact with the counter field "attempt".
func attempt(second int, value string) Event {
	e := fact(second, "nvme1", "reconnect failed")
	e.Fields["attempt"] = value
	e.CounterFields = []string{"attempt"}
	return e
}

func TestCollapse(t *testing.T) {
	onNode := func(e Event, node string) Event { e.Node = node; return e }
	fromSource := func(e Event, source Source) Event { e.Source = source; return e }
	ofType := func(e Event, eventType Type) Event { e.Type = eventType; return e }
	inferred := func(e Event) Event { e.InferredFields = []string{"to"}; return e }

	tests := []struct {
		name   string
		events []Event
		want   []string
	}{
		{
			name:   "the same event three times",
			events: []Event{fact(1, "dm-0", "I/O failed"), fact(2, "dm-0", "I/O failed"), fact(4, "dm-0", "I/O failed")},
			want:   []string{"dm-0 I/O failed line 1 x3 until 4"},
		},
		{
			name:   "an event about another object does not end the run",
			events: []Event{fact(1, "dm-0", "I/O failed"), fact(2, "nvme0n1", "I/O failed"), fact(3, "dm-0", "I/O failed"), fact(4, "nvme0n1", "I/O failed")},
			want:   []string{"dm-0 I/O failed line 1 x2 until 3", "nvme0n1 I/O failed line 2 x2 until 4"},
		},
		{
			name:   "another event about the object ends the run",
			events: []Event{fact(1, "dm-0", "I/O failed"), fact(2, "dm-0", "I/O failed"), fact(3, "dm-0", "removing"), fact(4, "dm-0", "I/O failed")},
			want:   []string{"dm-0 I/O failed line 1 x2 until 2", "dm-0 removing line 3", "dm-0 I/O failed line 4"},
		},
		{
			name:   "two events that take turns are never collapsed",
			events: []Event{fact(1, "dm-0", "suspending"), fact(2, "dm-0", "resuming"), fact(3, "dm-0", "suspending"), fact(4, "dm-0", "resuming")},
			want:   []string{"dm-0 suspending line 1", "dm-0 resuming line 2", "dm-0 suspending line 3", "dm-0 resuming line 4"},
		},
		{
			// The gap is five seconds in this test. It counts from the
			// event before, and not from the first event of the run.
			name:   "a long time between two events ends the run",
			events: []Event{fact(1, "dm-0", "I/O failed"), fact(6, "dm-0", "I/O failed"), fact(11, "dm-0", "I/O failed"), fact(17, "dm-0", "I/O failed"), fact(18, "dm-0", "I/O failed")},
			want:   []string{"dm-0 I/O failed line 1 x3 until 11", "dm-0 I/O failed line 17 x2 until 18"},
		},
		{
			name:   "the same event on another node is not the same fact, and ends the run",
			events: []Event{fact(1, "dm-0", "I/O failed"), onNode(fact(2, "dm-0", "I/O failed"), "node-2"), fact(3, "dm-0", "I/O failed")},
			want:   []string{"dm-0 I/O failed line 1", "dm-0 I/O failed line 2", "dm-0 I/O failed line 3"},
		},
		{
			name:   "the same event from another log source is not the same fact",
			events: []Event{fact(1, "dm-0", "I/O failed"), fromSource(fact(2, "dm-0", "I/O failed"), SourceIM)},
			want:   []string{"dm-0 I/O failed line 1", "dm-0 I/O failed line 2"},
		},
		{
			name:   "another type or other inferred fields are not the same fact",
			events: []Event{fact(1, "dm-0", "I/O failed"), ofType(fact(2, "dm-0", "I/O failed"), TypeMode), inferred(fact(3, "dm-0", "I/O failed")), inferred(fact(4, "dm-0", "I/O failed"))},
			want:   []string{"dm-0 I/O failed line 1", "dm-0 I/O failed line 2", "dm-0 I/O failed line 3 x2 until 4"},
		},
		{
			// An event from the YAML is not a change of the object.
			name: "an event from the YAML does not end the run, and is not part of one",
			events: []Event{
				fact(1, "dm-0", "I/O failed"),
				fromSource(fact(2, "dm-0", "attached"), SourceYAML), fromSource(fact(2, "dm-0", "attached"), SourceYAML),
				fact(3, "dm-0", "I/O failed"),
			},
			want: []string{"dm-0 I/O failed line 1 x2 until 3", "dm-0 attached line 2", "dm-0 attached line 2"},
		},
		{
			name:   "a counter field that counts up does not end the run",
			events: []Event{attempt(1, "1/15"), attempt(2, "2/15"), attempt(3, "10/15")},
			want:   []string{"nvme1 reconnect failed line 1 x3 until 3 attempt 1/15 to 10/15"},
		},
		{
			// The program started to count again.
			name:   "a counter field that is the same or lower starts a new run",
			events: []Event{attempt(1, "14/15"), attempt(2, "15/15"), attempt(3, "1/15"), attempt(4, "1/15"), attempt(5, "2/15")},
			want: []string{
				"nvme1 reconnect failed line 1 x2 until 2 attempt 14/15 to 15/15",
				"nvme1 reconnect failed line 3 attempt 1/15",
				"nvme1 reconnect failed line 4 x2 until 5 attempt 1/15 to 2/15",
			},
		},
		{
			name:   "a counter field that does not start with a number starts a new run",
			events: []Event{attempt(1, "first"), attempt(2, "second")},
			want:   []string{"nvme1 reconnect failed line 1 attempt first", "nvme1 reconnect failed line 2 attempt second"},
		},
		{
			// Only a field in CounterFields can differ.
			name: "the same field that is not a counter field ends the run",
			events: []Event{
				func() Event { e := attempt(1, "1/15"); e.CounterFields = nil; return e }(),
				func() Event { e := attempt(2, "2/15"); e.CounterFields = nil; return e }(),
			},
			want: []string{"nvme1 reconnect failed line 1 attempt 1/15", "nvme1 reconnect failed line 2 attempt 2/15"},
		},
		{
			name:   "no events",
			events: nil,
			want:   nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := runs(tt.events)
			got := Collapse(tt.events, 5*time.Second)
			if !slices.Equal(runs(got), tt.want) {
				t.Errorf("Collapse() =\n%v\nwant\n%v", runs(got), tt.want)
			}
			if !slices.Equal(runs(tt.events), before) {
				t.Errorf("Collapse() changed the events that it was given:\n%v\nwere\n%v", runs(tt.events), before)
			}
		})
	}
}

// The collapsed event is the first event of the run, with the place of
// its line in the log.
func TestCollapseKeepsTheFirstEvent(t *testing.T) {
	first, second := fact(1, "dm-0", "I/O failed"), fact(2, "dm-0", "I/O failed")
	first.Raw, second.Raw = "first line", "second line"
	first.OutOfOrder = true

	got := Collapse([]Event{first, second}, time.Minute)
	if len(got) != 1 {
		t.Fatalf("Collapse() = %v, want one event", runs(got))
	}
	e := got[0]
	if !e.Time.Equal(first.Time) || e.File != "messages" || e.Line != 1 || e.Raw != "first line" || !e.OutOfOrder {
		t.Errorf("event = %+v, want the time, file, line, raw text, and OutOfOrder of the first event", e)
	}
	if e.Count != 2 || !e.LastTime.Equal(second.Time) {
		t.Errorf("event has the count %d and the last time %s, want 2 and %s", e.Count, e.LastTime, second.Time)
	}
}

// An event that is out of order has an earlier time than the event before
// it. The run then keeps the later time as its last time.
func TestCollapseOutOfOrderEvent(t *testing.T) {
	got := Collapse([]Event{fact(5, "dm-0", "I/O failed"), fact(3, "dm-0", "I/O failed")}, time.Minute)
	want := []string{"dm-0 I/O failed line 5 x2 until 5"}
	if !slices.Equal(runs(got), want) {
		t.Errorf("Collapse() = %v, want %v", runs(got), want)
	}
}
