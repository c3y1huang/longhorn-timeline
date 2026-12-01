package render

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

// testTimeline is the timeline of vol-1 with the given events.
func testTimeline(events []event.Event) *timeline.Timeline {
	notLinked, fromOtherPrograms := 5, 6
	return &timeline.Timeline{
		Volume:     "vol-1",
		DataEngine: "v2",
		Objects: []resolve.Object{
			{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
			{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
			{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-2"},
		},
		DeviceMapperDevices: []timeline.DeviceMapperDevice{},
		LogSources: []timeline.LogSource{
			{
				Logs: source.Logs{Source: event.SourceManager, Files: []source.LogFile{
					{Path: "logs/manager-1.log", Node: "node-1", LastTime: at("07:33:59.737")},
					{Path: "logs/manager-2.log", Node: "node-2", LastTime: at("07:33:45.765")},
				}},
				Events:       3,
				LinesLeftOut: 7,
			},
			{
				Logs: source.Logs{Source: event.SourceKernel, Files: []source.LogFile{
					{Path: "nodes/node-1.zip/node-1/logs/messages-20250608.xz", Node: "node-1", Skip: "compressed"},
					{Path: "nodes/node-1.zip/node-1/logs/messages", Node: "node-1", LastTime: at("07:34:08.549")},
				}},
				Events:                 0,
				LinesLeftOut:           2,
				LinesNotLinked:         &notLinked,
				LinesFromOtherPrograms: &fromOtherPrograms,
			},
		},
		ShownSources:    []event.Source{event.SourceManager, event.SourceKernel},
		NodesWithoutLog: []timeline.NodeWithoutLog{},
		LateLogs:        []timeline.LateLog{},
		KernelDropped:   []timeline.KernelDropped{},
		Events:          events,
	}
}

// summary is the part of the text between the first lines and the events,
// for the timeline that testTimeline returns.
const summary = `
LOG SOURCE  FILES  SKIPPED  EVENTS  LEFT OUT  NOT LINKED  OTHER PROGRAMS  LOGS END
manager     2      0        3       7         -           -               2026-11-25T07:33:45.765Z to 2026-11-25T07:33:59.737Z
kernel      2      1        0       2         5           6               2026-11-25T07:34:08.549Z

LEFT OUT        manager, im, spdk: log lines that mention the volume but are not events
                kernel: lines about a device of the volume that are not events
NOT LINKED      kernel lines about a device problem or a filesystem; the tool does not
                know the volume
OTHER PROGRAMS  system log lines from other programs that mention the volume; the
                tool reads only kernel lines. Often etcd and kubelet messages.
LOGS END        time of the last line that the tool read, from the node whose log
                ends first to the node whose log ends last. After that time a log
                says nothing: the program wrote no line, or the log was cut off.
`

// The log of a node ends with its newest file: an old file of the same
// node ends earlier, and does not count. A file with no known node counts
// as a node of its own. A file that was not read has no time.
func TestLogsEnd(t *testing.T) {
	tests := []struct {
		name  string
		files []source.LogFile
		want  string
	}{
		{"no files", nil, "-"},
		{"no file was read", []source.LogFile{{Path: "a.xz", Node: "node-1", Skip: "compressed"}}, "-"},
		{"one node", []source.LogFile{{Path: "a", Node: "node-1", LastTime: at("07:34:08.549")}}, "2026-11-25T07:34:08.549Z"},
		{
			"old file of the same node",
			[]source.LogFile{
				{Path: "a.1", Node: "node-1", LastTime: at("03:00:00")},
				{Path: "a", Node: "node-1", LastTime: at("07:34:08.549")},
			},
			"2026-11-25T07:34:08.549Z",
		},
		{
			"two nodes",
			[]source.LogFile{
				{Path: "a", Node: "node-1", LastTime: at("07:34:08.549")},
				{Path: "b", Node: "node-2", LastTime: at("07:33:45.765")},
			},
			"2026-11-25T07:33:45.765Z to 2026-11-25T07:34:08.549Z",
		},
		{
			"two files with no known node",
			[]source.LogFile{
				{Path: "pod-1.log", LastTime: at("07:30:00")},
				{Path: "pod-2.log", LastTime: at("07:31:00")},
			},
			"2026-11-25T07:30:00.000Z to 2026-11-25T07:31:00.000Z",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logsEnd(tt.files); got != tt.want {
				t.Errorf("logsEnd() = %q, want %q", got, tt.want)
			}
		})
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
	const want = `Volume:   vol-1 (data engine v2)
Objects:  engines: 1, engine frontends: 0, replicas: 1
Events:   4 (1 out of order, marked with *)
` + summary + `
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

// The kernel events are hidden. The text says how many there are, and the
// log source table does not change.
func TestTextWithHiddenSource(t *testing.T) {
	const want = `Volume:   vol-1 (data engine v2)
Objects:  engines: 1, engine frontends: 0, replicas: 1
Events:   1
Hidden:   0 kernel events
` + summary + `
TIME                      NODE    SOURCE   KIND     OBJECT       CHANGE
2026-11-25T07:25:11.287Z  node-2  manager  replica  vol-1-r-aaa  state: stopped -> running
`
	tl := testTimeline(testEvents()[:1])
	tl.ShownSources = []event.Source{event.SourceManager}

	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("Text() =\n%s\nwant\n%s", got, want)
	}
}

func TestTextWithoutOutOfOrderEvents(t *testing.T) {
	const want = `Volume:   vol-1 (data engine v2)
Objects:  engines: 1, engine frontends: 0, replicas: 1
Events:   1
` + summary + `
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
	const want = `Volume:   vol-1
Objects:  engines: 1, engine frontends: 0, replicas: 1
Events:   0
` + summary + `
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

// A volume that is not in the YAML has a warning before the first line.
// The text does not give a data engine or object counts, because the
// tool does not know them.
func TestTextVolumeNotInYAML(t *testing.T) {
	const want = `Warning:  the volume is not in the YAML of the bundle. Its objects are found by their names.
          Run "longhorn-timeline list" for the volumes that the YAML has.
Volume:   vol-1 (data engine unknown, volume not in YAML)
Objects:  unknown, volume not in YAML
Events:   0
` + summary + `
TIME  NODE  SOURCE  KIND  OBJECT  CHANGE
`
	tl := testTimeline(nil)
	tl.DataEngine, tl.VolumeNotInYAML = "", true
	tl.Objects = []resolve.Object{{Kind: event.KindVolume, Name: "vol-1", NameOnly: true}}
	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("Text() =\n%s\nwant\n%s", got, want)
	}

	// JSON has the fact, and no data engine.
	out.Reset()
	if err := JSON(&out, tl); err != nil {
		t.Fatal(err)
	}
	const wantJSON = `{
  "volume": "vol-1",
  "volumeNotInYAML": true,
  "objects": [
    {
      "kind": "volume",
      "name": "vol-1",
      "node": "",
      "nameOnly": true
    }
  ],
`
	if got := out.String(); !strings.HasPrefix(got, wantJSON) {
		t.Errorf("JSON() =\n%s\nwant it to start with\n%s", got, wantJSON)
	}
}

// testDevices is a device-mapper device of vol-1 that was removed and
// created again.
func testDevices() []timeline.DeviceMapperDevice {
	const file = "nodes/node-1.zip/node-1/logs/instance-manager-v2.log"
	return []timeline.DeviceMapperDevice{
		{
			Node: "node-1", Device: "dm-1", Name: "vol-1",
			Start: timeline.LogPosition{
				Time: at("07:25:17.562909383"), File: file, Line: 209, Controller: "nvme1", Namespace: "nvme1n1",
				SubsystemCheck: &timeline.SubsystemCheck{Result: timeline.SubsystemAgrees, KernelSubsystem: "nvme1"},
			},
			End: &timeline.LogPosition{Time: at("07:33:57.89181728"), File: file, Line: 292, Reason: timeline.EndRemoving},
		},
		{
			// A device on a ublk device has no check.
			Node: "node-1", Device: "dm-1", Name: "vol-1",
			Start: timeline.LogPosition{Time: at("07:34:03.559704159"), File: file, Line: 318},
		},
	}
}

// The device-mapper devices of the volume are between the objects and the
// events, also when the kernel events are hidden. A device with no end has
// no "to". A device with an end says why it ended. A device where the
// check of the subsystem agrees, and a device with no check, have nothing
// more after the times.
func TestTextDeviceMapperDevices(t *testing.T) {
	const want = `Volume:   vol-1 (data engine v2)
Objects:  engines: 1, engine frontends: 0, replicas: 1
Devices:  dm-1 on node-1, from 2026-11-25T07:25:17.562Z to 2026-11-25T07:33:57.891Z (removing)
          dm-1 on node-1, from 2026-11-25T07:34:03.559Z
Events:   0
Hidden:   0 kernel events
` + summary
	tl := testTimeline(nil)
	tl.DeviceMapperDevices = testDevices()
	tl.ShownSources = []event.Source{event.SourceManager}

	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, want) {
		t.Errorf("Text() =\n%s\nwant it to start with\n%s", got, want)
	}
}

// A device that the tool could not check ends with the reason. A device
// where the two logs disagree has a warning after the device lines. A
// device that ended in a boot of the node says so.
func TestTextSubsystemCheck(t *testing.T) {
	const want = `Volume:   vol-1 (data engine v2)
Objects:  engines: 1, engine frontends: 0, replicas: 1
Devices:  dm-0 on node-1, from 2026-11-25T07:25:17.562Z to 2026-11-25T07:33:57.891Z (node booted)
          dm-0 on node-1, from 2026-11-25T07:34:03.559Z
          dm-3 on node-2, from 2026-11-25T07:40:00.000Z (subsystem not checked: no kernel log of the node)
Warning:  the kernel log and the instance-manager log disagree about nvme2 on node-1: the tool
          inferred the subsystem nvme1, and the instance-manager log names nvme2n1. Block device
          events of this volume may be linked to the wrong volume, or not linked.
Events:   0
` + summary
	tl := testTimeline(nil)
	tl.DeviceMapperDevices = []timeline.DeviceMapperDevice{
		{
			Node: "node-1", Device: "dm-0", Name: "vol-1",
			Start: timeline.LogPosition{
				Time: at("07:25:17.562909383"), Controller: "nvme1", Namespace: "nvme1n1",
				SubsystemCheck: &timeline.SubsystemCheck{Result: timeline.SubsystemAgrees, KernelSubsystem: "nvme1"},
			},
			End: &timeline.LogPosition{Time: at("07:33:57.89181728"), Reason: timeline.EndBoot},
		},
		{
			Node: "node-1", Device: "dm-0", Name: "vol-1",
			Start: timeline.LogPosition{
				Time: at("07:34:03.559704159"), Controller: "nvme2", Namespace: "nvme2n1",
				SubsystemCheck: &timeline.SubsystemCheck{Result: timeline.SubsystemDiffers, KernelSubsystem: "nvme1"},
			},
		},
		{
			Node: "node-2", Device: "dm-3", Name: "vol-1",
			Start: timeline.LogPosition{
				Time: at("07:40:00"), Controller: "nvme0", Namespace: "nvme0n1",
				SubsystemCheck: &timeline.SubsystemCheck{Result: timeline.SubsystemNotChecked, Reason: "no kernel log of the node"},
			},
		},
	}

	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, want) {
		t.Errorf("Text() =\n%s\nwant it to start with\n%s", got, want)
	}

	// JSON has the reason, and the subsystem that the tool inferred.
	out.Reset()
	if err := JSON(&out, tl); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\"subsystemCheck\": {\n          \"result\": \"differs\",\n          \"kernelSubsystem\": \"nvme1\"\n        }",
		"\"subsystemCheck\": {\n          \"result\": \"not checked\",\n          \"reason\": \"no kernel log of the node\"\n        }",
	} {
		if got := out.String(); !strings.Contains(got, want) {
			t.Errorf("JSON() =\n%s\nwant it to have\n%s", got, want)
		}
	}
}

// The nodes where the tool did not read a log are named between the notes
// and the events, with the log sources that they lack. A source whose
// files the tool skips has the reasons.
func TestTextNodesWithoutLog(t *testing.T) {
	const want = `                says nothing: the program wrote no line, or the log was cut off.

No log:   node-2 (kernel: compressed and time format not supported)
          node-3 (manager, kernel, im v1, im v2, spdk)

TIME  NODE  SOURCE  KIND  OBJECT  CHANGE
`
	tl := testTimeline(nil)
	tl.NodesWithoutLog = []timeline.NodeWithoutLog{
		{Node: "node-2", Missing: []timeline.MissingLog{
			{Source: event.SourceKernel, Reasons: []string{"compressed", "time format not supported"}},
		}},
		{Node: "node-3", Missing: []timeline.MissingLog{
			{Source: event.SourceManager},
			{Source: event.SourceKernel},
			{Source: event.SourceIM, DataEngine: "v1"},
			{Source: event.SourceIM, DataEngine: "v2"},
			{Source: event.SourceSPDK},
		}},
	}
	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, want) {
		t.Errorf("Text() =\n%s\nwant it to end with\n%s", got, want)
	}
}

// withoutKernelLog is a node that lacks only its system log.
func withoutKernelLog(node string) []timeline.NodeWithoutLog {
	return []timeline.NodeWithoutLog{{Node: node, Missing: []timeline.MissingLog{{Source: event.SourceKernel}}}}
}

// The YAML is a row of the source table, with a dash for the numbers that
// only a log has. An event from the YAML says that it is not a change at
// its time.
func TestTextYAMLSource(t *testing.T) {
	tl := testTimeline([]event.Event{{
		Time: at("07:33:32"), Source: event.SourceYAML, Kind: event.KindVolume, Object: "vol-1",
		Type: event.TypeRobustness, Fields: map[string]string{"to": "faulted"},
	}})
	tl.LogSources = append(tl.LogSources, timeline.LogSource{
		Logs:   source.Logs{Source: event.SourceYAML, Files: []source.LogFile{{Path: "yamls/volumes.yaml"}}},
		Events: 1,
	})
	tl.ShownSources = append(tl.ShownSources, event.SourceYAML)

	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nkernel      2      1        0       2         5           6               2026-11-25T07:34:08.549Z\n" +
			"yaml        1      0        1       -         -           -               -\n",
		"\n2026-11-25T07:33:32.000Z        yaml    volume  vol-1   robustness: faulted (in the YAML, read at or shortly after this time)\n",
	} {
		if got := out.String(); !strings.Contains(got, want) {
			t.Errorf("Text() =\n%s\nwant it to have\n%s", got, want)
		}
	}
}

// The logs that start after the first event of the volume are named after
// the nodes without a log, with a note.
func TestTextLateLogs(t *testing.T) {
	const want = `
No log:   node-3 (kernel)

Late log:  node-2  manager  from 2026-11-25T07:30:00.000Z
           node-2  im v2    from 2026-11-25T07:31:00.000Z

           The log starts after the first event of the volume. The timeline has
           no events of this log from before that time, whatever happened then.

TIME  NODE  SOURCE  KIND  OBJECT  CHANGE
`
	tl := testTimeline(nil)
	tl.NodesWithoutLog = withoutKernelLog("node-3")
	tl.LateLogs = []timeline.LateLog{
		{Node: "node-2", Source: event.SourceManager, FirstTime: at("07:30:00")},
		{Node: "node-2", Source: event.SourceIM, DataEngine: "v2", FirstTime: at("07:31:00")},
	}
	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, want) {
		t.Errorf("Text() =\n%s\nwant it to end with\n%s", got, want)
	}
}

// The text has one "Kernel dropped" line for each node and each kind of
// line, with the sum of the counts. The lines come after the nodes without
// a log, also when the kernel events are hidden. The reports about
// ext4 mount lines and about ext4 unmount lines are one kind of line.
func TestTextKernelDropped(t *testing.T) {
	const want = `
No log:   node-3 (kernel)

Kernel dropped:  node-1  I/O error lines               252  reported 2026-11-25T07:40:05.000Z to 2026-11-25T07:49:55.500Z
                 node-1  I/O requeued or failed lines  7    reported 2026-11-25T07:40:05.100Z
                 node-1  ext4 mount or unmount lines   5    reported 2026-11-25T07:41:00.000Z to 2026-11-25T07:42:00.000Z
                 node-2  I/O error lines               1    reported 2026-11-25T09:15:00.000Z

                 The kernel limits how many lines of one kind it writes in a short time,
                 and drops the rest. The number is for the whole node: the dropped lines
                 can be about another volume, or about a disk or a filesystem that
                 Longhorn does not use. The kernel dropped the lines before the reported
                 time. The real number can be higher.

                 "I/O requeued or failed" stands for the events "I/O requeued" and
                 "I/O failed". "ext4 message" lines are all ext4 lines that are not
                 errors or warnings; the events "mounted", "unmounting", "re-mounted",
                 and "read-only" are among them. The kernel can report a dropped ext4
                 mount or unmount line as "ext4 mount or unmount" or as "ext4 message".

TIME  NODE  SOURCE  KIND  OBJECT  CHANGE
`
	tl := testTimeline(nil)
	tl.ShownSources = []event.Source{event.SourceManager}
	tl.NodesWithoutLog = withoutKernelLog("node-3")
	tl.KernelDropped = []timeline.KernelDropped{
		{Time: at("07:40:05"), Node: "node-1", Name: "blk_print_req_error", Lines: "I/O error", Count: 12},
		{Time: at("07:40:05.1"), Node: "node-1", Name: "nvme_ns_head_submit_bio", Lines: "I/O requeued or failed", Count: 7},
		{Time: at("07:41:00"), Node: "node-1", Name: "EXT4-fs mount", Lines: "ext4 mount or unmount", Count: 2},
		{Time: at("07:42:00"), Node: "node-1", Name: "EXT4-fs unmount", Lines: "ext4 mount or unmount", Count: 3},
		{Time: at("07:49:55.5"), Node: "node-1", Name: "blk_print_req_error", Lines: "I/O error", Count: 240},
		{Time: at("09:15:00"), Node: "node-2", Name: "blk_print_req_error", Lines: "I/O error", Count: 1},
	}
	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, want) {
		t.Errorf("Text() =\n%s\nwant it to end with\n%s", got, want)
	}
}

// A node event is a row of the events table like any other. Its object is
// the node.
func TestTextNodeEvent(t *testing.T) {
	const want = `
TIME                      NODE    SOURCE  KIND  OBJECT  CHANGE
2026-11-25T07:10:00.000Z  node-1  kernel  node  node-1  state: booted
2026-11-25T07:10:11.500Z  node-1  im      node  node-1  state: instance-manager started, dataEngine=v2
`
	tl := testTimeline([]event.Event{
		{
			Time: at("07:10:00"), Node: "node-1", Source: event.SourceKernel, Kind: event.KindNode, Object: "node-1",
			Type: event.TypeState, Fields: map[string]string{"to": timeline.NodeBooted},
		},
		{
			Time: at("07:10:11.5"), Node: "node-1", Source: event.SourceIM, Kind: event.KindNode, Object: "node-1",
			Type: event.TypeState, Fields: map[string]string{"to": timeline.NodeInstanceManagerStarted, "dataEngine": "v2"},
		},
	})
	var out bytes.Buffer
	if err := Text(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, want) {
		t.Errorf("Text() =\n%s\nwant it to end with\n%s", got, want)
	}
}

// An event that stands for a run of equal events says how many log lines
// it stands for, and when the last one was. The "Events" line then has
// both numbers: the rows of the table, and the log lines.
func TestTextCollapsedEvent(t *testing.T) {
	events := testEvents()[:2]
	events[1].Count, events[1].LastTime = 7, at("07:35:05.555")

	var out bytes.Buffer
	if err := Text(&out, testTimeline(events)); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"\nEvents:   2 (from 8 log lines)\n",
		change(events[1]) + " (7 times until 2026-11-25T07:35:05.555Z)\n",
		change(events[0]) + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Text() =\n%s\nwant it to have\n%s", got, want)
		}
	}

	// A run whose lines have the same time as the text shows it has
	// no "until". A counter field has its first and its last value.
	counted := event.Event{
		Time: at("07:40:00.0001"), Node: "node-1", Source: event.SourceKernel, Kind: event.KindNVMe, Object: "nvme1",
		Type: event.TypeState, Fields: map[string]string{"to": "reconnect failed", "attempt": "1/15"},
		CounterFields: []string{"attempt"}, LastFields: map[string]string{"attempt": "15/15"},
		Count: 15, LastTime: at("07:40:00.0009"),
	}
	out.Reset()
	if err := Text(&out, testTimeline([]event.Event{counted})); err != nil {
		t.Fatal(err)
	}
	if want := "  state: reconnect failed, attempt=1/15 to 15/15 (15 times)\n"; !strings.HasSuffix(out.String(), want) {
		t.Errorf("Text() =\n%s\nwant it to end with\n%s", out.String(), want)
	}

	// JSON has the count and the last time of that event only. The log
	// files have a last time of their own.
	out.Reset()
	if err := JSON(&out, testTimeline(events)); err != nil {
		t.Fatal(err)
	}
	got = out.String()
	if want := "\"count\": 7,\n      \"lastTime\": \"2026-11-25T07:35:05.555Z\"\n"; !strings.Contains(got, want) {
		t.Errorf("JSON() =\n%s\nwant it to have\n%s", got, want)
	}
	_, eventsJSON, _ := strings.Cut(got, `"events": [`)
	if n := strings.Count(eventsJSON, `"lastTime"`) + strings.Count(eventsJSON, `"count"`); n != 2 {
		t.Errorf("JSON() =\n%s\nwant \"count\" and \"lastTime\" for one event only", got)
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
		{
			"long value",
			map[string]string{"to": "error", "error": "failed to read " + strings.Repeat("a", 70) + strings.Repeat("b", 100) + strings.Repeat("c", 61) + ": no such file or directory"},
			`state: error, error="failed to read ` + strings.Repeat("a", 65) + ` [113 characters left out] ` + strings.Repeat("c", 53) + `: no such file or directory"`,
		},
	}
	for _, tt := range tests {
		got := change(event.Event{Type: event.TypeState, Fields: tt.fields})
		if got != tt.want {
			t.Errorf("%s: change() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A value is shortened from 200 characters on. The count is in characters,
// and not in bytes.
func TestShorten(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"short value", "no such file or directory", "no such file or directory"},
		{"one character under the limit", strings.Repeat("a", 199), strings.Repeat("a", 199)},
		{"at the limit", strings.Repeat("a", 100) + strings.Repeat("b", 100), strings.Repeat("a", 80) + " [40 characters left out] " + strings.Repeat("b", 80)},
		{"characters of more than one byte", strings.Repeat("é", 100) + strings.Repeat("ü", 100), strings.Repeat("é", 80) + " [40 characters left out] " + strings.Repeat("ü", 80)},
	}
	for _, tt := range tests {
		if got := shorten(tt.value); got != tt.want {
			t.Errorf("%s: shorten() = %q, want %q", tt.name, got, tt.want)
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
  "deviceMapperDevices": [],
  "logSources": [
    {
      "source": "manager",
      "files": [
        {
          "path": "logs/manager-1.log",
          "node": "node-1",
          "lastTime": "2026-11-25T07:33:59.737Z"
        },
        {
          "path": "logs/manager-2.log",
          "node": "node-2",
          "lastTime": "2026-11-25T07:33:45.765Z"
        }
      ],
      "events": 3,
      "linesLeftOut": 7
    },
    {
      "source": "kernel",
      "files": [
        {
          "path": "nodes/node-1.zip/node-1/logs/messages-20250608.xz",
          "node": "node-1",
          "skip": "compressed"
        },
        {
          "path": "nodes/node-1.zip/node-1/logs/messages",
          "node": "node-1",
          "lastTime": "2026-11-25T07:34:08.549Z"
        }
      ],
      "events": 0,
      "linesLeftOut": 2,
      "linesNotLinked": 5,
      "linesFromOtherPrograms": 6
    }
  ],
  "shownSources": [
    "manager",
    "kernel"
  ],
  "nodesWithoutLog": [],
  "lateLogs": [],
  "kernelDropped": [],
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

// JSON has every record of the lines that the kernel dropped, and not the
// sums that the text has.
func TestJSONKernelDropped(t *testing.T) {
	tl := testTimeline([]event.Event{})
	tl.KernelDropped = []timeline.KernelDropped{{
		Time: at("07:40:05"), Node: "node-1", Name: "blk_print_req_error", Lines: "I/O error", Count: 12,
		File: "nodes/node-1.zip/node-1/logs/messages", Line: 2700,
		Raw: "2026-11-25T07:40:05+00:00 node-1 kernel: blk_print_req_error: 12 callbacks suppressed",
	}}

	const want = `  "nodesWithoutLog": [],
  "lateLogs": [],
  "kernelDropped": [
    {
      "time": "2026-11-25T07:40:05Z",
      "node": "node-1",
      "name": "blk_print_req_error",
      "lines": "I/O error",
      "count": 12,
      "file": "nodes/node-1.zip/node-1/logs/messages",
      "line": 2700,
      "raw": "2026-11-25T07:40:05+00:00 node-1 kernel: blk_print_req_error: 12 callbacks suppressed"
    }
  ],
  "events": []
}
`
	var out bytes.Buffer
	if err := JSON(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, want) {
		t.Errorf("JSON() =\n%s\nwant it to end with\n%s", got, want)
	}
}

// JSON has the two log lines of each device-mapper device. A device with
// no end has no "end". The line that removes a device does not name a
// controller or a namespace. A device on a ublk device has no controller,
// no namespace, and no check of the subsystem.
func TestJSONDeviceMapperDevices(t *testing.T) {
	tl := testTimeline([]event.Event{})
	tl.DeviceMapperDevices = testDevices()

	const want = `
  "deviceMapperDevices": [
    {
      "node": "node-1",
      "device": "dm-1",
      "name": "vol-1",
      "start": {
        "time": "2026-11-25T07:25:17.562909383Z",
        "file": "nodes/node-1.zip/node-1/logs/instance-manager-v2.log",
        "line": 209,
        "controller": "nvme1",
        "namespace": "nvme1n1",
        "subsystemCheck": {
          "result": "agrees",
          "kernelSubsystem": "nvme1"
        }
      },
      "end": {
        "time": "2026-11-25T07:33:57.89181728Z",
        "file": "nodes/node-1.zip/node-1/logs/instance-manager-v2.log",
        "line": 292,
        "reason": "removing"
      }
    },
    {
      "node": "node-1",
      "device": "dm-1",
      "name": "vol-1",
      "start": {
        "time": "2026-11-25T07:34:03.559704159Z",
        "file": "nodes/node-1.zip/node-1/logs/instance-manager-v2.log",
        "line": 318
      }
    }
  ],
  "logSources": [
`
	var out bytes.Buffer
	if err := JSON(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, want) {
		t.Errorf("JSON() =\n%s\nwant it to have\n%s", got, want)
	}
}

// The counts of lines that the tool cannot read are rare. JSON has them
// only when they are not zero. A node without a log has the log sources
// that it lacks.
func TestJSONRareCountsAndNodes(t *testing.T) {
	tl := testTimeline([]event.Event{})
	tl.LogSources[1].LinesNotParsed = 1
	tl.LogSources[1].LinesRepeated = 4
	tl.NodesWithoutLog = []timeline.NodeWithoutLog{{Node: "node-3", Missing: []timeline.MissingLog{
		{Source: event.SourceKernel, Reasons: []string{"compressed"}},
		{Source: event.SourceIM, DataEngine: "v2"},
	}}}
	tl.LateLogs = []timeline.LateLog{{Node: "node-2", Source: event.SourceIM, DataEngine: "v2", FirstTime: at("07:31:00")}}

	const want = `      "events": 0,
      "linesLeftOut": 2,
      "linesNotLinked": 5,
      "linesFromOtherPrograms": 6,
      "linesNotParsed": 1,
      "linesRepeated": 4
    }
  ],
  "shownSources": [
    "manager",
    "kernel"
  ],
  "nodesWithoutLog": [
    {
      "node": "node-3",
      "missing": [
        {
          "source": "kernel",
          "reasons": [
            "compressed"
          ]
        },
        {
          "source": "im",
          "dataEngine": "v2"
        }
      ]
    }
  ],
  "lateLogs": [
    {
      "node": "node-2",
      "source": "im",
      "dataEngine": "v2",
      "firstTime": "2026-11-25T07:31:00Z"
    }
  ],
  "kernelDropped": [],
  "events": []
}
`
	var out bytes.Buffer
	if err := JSON(&out, tl); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasSuffix(got, want) {
		t.Errorf("JSON() =\n%s\nwant it to end with\n%s", got, want)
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
