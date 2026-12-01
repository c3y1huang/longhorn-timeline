package timeline

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// work is an event of the instance-manager log about a restore of the
// engine vol-1-e-0, at the given time after 07:00:00.
func work(after time.Duration, to string) event.Event {
	return event.Event{
		Time:   time.Date(2026, 11, 25, 7, 0, 0, 0, time.UTC).Add(after),
		Source: event.SourceIM, Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeRestore,
		Fields: map[string]string{"to": to},
	}
}

func TestAddDurations(t *testing.T) {
	ofType := func(e event.Event, eventType event.Type) event.Event { e.Type = eventType; return e }
	ofObject := func(e event.Event, object string) event.Event { e.Object = object; return e }
	fromManager := func(e event.Event) event.Event { e.Source = event.SourceManager; return e }

	tests := []struct {
		name   string
		events []event.Event
		want   []string // the value of "to" and the duration of each event
	}{
		{
			name:   "a minute or longer is in whole seconds",
			events: []event.Event{work(0, "started"), work(8*time.Minute+40*time.Second+400*time.Millisecond, "completed")},
			want:   []string{"started", "completed 8m40s"},
		},
		{
			name:   "less than a minute is in milliseconds",
			events: []event.Event{work(0, "started"), work(2345678*time.Microsecond, "failed"), work(3*time.Second, "started"), work(3153*time.Millisecond, "cancelled")},
			want:   []string{"started", "failed 2.346s", "started", "cancelled 153ms"},
		},
		{
			name:   "an error is not the end",
			events: []event.Event{work(0, "started"), work(5*time.Second, "error"), work(6*time.Second, "failed")},
			want:   []string{"started", "error", "failed 6s"},
		},
		{
			name:   "the end uses the start up",
			events: []event.Event{work(0, "started"), work(time.Second, "failed"), work(2*time.Second, "removed"), work(3*time.Second, "failed")},
			want:   []string{"started", "failed 1s", "removed", "failed"},
		},
		{
			name:   "an end with no start",
			events: []event.Event{work(0, "failed"), work(time.Second, "error"), work(2*time.Second, "completed")},
			want:   []string{"failed", "error", "completed"},
		},
		{
			name:   "a second start is the new start",
			events: []event.Event{work(0, "started"), work(10*time.Second, "started"), work(12*time.Second, "completed")},
			want:   []string{"started", "started", "completed 2s"},
		},
		{
			name: "each object and each type has its own start",
			events: []event.Event{
				work(0, "started"),
				ofObject(work(time.Second, "started"), "vol-1-r-aaa"),
				ofType(work(2*time.Second, "started"), event.TypeExpansion),
				ofType(work(3*time.Second, "completed"), event.TypeExpansion),
				ofObject(work(5*time.Second, "completed"), "vol-1-r-aaa"),
				work(9*time.Second, "completed"),
			},
			want: []string{"started", "started", "started", "completed 1s", "completed 4s", "completed 9s"},
		},
		{
			name: "only the four types, and only the instance-manager logs",
			events: []event.Event{
				ofType(work(0, "started"), event.TypeLifecycle), ofType(work(time.Second, "completed"), event.TypeLifecycle),
				fromManager(work(2*time.Second, "started")), work(3*time.Second, "failed"),
				work(4*time.Second, "started"), fromManager(work(5*time.Second, "restarted")), work(6*time.Second, "failed"),
			},
			want: []string{"started", "completed", "started", "failed", "started", "restarted", "failed 2s"},
		},
		{
			name:   "an end before its start",
			events: []event.Event{work(5*time.Second, "started"), work(4*time.Second, "failed")},
			want:   []string{"started", "failed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addDurations(tt.events)
			var got []string
			for _, e := range tt.events {
				text := e.Fields["to"]
				if duration, ok := e.Fields["duration"]; ok {
					text += " " + duration
					if !slices.Contains(e.InferredFields, "duration") {
						t.Errorf("%s: the duration is not in InferredFields %v", text, e.InferredFields)
					}
				}
				got = append(got, text)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("addDurations() gives\n%v\nwant\n%v", got, tt.want)
			}
		})
	}
}

// The duration is one more inferred field, in alphabetical order with the
// ones that the event has.
func TestAddDurationsKeepsInferredFields(t *testing.T) {
	end := work(time.Second, "completed")
	end.InferredFields = []string{"backup", "mode"}
	events := []event.Event{work(0, "started"), end}

	addDurations(events)
	if got, want := fmt.Sprint(events[1].InferredFields), "[backup duration mode]"; got != want {
		t.Errorf("InferredFields = %s, want %s", got, want)
	}
	if len(end.InferredFields) != 2 {
		t.Errorf("addDurations() changed the list of the event that it was given: %v", end.InferredFields)
	}
}
