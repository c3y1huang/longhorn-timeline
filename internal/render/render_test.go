package render

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

// testTimeline is the timeline of vol-1 with the given events.
func testTimeline(events []event.Event) *timeline.Timeline {
	return &timeline.Timeline{
		Volume:     "vol-1",
		DataEngine: "v2",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
			{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-2"},
		},
		LogFiles:     []string{"logs/manager-1.log", "logs/manager-2.log"},
		LinesLeftOut: 7,
		Events:       events,
	}
}

func at(clock string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, "2026-11-25T"+clock+"Z")
	if err != nil {
		panic(err)
	}
	return t
}

func testEvents() []event.Event {
	return []event.Event{
		{
			Time: at("07:25:11.287315024"), Node: "node-2", Source: event.SourceManager,
			Kind: event.KindReplica, Object: "vol-1-r-aaa", Type: event.TypeState,
			Fields: map[string]string{"from": "stopped", "to": "running"},
			File:   "logs/manager-2.log", Line: 498, Raw: `msg="Instance vol-1-r-aaa state is updated from stopped to running"`,
		},
		{
			Time: at("07:25:13.296"), Node: "node-1", Source: event.SourceManager,
			Kind: event.KindVolume, Object: "vol-1", Type: event.TypeState,
			Fields: map[string]string{"to": "attached", "node": "node-1"},
			File:   "logs/manager-1.log", Line: 508, Raw: `reason: 'Attached' volume vol-1 has been attached to node-1`,
		},
		{
			Time: at("07:25:12.5"), Node: "node-1", Source: event.SourceManager,
			Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeRestore,
			Fields: map[string]string{"to": "restarted", "backup": "backup-123", "error": "failed to read block"},
			File:   "logs/manager-1.log", Line: 513, Raw: `msg="Restarted the backup restore after an engine-level error"`,
			OutOfOrder: true,
		},
		{
			Time: at("07:25:18"), Node: "node-1", Source: event.SourceIM,
			Kind: event.KindEngine, Object: "vol-1-e-0", Type: event.TypeState,
			Fields:         map[string]string{"to": "running", "port": "20001"},
			InferredFields: []string{"port"},
			File:           "logs/im-1.log", Line: 7, Raw: `Process vol-1-e-0 is running`,
		},
	}
}

func TestText(t *testing.T) {
	const want = `Volume:     vol-1 (data engine v2)
Objects:    engines: 1, engine frontends: 0, replicas: 1
Log files:  2 (longhorn-manager)
Events:     4 (1 out of order, marked with *)
Left out:   7 (log lines that mention the volume but are not events)

TIME                       NODE    SOURCE   KIND     OBJECT       CHANGE
2026-11-25T07:25:11.287Z   node-2  manager  replica  vol-1-r-aaa  state: stopped -> running
2026-11-25T07:25:13.296Z   node-1  manager  volume   vol-1        state: attached, node=node-1
2026-11-25T07:25:12.500Z*  node-1  manager  engine   vol-1-e-0    restore: restarted, backup=backup-123, error="failed to read block"
2026-11-25T07:25:18.000Z   node-1  im       engine   vol-1-e-0    state: running, port=20001 (inferred)

* The time is earlier than a previous event from the same log file.
`
	var out bytes.Buffer
	if err := Text(&out, testTimeline(testEvents())); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("Text() =\n%s\nwant\n%s", got, want)
	}
}

func TestTextWithoutOutOfOrderEvents(t *testing.T) {
	const want = `Volume:     vol-1 (data engine v2)
Objects:    engines: 1, engine frontends: 0, replicas: 1
Log files:  2 (longhorn-manager)
Events:     1
Left out:   7 (log lines that mention the volume but are not events)

TIME                      NODE    SOURCE   KIND     OBJECT       CHANGE
2026-11-25T07:25:11.287Z  node-2  manager  replica  vol-1-r-aaa  state: stopped -> running
`
	var out bytes.Buffer
	if err := Text(&out, testTimeline(testEvents()[:1])); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("Text() =\n%s\nwant\n%s", got, want)
	}
}

// An old bundle may not say which data engine a volume uses.
func TestTextWithoutEventsAndDataEngine(t *testing.T) {
	const want = `Volume:     vol-1
Objects:    engines: 1, engine frontends: 0, replicas: 1
Log files:  2 (longhorn-manager)
Events:     0
Left out:   7 (log lines that mention the volume but are not events)

TIME  NODE  SOURCE  KIND  OBJECT  CHANGE
`
	tl := testTimeline(nil)
	tl.DataEngine = ""
	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("Text() =\n%s\nwant\n%s", got, want)
	}
}

func TestTextShowsTimeInUTC(t *testing.T) {
	e := testEvents()[0]
	e.Time = e.Time.In(time.FixedZone("UTC+8", 8*60*60))
	var out bytes.Buffer
	if err := Text(&out, testTimeline([]event.Event{e})); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("2026-11-25T07:25:11.287Z ")) {
		t.Errorf("Text() =\n%s\nwant the time 2026-11-25T07:25:11.287Z", out.String())
	}
}

func TestChange(t *testing.T) {
	tests := []struct {
		name   string
		fields map[string]string
		want   string
	}{
		{"new value only", map[string]string{"to": "stopped"}, "state: stopped"},
		{"old and new value", map[string]string{"from": "stopped", "to": "running"}, "state: stopped -> running"},
		{"other fields in alphabetical order", map[string]string{"to": "attached", "node": "node-1", "disk": "disk-1"}, "state: attached, disk=disk-1, node=node-1"},
		{"value with a comma", map[string]string{"to": "restarted", "error": "timeout, retry"}, `state: restarted, error="timeout, retry"`},
		{"no new value", map[string]string{"port": "20001"}, "state: port=20001"},
	}
	for _, tt := range tests {
		got := change(event.Event{Type: event.TypeState, Fields: tt.fields})
		if got != tt.want {
			t.Errorf("%s: change() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestJSON(t *testing.T) {
	events := testEvents()[2:]
	events[0].Raw = `msg="FromBackup:nfs://host/store?backup=b-1&volume=vol-1 <nil>"`

	const want = `{
  "volume": "vol-1",
  "dataEngine": "v2",
  "objects": [
    {
      "kind": "volume",
      "name": "vol-1",
      "node": "node-1"
    },
    {
      "kind": "engine",
      "name": "vol-1-e-0",
      "node": "node-1"
    },
    {
      "kind": "replica",
      "name": "vol-1-r-aaa",
      "node": "node-2"
    }
  ],
  "logFiles": [
    "logs/manager-1.log",
    "logs/manager-2.log"
  ],
  "linesLeftOut": 7,
  "events": [
    {
      "time": "2026-11-25T07:25:12.5Z",
      "node": "node-1",
      "source": "manager",
      "kind": "engine",
      "object": "vol-1-e-0",
      "type": "restore",
      "fields": {
        "backup": "backup-123",
        "error": "failed to read block",
        "to": "restarted"
      },
      "file": "logs/manager-1.log",
      "line": 513,
      "raw": "msg=\"FromBackup:nfs://host/store?backup=b-1&volume=vol-1 <nil>\"",
      "outOfOrder": true
    },
    {
      "time": "2026-11-25T07:25:18Z",
      "node": "node-1",
      "source": "im",
      "kind": "engine",
      "object": "vol-1-e-0",
      "type": "state",
      "fields": {
        "port": "20001",
        "to": "running"
      },
      "inferredFields": [
        "port"
      ],
      "file": "logs/im-1.log",
      "line": 7,
      "raw": "Process vol-1-e-0 is running"
    }
  ]
}
`
	var out bytes.Buffer
	if err := JSON(&out, testTimeline(events)); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("JSON() =\n%s\nwant\n%s", got, want)
	}
}

func TestJSONWithoutEvents(t *testing.T) {
	var out bytes.Buffer
	if err := JSON(&out, testTimeline([]event.Event{})); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, "  \"events\": []\n}\n") {
		t.Errorf("JSON() =\n%s\nwant it to end with an empty list of events", got)
	}
}

// failingWriter fails every write.
type failingWriter struct{}

var errWrite = errors.New("write failed")

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestWriteErrorIsReturned(t *testing.T) {
	if err := Text(failingWriter{}, testTimeline(testEvents())); !errors.Is(err, errWrite) {
		t.Errorf("Text() error = %v, want %v", err, errWrite)
	}
	if err := JSON(failingWriter{}, testTimeline(testEvents())); !errors.Is(err, errWrite) {
		t.Errorf("JSON() error = %v, want %v", err, errWrite)
	}
}
