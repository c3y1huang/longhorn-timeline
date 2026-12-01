package event

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestSort(t *testing.T) {
	tests := []struct {
		name   string
		events []Event
		want   []string // file:line, with * for OutOfOrder
	}{
		{
			name:   "across files, the timestamps decide",
			events: []Event{ev("b.log", 2, 40), ev("a.log", 1, 20), ev("b.log", 1, 30), ev("a.log", 2, 35)},
			want:   []string{"a.log:1", "b.log:1", "a.log:2", "b.log:2"},
		},
		{
			name:   "equal times are ordered by file, then line",
			events: []Event{ev("b.log", 1, 10), ev("a.log", 2, 10), ev("a.log", 1, 10)},
			want:   []string{"a.log:1", "a.log:2", "b.log:1"},
		},
		{
			name:   "an earlier timestamp does not move an event before an earlier line of its file",
			events: []Event{ev("manager.log", 11, 800), ev("kernel.log", 5, 850), ev("manager.log", 10, 900)},
			want:   []string{"kernel.log:5", "manager.log:10", "manager.log:11*"},
		},
		{
			name:   "a late timestamp holds back the following events of its file",
			events: []Event{ev("a.log", 4, 120), ev("a.log", 3, 70), ev("b.log", 1, 60), ev("a.log", 2, 50), ev("a.log", 1, 100)},
			want:   []string{"b.log:1", "a.log:1", "a.log:2*", "a.log:3*", "a.log:4"},
		},
		{
			name: "events of one file with no line number are ordered by type",
			events: []Event{
				{File: "volumes.yaml", Time: at(10), Type: TypeState},
				{File: "a.log", Line: 1, Time: at(10)},
				{File: "volumes.yaml", Time: at(10), Type: TypeRobustness},
			},
			want: []string{"a.log:1", "volumes.yaml:0 robustness", "volumes.yaml:0 state"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Sort(tt.events)
			if got := describe(tt.events); !slices.Equal(got, tt.want) {
				t.Errorf("Sort() = %v, want %v", got, tt.want)
			}

			// Sorting again must not change the result.
			Sort(tt.events)
			if got := describe(tt.events); !slices.Equal(got, tt.want) {
				t.Errorf("second Sort() = %v, want %v", got, tt.want)
			}
		})
	}
}

// The JSON field names are read by other tools, so a rename must be deliberate.
func TestEventJSON(t *testing.T) {
	e := Event{
		Time:   at(1500),
		Node:   "node-1",
		Source: SourceManager,
		Kind:   KindVolume,
		Object: "vol-1",
		Type:   TypeRobustness,
		Fields: map[string]string{"from": "healthy", "to": "faulted"},
		File:   "logs/manager.log",
		Line:   7,
		Raw:    "raw line",
	}
	want := `{"time":"2026-11-25T07:00:01.5Z","node":"node-1","source":"manager","kind":"volume",` +
		`"object":"vol-1","type":"robustness","fields":{"from":"healthy","to":"faulted"},` +
		`"file":"logs/manager.log","line":7,"raw":"raw line"}`

	got, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("json.Marshal() =\n%s\nwant\n%s", got, want)
	}
}

func ev(file string, line, ms int) Event {
	return Event{File: file, Line: line, Time: at(ms)}
}

// at returns a fixed time plus ms milliseconds.
func at(ms int) time.Time {
	return time.Date(2026, 11, 25, 7, 0, 0, 0, time.UTC).Add(time.Duration(ms) * time.Millisecond)
}

func describe(events []Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = fmt.Sprintf("%s:%d", e.File, e.Line)
		if e.Type != "" {
			out[i] += " " + string(e.Type)
		}
		if e.OutOfOrder {
			out[i] += "*"
		}
	}
	return out
}
