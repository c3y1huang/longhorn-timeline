package timeline

import (
	"archive/zip"
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
	"github.com/c3y1huang/longhorn-timeline/internal/source/instancemanager"
)

const (
	crDir    = "yamls/namespaced/longhorn-system/longhorn.io/v1beta2/"
	podsFile = "yamls/namespaced/longhorn-system/v1/pods.yaml"

	logA = "logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log"
	logB = "logs/longhorn-system/longhorn-manager-bbb/longhorn-manager.log"

	ownerLine    = `2026-11-25T07:24:36.100Z time="2026-11-25T07:24:36.1Z" level=info msg="Volume got new owner node-1" owner= state= volume=vol-1`
	replicaLine  = `2026-11-25T07:24:38.000Z time="2026-11-25T07:24:38Z" level=info msg="Instance vol-1-r-aaa state is updated from stopped to running" instance=vol-1-r-aaa`
	engineLine   = `2026-11-25T07:24:39.000Z time="2026-11-25T07:24:39Z" level=info msg="Instance vol-1-e-0 state is updated from stopped to running" instance=vol-1-e-0`
	progressLine = `2026-11-25T07:24:36.200Z time="2026-11-25T07:24:36.2Z" level=info msg="Creating new Replica" replica=vol-1-r-aaa volume=vol-1`
	otherVolLine = `2026-11-25T07:24:36.300Z time="2026-11-25T07:24:36.3Z" level=info msg="Volume got new owner node-1" owner= state= volume=res-vol-1`
	httpLine     = `2026-11-25T07:24:37.000Z 10.42.0.1 - - [25/Nov/2026:07:24:37 +0000] "GET /v1/volumes/vol-1 HTTP/1.1" 200 4096`
	unrelated    = `2026-11-25T07:24:37.500Z time="2026-11-25T07:24:37.5Z" level=info msg="Webhook leader elected: node-2"`

	// Lines of a system log. The device nvme1 is connected to vol-1. No
	// line connects a device with the block device nvme7n1.
	kernelConnect   = `2026-11-25T07:24:35.000000+00:00 node-1 kernel: [T100] nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:volume-vol-1", addr 10.42.1.21:20013`
	kernelRecovery  = `2026-11-25T07:24:38.500000+00:00 node-1 kernel: [    C1] nvme nvme1: starting error recovery in 2 seconds`
	kernelLeftOut   = `2026-11-25T07:24:38.600000+00:00 node-1 kernel: nvme nvme1: rescanning namespaces.`
	kernelNotLinked = `2026-11-25T07:24:38.700000+00:00 node-1 kernel: block nvme7n1: no available path - failing I/O`
	kernelRepeated  = `2026-11-25T07:24:38.800000+00:00 node-1 kernel: message repeated 3 times: [ block nvme1n1: no available path - failing I/O]`
	kernelDropped   = `2026-11-25T07:24:38.850000+00:00 node-1 kernel: [T200] blk_print_req_error: 12 callbacks suppressed`
	kernelOtherDrop = `2026-11-25T07:24:38.860000+00:00 node-1 kernel: net_ratelimit: 5 callbacks suppressed`
	otherProgram    = `2026-11-25T07:24:38.900000+00:00 node-1 k3s[900]: MountVolume started for volume "vol-1"`
	otherVolume     = `2026-11-25T07:24:38.950000+00:00 node-1 k3s[900]: MountVolume started for volume "res-vol-1"`
	notParsed       = "\x00\x00\x00"

	messages        = "nodes/node-1.zip/node-1/logs/messages"
	messagesRotated = "nodes/node-1.zip/node-1/logs/messages-20250608"
)

// testFiles is a bundle with two volumes and two longhorn-manager logs.
// It has no system logs.
func testFiles() map[string]string {
	return map[string]string{
		crDir + "volumes.yaml":  "items:\n" + itemYAML("vol-1", "", "node-1") + itemYAML("res-vol-1", "", "node-1"),
		crDir + "engines.yaml":  "items:\n" + itemYAML("vol-1-e-0", "vol-1", "node-1"),
		crDir + "replicas.yaml": "items:\n" + itemYAML("vol-1-r-aaa", "vol-1", "node-2"),
		podsFile: "items:\n" +
			podYAML("longhorn-manager-aaa", "node-1") +
			podYAML("longhorn-manager-bbb", "node-2"),
		logA: lines(ownerLine, progressLine, otherVolLine, httpLine, engineLine),
		logB: lines(replicaLine, unrelated),
	}
}

func itemYAML(name, volumeName, nodeID string) string {
	return "- metadata:\n    name: " + name + "\n  spec:\n    dataEngine: v2\n    nodeID: " + nodeID + "\n    volumeName: \"" + volumeName + "\"\n"
}

func podYAML(name, node string) string {
	return "- metadata:\n    name: " + name + "\n  spec:\n    nodeName: " + node + "\n"
}

// lines returns the text of a log file with the given lines.
func lines(all ...string) string {
	return strings.Join(all, "\n") + "\n"
}

// lastLine is the time of the last line of a log file, as the time of day
// on the day of the test lines.
func lastLine(clock string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, "2026-11-25T"+clock+"Z")
	if err != nil {
		panic(err)
	}
	return t
}

// nodeZip returns the content of the zip of a node. files maps a path
// inside the node's directory to the text of the file.
func nodeZip(node string, files map[string]string) string {
	var content bytes.Buffer
	zw := zip.NewWriter(&content)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(node + "/" + name)
		if err != nil {
			panic(err)
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			panic(err)
		}
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return content.String()
}

// row is the part of an event that says where it came from.
type row struct {
	object, node, file string
	line               int
	raw                string
}

func rows(events []event.Event) []row {
	var all []row
	for _, e := range events {
		all = append(all, row{e.Object, e.Node, e.File, e.Line, e.Raw})
	}
	return all
}

func TestBuild(t *testing.T) {
	got, err := Build(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	if got.Volume != "vol-1" || got.DataEngine != "v2" {
		t.Errorf("volume = %q with data engine %q, want vol-1 with v2", got.Volume, got.DataEngine)
	}
	wantObjects := []resolve.Object{
		{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
		{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
		{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-2"},
	}
	if !slices.Equal(got.Objects, wantObjects) {
		t.Errorf("Objects =\n%+v\nwant\n%+v", got.Objects, wantObjects)
	}

	if len(got.LogSources) != 5 {
		t.Fatalf("LogSources has %d entries, want 5", len(got.LogSources))
	}
	managerLogs := got.LogSources[0]
	// Each file has the earliest and the latest time on one of its
	// lines. In the second file, those are not the first and the last
	// line.
	wantFiles := []source.LogFile{
		{Path: logA, Node: "node-1", FirstTime: lastLine("07:24:36.1"), LastTime: lastLine("07:24:39")},
		{Path: logB, Node: "node-2", FirstTime: lastLine("07:24:37.5"), LastTime: lastLine("07:24:38")},
	}
	if managerLogs.Source != event.SourceManager || !slices.Equal(managerLogs.Files, wantFiles) {
		t.Errorf("manager logs = %s with files %v, want manager with %v", managerLogs.Source, managerLogs.Files, wantFiles)
	}
	// The progress line and the HTTP line mention vol-1 but are not events.
	if managerLogs.Events != 3 || managerLogs.LinesLeftOut != 2 || managerLogs.LinesNotLinked != nil || managerLogs.LinesFromOtherPrograms != nil {
		t.Errorf("manager logs: %d events, %d lines left out, lines not linked %v, lines from other programs %v; want 3, 2, nil, and nil",
			managerLogs.Events, managerLogs.LinesLeftOut, managerLogs.LinesNotLinked, managerLogs.LinesFromOtherPrograms)
	}

	// The events come from two files and are in time order.
	want := []row{
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
	}
	if !slices.Equal(rows(got.Events), want) {
		t.Errorf("Events =\n%+v\nwant\n%+v", rows(got.Events), want)
	}
	if !slices.Equal(got.ShownSources, Sources) {
		t.Errorf("ShownSources = %v, want %v", got.ShownSources, Sources)
	}
}

func TestShowOnly(t *testing.T) {
	managerEvent := event.Event{Source: event.SourceManager, Object: "vol-1"}
	kernelEvent := event.Event{Source: event.SourceKernel, Object: "nvme1"}

	tests := []struct {
		name        string
		sources     []event.Source
		wantSources []event.Source
		wantObjects []string
	}{
		{"one source", []event.Source{event.SourceManager}, []event.Source{event.SourceManager}, []string{"vol-1", "vol-1"}},
		{"a source given twice", []event.Source{event.SourceKernel, event.SourceKernel}, []event.Source{event.SourceKernel}, []string{"nvme1"}},
		{"two sources in another order", []event.Source{event.SourceKernel, event.SourceManager}, []event.Source{event.SourceManager, event.SourceKernel}, []string{"vol-1", "nvme1", "vol-1"}},
		{"all sources", []event.Source{event.SourceYAML, event.SourceSPDK, event.SourceIM, event.SourceKernel, event.SourceManager}, Sources, []string{"vol-1", "nvme1", "vol-1"}},
		{"a source without events", []event.Source{event.SourceIM}, []event.Source{event.SourceIM}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tl := &Timeline{
				LogSources: []LogSource{{Events: 2}, {Events: 1}},
				Events:     []event.Event{managerEvent, kernelEvent, managerEvent},
			}
			tl.ShowOnly(tt.sources)

			if !slices.Equal(tl.ShownSources, tt.wantSources) {
				t.Errorf("ShownSources = %v, want %v", tl.ShownSources, tt.wantSources)
			}
			var objects []string
			for _, e := range tl.Events {
				objects = append(objects, e.Object)
			}
			if !slices.Equal(objects, tt.wantObjects) {
				t.Errorf("events are of %v, want %v", objects, tt.wantObjects)
			}
			// The counts of what the tool read stay as they were.
			if tl.LogSources[0].Events != 2 || tl.LogSources[1].Events != 1 {
				t.Errorf("LogSources events = %d and %d, want 2 and 1", tl.LogSources[0].Events, tl.LogSources[1].Events)
			}
		})
	}
}

// A bundle without system logs has no kernel events. The timeline names
// every node, so that the reader does not take this for "nothing happened".
func TestBuildWithoutSystemLogs(t *testing.T) {
	got, err := Build(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	kernelLogs := got.LogSources[1]
	if kernelLogs.Source != event.SourceKernel || kernelLogs.Files == nil || len(kernelLogs.Files) != 0 {
		t.Errorf("kernel logs = %s with files %#v, want kernel with an empty list that is not nil", kernelLogs.Source, kernelLogs.Files)
	}
	if kernelLogs.Events != 0 || kernelLogs.LinesNotLinked == nil || *kernelLogs.LinesNotLinked != 0 ||
		kernelLogs.LinesFromOtherPrograms == nil || *kernelLogs.LinesFromOtherPrograms != 0 {
		t.Errorf("kernel logs: %d events, lines not linked %v, lines from other programs %v; want 0 and two numbers that are 0",
			kernelLogs.Events, kernelLogs.LinesNotLinked, kernelLogs.LinesFromOtherPrograms)
	}
	if got.KernelDropped == nil || len(got.KernelDropped) != 0 {
		t.Errorf("KernelDropped = %#v, want an empty list that is not nil", got.KernelDropped)
	}
	// The volume is of the v2 data engine. The bundle has the
	// longhorn-manager log of both nodes, and no other log.
	want := []NodeWithoutLog{
		{Node: "node-1", Missing: []MissingLog{noKernelLog, noV2InstanceManagerLog, noSPDKLog}},
		{Node: "node-2", Missing: []MissingLog{noKernelLog, noV2InstanceManagerLog, noSPDKLog}},
	}
	if !reflect.DeepEqual(got.NodesWithoutLog, want) {
		t.Errorf("NodesWithoutLog = %v, want %v", got.NodesWithoutLog, want)
	}
}

// The logs that a node can lack. See MissingLog.
var (
	noManagerLog           = MissingLog{Source: event.SourceManager}
	noKernelLog            = MissingLog{Source: event.SourceKernel}
	noV1InstanceManagerLog = MissingLog{Source: event.SourceIM, DataEngine: "v1"}
	noV2InstanceManagerLog = MissingLog{Source: event.SourceIM, DataEngine: "v2"}
	noSPDKLog              = MissingLog{Source: event.SourceSPDK}
)

func TestNodesWithoutLog(t *testing.T) {
	clusterNodes := []string{"node-2", "node-1", "node-2", ""}
	read := func(node string) source.LogFile { return source.LogFile{Node: node} }
	allFiles := []source.LogFile{read("node-1"), read("node-2")}
	bothEngines := map[instanceManagerOfNode]bool{
		{"node-1", "v1"}: true, {"node-1", "v2"}: true, {"node-2", "v1"}: true, {"node-2", "v2"}: true,
	}

	tests := []struct {
		name             string
		dataEngine       string
		managerFiles     []source.LogFile
		kernelFiles      []source.LogFile
		instanceManagers map[instanceManagerOfNode]bool
		spdkFiles        []source.LogFile
		want             []NodeWithoutLog
	}{
		{
			name:       "every log of every node",
			dataEngine: "v2", managerFiles: allFiles, kernelFiles: allFiles, instanceManagers: bothEngines, spdkFiles: allFiles,
			want: []NodeWithoutLog{},
		},
		{
			name:       "a node with no log",
			dataEngine: "v2", managerFiles: allFiles[:1], kernelFiles: allFiles[:1],
			instanceManagers: map[instanceManagerOfNode]bool{{"node-1", "v2"}: true}, spdkFiles: allFiles[:1],
			want: []NodeWithoutLog{{Node: "node-2", Missing: []MissingLog{noManagerLog, noKernelLog, noV2InstanceManagerLog, noSPDKLog}}},
		},
		{
			// A v1 volume does not use spdk_tgt or the v2 instance-manager.
			name:       "v1 volume",
			dataEngine: "v1", managerFiles: allFiles, kernelFiles: allFiles,
			instanceManagers: map[instanceManagerOfNode]bool{{"node-1", "v1"}: true, {"node-2", "v2"}: true},
			want:             []NodeWithoutLog{{Node: "node-2", Missing: []MissingLog{noV1InstanceManagerLog}}},
		},
		{
			name:         "data engine of the volume not known",
			managerFiles: allFiles, kernelFiles: allFiles,
			instanceManagers: map[instanceManagerOfNode]bool{{"node-1", "v1"}: true, {"node-2", "v2"}: true}, spdkFiles: allFiles[1:],
			want: []NodeWithoutLog{
				{Node: "node-1", Missing: []MissingLog{noV2InstanceManagerLog, noSPDKLog}},
				{Node: "node-2", Missing: []MissingLog{noV1InstanceManagerLog}},
			},
		},
		{
			// The log can be the log of the v2 instance-manager.
			name:       "instance-manager log with no known data engine",
			dataEngine: "v2", managerFiles: allFiles, kernelFiles: allFiles,
			instanceManagers: map[instanceManagerOfNode]bool{{"node-1", ""}: true, {"node-2", "v2"}: true}, spdkFiles: allFiles,
			want: []NodeWithoutLog{},
		},
		{
			name:       "system logs that the tool skips",
			dataEngine: "v2", managerFiles: allFiles,
			kernelFiles: []source.LogFile{
				{Node: "node-1", Skip: "compressed"}, read("node-1"),
				{Node: "node-2", Skip: "time format not supported"}, {Node: "node-2", Skip: "compressed"}, {Node: "node-2", Skip: "compressed"},
			},
			instanceManagers: bothEngines, spdkFiles: allFiles,
			want: []NodeWithoutLog{{Node: "node-2", Missing: []MissingLog{
				{Source: event.SourceKernel, Reasons: []string{"compressed", "time format not supported"}},
			}}},
		},
		{
			// No pod ran on node-3, but the bundle has a log of it.
			name:       "node that only a log file names",
			dataEngine: "v1", managerFiles: allFiles, kernelFiles: append([]source.LogFile{read("node-3")}, allFiles...),
			instanceManagers: bothEngines,
			want:             []NodeWithoutLog{{Node: "node-3", Missing: []MissingLog{noManagerLog, noV1InstanceManagerLog}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nodesWithoutLog(clusterNodes, tt.dataEngine, tt.managerFiles, tt.kernelFiles, tt.instanceManagers, tt.spdkFiles)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("nodesWithoutLog() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

// The system log of node-1 is in two files. The device is connected in the
// older file, and the newer file has a line that names only the device.
func TestBuildKernelLogs(t *testing.T) {
	files := testFiles()
	files[podsFile] += podYAML("instance-manager-ccc", "node-3")
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/messages-20250608": lines(kernelConnect),
		"logs/messages":          lines(kernelRecovery, kernelLeftOut, kernelNotLinked, kernelRepeated, otherProgram, otherVolume, notParsed, kernelDropped, kernelOtherDrop),
		"logs/dmesg.log":         lines("[  12.345678] nvme nvme1: starting error recovery in 2 seconds"),
	})
	files["nodes/node-2.zip"] = nodeZip("node-2", map[string]string{
		"logs/messages-20250608.xz": "not text",
	})

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	// The kernel events are between the manager events, in time order.
	want := []row{
		{"nvme1", "node-1", messagesRotated, 1, kernelConnect},
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"nvme1", "node-1", messages, 1, kernelRecovery},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
	}
	if !slices.Equal(rows(got.Events), want) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), want)
	}
	recovery := got.Events[3]
	if recovery.Source != event.SourceKernel || recovery.Fields["to"] != "error recovery" ||
		recovery.Fields["target"] != "vol-1" || !slices.Equal(recovery.InferredFields, []string{"target"}) {
		t.Errorf("event = %+v, want a kernel event \"error recovery\" with the inferred target vol-1", recovery)
	}

	kernelLogs := got.LogSources[1]
	// The newer file ends with a line of another program. A file that
	// the tool does not read has no time. A line that the tool cannot
	// read has no time either.
	wantFiles := []source.LogFile{
		{Path: messagesRotated, Node: "node-1", FirstTime: lastLine("07:24:35"), LastTime: lastLine("07:24:35")},
		{Path: messages, Node: "node-1", FirstTime: lastLine("07:24:38.5"), LastTime: lastLine("07:24:38.95")},
		{Path: "nodes/node-2.zip/node-2/logs/messages-20250608.xz", Node: "node-2", Skip: "compressed"},
	}
	if !slices.Equal(kernelLogs.Files, wantFiles) {
		t.Errorf("kernel files =\n%v\nwant\n%v", kernelLogs.Files, wantFiles)
	}
	// Two lines are from another program. One mentions vol-1, and the
	// other mentions res-vol-1, which is another volume.
	if kernelLogs.Events != 2 || kernelLogs.LinesLeftOut != 1 || *kernelLogs.LinesNotLinked != 1 ||
		*kernelLogs.LinesFromOtherPrograms != 1 || kernelLogs.LinesNotParsed != 1 || kernelLogs.LinesRepeated != 1 {
		t.Errorf("kernel logs: %d events, %d left out, %d not linked, %d from other programs, %d not parsed, %d repeated; want 2, 1, 1, 1, 1, 1",
			kernelLogs.Events, kernelLogs.LinesLeftOut, *kernelLogs.LinesNotLinked, *kernelLogs.LinesFromOtherPrograms,
			kernelLogs.LinesNotParsed, kernelLogs.LinesRepeated)
	}
	if managerLogs := got.LogSources[0]; managerLogs.Events != 3 {
		t.Errorf("manager logs: %d events, want 3", managerLogs.Events)
	}

	// The kernel says that it dropped lines of two kinds. Only the lines
	// about failed I/O are in the list.
	wantDropped := []KernelDropped{{
		Time: time.Date(2026, 11, 25, 7, 24, 38, 850000000, time.UTC), Node: "node-1",
		Name: "blk_print_req_error", Lines: "I/O error", Count: 12,
		File: messages, Line: 8, Raw: kernelDropped,
	}}
	if !slices.Equal(got.KernelDropped, wantDropped) {
		t.Errorf("KernelDropped =\n%+v\nwant\n%+v", got.KernelDropped, wantDropped)
	}

	// node-3 has a pod and no log file.
	wantWithout := []NodeWithoutLog{
		{Node: "node-1", Missing: []MissingLog{noV2InstanceManagerLog, noSPDKLog}},
		{Node: "node-2", Missing: []MissingLog{
			{Source: event.SourceKernel, Reasons: []string{"compressed"}}, noV2InstanceManagerLog, noSPDKLog,
		}},
		{Node: "node-3", Missing: []MissingLog{noManagerLog, noKernelLog, noV2InstanceManagerLog, noSPDKLog}},
	}
	if !reflect.DeepEqual(got.NodesWithoutLog, wantWithout) {
		t.Errorf("NodesWithoutLog = %v, want %v", got.NodesWithoutLog, wantWithout)
	}
}

// The tool does not read the file between the two files of node-1. It does
// not know what happened to nvme1 in that file, so it does not link the
// line in the last file to vol-1.
func TestBuildSkippedFileBetweenKernelLogs(t *testing.T) {
	files := testFiles()
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/messages-20250601":    lines(kernelConnect),
		"logs/messages-20250608.xz": "not text",
		"logs/messages":             lines(kernelRecovery),
	})

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	kernelLogs := got.LogSources[1]
	if kernelLogs.Events != 1 || *kernelLogs.LinesNotLinked != 1 || kernelLogs.Skipped() != 1 {
		t.Errorf("kernel logs: %d events, %d not linked, %d skipped; want 1, 1, 1",
			kernelLogs.Events, *kernelLogs.LinesNotLinked, kernelLogs.Skipped())
	}
	wantWithout := []NodeWithoutLog{
		{Node: "node-1", Missing: []MissingLog{noV2InstanceManagerLog, noSPDKLog}},
		{Node: "node-2", Missing: []MissingLog{noKernelLog, noV2InstanceManagerLog, noSPDKLog}},
	}
	if !reflect.DeepEqual(got.NodesWithoutLog, wantWithout) {
		t.Errorf("NodesWithoutLog = %v, want %v", got.NodesWithoutLog, wantWithout)
	}
}

// imPodYAML is the pod of an instance-manager, with its data engine.
func imPodYAML(name, node, dataEngine string) string {
	return "- metadata:\n    labels:\n      longhorn.io/data-engine: " + dataEngine + "\n    name: " + name + "\n  spec:\n    nodeName: " + node + "\n"
}

// imLine is a line of an instance-manager log. clock is the time of day,
// for example 07:24:39.
func imLine(clock, message, fields string) string {
	return `[longhorn-instance-manager] time="2026-11-25T` + clock + `Z" level=info msg="` + message + `"` + fields
}

// The instance-manager writes these two lines when it creates the
// device-mapper device of a volume. The second line has the number: 254:0
// is dm-0.
func creatingDMDevice(clock, name string) string {
	return imLine(clock, "Creating linear dm device for NVMe/TCP initiator", " controllerName=nvme1 name="+name+" namespaceName=nvme1n1")
}

func creatingDeviceNode(clock, name, numbers string) string {
	return imLine(clock, "Creating device /dev/longhorn/"+name+" "+numbers, "")
}

// mountedLine is the kernel line of node-1 after a mount of a filesystem
// on the device.
func mountedLine(clock, device string) string {
	return "2026-11-25T" + clock + ".000000+00:00 node-1 kernel: [T300] EXT4-fs (" + device +
		"): mounted filesystem 146e959b-a551-494a-b056-eab07eaf679e r/w with ordered data mode. Quota mode: none."
}

// The kernel log names only dm-0. The instance-manager log of the node
// says that dm-0 is the device of vol-1.
func TestBuildDeviceMapperDevices(t *testing.T) {
	const (
		podLogs     = "logs/longhorn-system/"
		v1PodLog    = podLogs + "instance-manager-v1aaa/instance-manager.log"
		v2PodLog    = podLogs + "instance-manager-v2aaa/instance-manager.log"
		node2PodLog = podLogs + "instance-manager-v2bbb/instance-manager.log"
		gonePodLog  = podLogs + "instance-manager-gone/instance-manager.log"
		oldNodeFile = "nodes/node-1.zip/node-1/logs/instance-manager-v2.log.1"
		nodeFile    = "nodes/node-1.zip/node-1/logs/instance-manager-v2.log"
	)
	dm0Mounted := mountedLine("07:24:48", "dm-0")

	// The lines of the instance-manager that are events of vol-1.
	dm0Created := creatingDeviceNode("07:24:40", "vol-1", "254:0")
	dm0Removing := imLine("07:30:00", "Removing linear dm device", " name=vol-1")
	dm3Created := creatingDeviceNode("07:20:00", "vol-1", "254:3")

	files := testFiles()
	files[podsFile] += imPodYAML("instance-manager-v1aaa", "node-1", "v1") +
		imPodYAML("instance-manager-v2aaa", "node-1", "v2") +
		imPodYAML("instance-manager-v2bbb", "node-2", "v2")
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		// The two lines that start the device of vol-1 are in two files.
		"logs/instance-manager-v2.log.1": lines(creatingDMDevice("07:24:39", "vol-1")),
		"logs/instance-manager-v2.log": lines(
			dm0Created,
			creatingDMDevice("07:25:17", "res-vol-1"),
			creatingDeviceNode("07:25:17", "res-vol-1", "254:1"),
			imLine("07:25:18", "Start watching instances", ""),
			dm0Removing,
		),
		"logs/messages": lines(
			kernelConnect, // nvme1 is connected to vol-1, before the device of vol-1 is created
			dm0Mounted,
			mountedLine("07:25:20", "dm-1"), // the device of res-vol-1
			mountedLine("07:25:21", "dm-2"),
			mountedLine("07:25:22", "dm-3"),
		),
	})
	files[v1PodLog] = lines("2026-11-25T07:20:00.000000000Z " + imLine("07:20:00", "Start watching instances", ""))

	// The tool reads the node file of this instance-manager, and not its
	// pod log.
	files[v2PodLog] = lines("2026-11-25T07:24:39.000000000Z " + creatingDMDevice("07:24:39", "vol-1"))

	// The pod is not in pods.yaml, so its node is not known. Its log says
	// that dm-2 is a device of vol-1, on some node. Its lines are not
	// events.
	files[gonePodLog] = lines(creatingDMDevice("07:20:00", "vol-1"), creatingDeviceNode("07:20:00", "vol-1", "254:2"))

	// On node-2, dm-3 is a device of vol-1. That says nothing about dm-3
	// on node-1.
	files[node2PodLog] = lines(creatingDMDevice("07:20:00", "vol-1"), dm3Created)

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	// The events of the instance-manager are between the other events, in
	// time order. The lines about the device of res-vol-1 are not events
	// of vol-1.
	want := []row{
		{"dm-3", "node-2", node2PodLog, 2, dm3Created},
		{"nvme1", "node-1", messages, 1, kernelConnect},
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
		{"dm-0", "node-1", nodeFile, 1, dm0Created},
		{"dm-0", "node-1", messages, 2, dm0Mounted},
		{"dm-0", "node-1", nodeFile, 5, dm0Removing},
	}
	if !slices.Equal(rows(got.Events), want) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), want)
	}
	created := got.Events[5]
	if created.Source != event.SourceIM || created.Kind != event.KindBlockDevice || created.Fields["to"] != "created" ||
		created.Fields["target"] != "vol-1" || created.Fields["controller"] != "nvme1" || created.Fields["namespace"] != "nvme1n1" ||
		!slices.Equal(created.InferredFields, []string{"controller", "namespace"}) {
		t.Errorf("event = %+v, want an im event \"created\" of a block device of vol-1 with the inferred controller nvme1 and namespace nvme1n1", created)
	}
	mounted := got.Events[6]
	if mounted.Source != event.SourceKernel || mounted.Kind != event.KindFilesystem || mounted.Fields["to"] != "mounted" ||
		mounted.Fields["target"] != "vol-1" || !slices.Equal(mounted.InferredFields, []string{"target"}) {
		t.Errorf("event = %+v, want a kernel event \"mounted\" of a filesystem with the inferred target vol-1", mounted)
	}

	// The lines about dm-2 and dm-3 are not linked. The line about dm-1 is
	// about another volume.
	kernelLogs := got.LogSources[1]
	if kernelLogs.Events != 2 || *kernelLogs.LinesNotLinked != 2 {
		t.Errorf("kernel logs: %d events, %d not linked; want 2 and 2", kernelLogs.Events, *kernelLogs.LinesNotLinked)
	}

	imLogs := got.LogSources[2]
	wantFiles := []source.LogFile{
		{Path: gonePodLog, LastTime: lastLine("07:20:00")},
		{Path: v1PodLog, Node: "node-1", LastTime: lastLine("07:20:00")},
		{Path: oldNodeFile, Node: "node-1", LastTime: lastLine("07:24:39")},
		{Path: nodeFile, Node: "node-1", LastTime: lastLine("07:30:00")},
		{Path: v2PodLog, Node: "node-1", Skip: instancemanager.SkipNodeFileRead},
		{Path: node2PodLog, Node: "node-2", LastTime: lastLine("07:20:00")},
	}
	if imLogs.Source != event.SourceIM || !slices.Equal(withoutFirstTime(imLogs.Files), wantFiles) {
		t.Errorf("im logs = %s with files\n%v\nwant im with\n%v", imLogs.Source, imLogs.Files, wantFiles)
	}
	// Seven lines mention vol-1 in the files that the tool reads: two in
	// the log of the pod that is gone, three in the node files, and two on
	// node-2. Three of them are events, and the other four are left out.
	// The lines about res-vol-1 do not count.
	if imLogs.Events != 3 || imLogs.LinesLeftOut != 4 || imLogs.LinesNotLinked != nil || imLogs.LinesFromOtherPrograms != nil {
		t.Errorf("im logs: %d events, %d lines left out, lines not linked %v, lines from other programs %v; want 3, 4, nil, and nil",
			imLogs.Events, imLogs.LinesLeftOut, imLogs.LinesNotLinked, imLogs.LinesFromOtherPrograms)
	}

	// The list has the devices of vol-1 on the nodes that are known, and
	// not the device of res-vol-1. The device on node-1 has an end, and
	// the device on node-2 has none.
	//
	// On node-1, the kernel log connects nvme1 to vol-1 before the line
	// that creates the device, and the tool inferred the subsystem nvme1.
	// The line names nvme1n1, so the check agrees. The bundle has no
	// kernel log of node-2.
	day := func(hour, minute, second int) time.Time {
		return time.Date(2026, 11, 25, hour, minute, second, 0, time.UTC)
	}
	wantDevices := []DeviceMapperDevice{
		{
			Node: "node-1", Device: "dm-0", Name: "vol-1",
			Start: LogPosition{
				Time: day(7, 24, 39), File: oldNodeFile, Line: 1, Controller: "nvme1", Namespace: "nvme1n1",
				SubsystemCheck: &SubsystemCheck{Result: SubsystemAgrees, KernelSubsystem: "nvme1"},
			},
			End: &LogPosition{Time: day(7, 30, 0), File: nodeFile, Line: 5, Reason: EndRemoving},
		},
		{
			Node: "node-2", Device: "dm-3", Name: "vol-1",
			Start: LogPosition{
				Time: day(7, 20, 0), File: node2PodLog, Line: 1, Controller: "nvme1", Namespace: "nvme1n1",
				SubsystemCheck: &SubsystemCheck{Result: SubsystemNotChecked, Reason: "no kernel log of the node"},
			},
		},
	}
	if !reflect.DeepEqual(got.DeviceMapperDevices, wantDevices) {
		t.Errorf("DeviceMapperDevices =\n%s\nwant\n%s", describeDevices(got.DeviceMapperDevices), describeDevices(wantDevices))
	}
}

// describeDevices prints the devices with the values that a pointer hides.
func describeDevices(devices []DeviceMapperDevice) string {
	text := ""
	for _, d := range devices {
		start := d.Start
		start.SubsystemCheck = nil
		text += fmt.Sprintf("%s %s %s start %+v", d.Node, d.Device, d.Name, start)
		if d.Start.SubsystemCheck != nil {
			text += fmt.Sprintf(" check %+v", *d.Start.SubsystemCheck)
		}
		if d.End != nil {
			text += fmt.Sprintf(" end %+v", *d.End)
		}
		text += "\n"
	}
	return text
}

// The instance-manager log has the lines about the restore of a backup.
// They are events of the engine that restores, also when the node of the
// log is not known.
func TestBuildRestoreEvents(t *testing.T) {
	const (
		podLog     = "logs/longhorn-system/instance-manager-v2aaa/instance-manager.log"
		gonePodLog = "logs/longhorn-system/instance-manager-gone/instance-manager.log"

		// The backup was made from res-vol-1. The name of that volume is
		// in the URL of the backup.
		backupURL = "nfs://host/store?backup=backup-1&volume=res-vol-1"
	)
	started := imLine("07:25:17", "Starting a new full restore for backup "+backupURL, " engineName=vol-1-e-0 volumeName=vol-1")
	failed := imLine("07:33:57", "Failed to complete backup restore", ` engineName=vol-1-e-0 error="failed to wait for engine restore complete: no space" volumeName=vol-1`)
	startedAgain := imLine("07:34:03", "Starting a new full restore for backup "+backupURL, " engineName=vol-1-e-0 volumeName=vol-1")

	files := testFiles()
	files[podsFile] += imPodYAML("instance-manager-v2aaa", "node-1", "v2")
	files[podLog] = lines(
		started,
		imLine("07:25:19", "Waiting for restore to complete", " engineName=vol-1-e-0 volumeName=vol-1"),
		failed,
		imLine("07:33:57", "Backup restore complete, tearing down NVMe-TCP frontend", " engineName=vol-1-e-0 volumeName=vol-1"),
	)
	files[gonePodLog] = lines(startedAgain)

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []row{
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
		{"vol-1-e-0", "node-1", podLog, 1, started},
		{"vol-1-e-0", "node-1", podLog, 3, failed},
		{"vol-1-e-0", "", gonePodLog, 1, startedAgain},
	}
	if !slices.Equal(rows(got.Events), want) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), want)
	}
	start := got.Events[3]
	if start.Source != event.SourceIM || start.Kind != event.KindEngine || start.Type != event.TypeRestore ||
		start.Fields["to"] != "started" || start.Fields["backup"] != "backup-1" || start.Fields["mode"] != "full" {
		t.Errorf("event = %+v, want an im event \"started\" of a full restore of backup-1 on an engine", start)
	}

	// Two more lines mention vol-1 and are not events.
	if imLogs := got.LogSources[2]; imLogs.Events != 3 || imLogs.LinesLeftOut != 2 {
		t.Errorf("im logs: %d events, %d lines left out; want 3 and 2", imLogs.Events, imLogs.LinesLeftOut)
	}

	// The lines name res-vol-1 only in the URL of the backup. They are
	// not events of res-vol-1.
	other, err := Build(openBundle(t, files), "res-vol-1")
	if err != nil {
		t.Fatal(err)
	}
	if imLogs := other.LogSources[2]; imLogs.Events != 0 {
		t.Errorf("res-vol-1: %d im events, want 0", imLogs.Events)
	}
}

// node-1 boots while the first device of vol-1 is there. The
// instance-manager log has no line for the boot: it only shows that
// another volume got the same device number later. The device ends at the
// boot. The device that vol-1 gets after the boot has no end.
func TestBuildDeviceEndsAtBoot(t *testing.T) {
	const (
		nodeFile = "nodes/node-1.zip/node-1/logs/instance-manager-v2.log"
		boot     = `2026-11-25T07:10:00.000000+00:00 node-1 kernel: [    T0] Linux version 6.12.0-160000.40-default (geeko@buildhost)`
	)
	files := testFiles()
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/messages": lines(kernelConnect, boot),
		"logs/instance-manager-v2.log": lines(
			creatingDMDevice("07:00:00", "vol-1"),
			creatingDeviceNode("07:00:01", "vol-1", "254:0"),
			creatingDMDevice("07:12:00", "res-vol-1"),
			creatingDeviceNode("07:12:01", "res-vol-1", "254:0"),
			creatingDMDevice("07:15:00", "vol-1"),
			creatingDeviceNode("07:15:01", "vol-1", "254:1"),
		),
	})

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.DeviceMapperDevices) != 2 {
		t.Fatalf("DeviceMapperDevices =\n%s\nwant two devices", describeDevices(got.DeviceMapperDevices))
	}
	first, second := got.DeviceMapperDevices[0], got.DeviceMapperDevices[1]
	wantEnd := LogPosition{Time: time.Date(2026, 11, 25, 7, 10, 0, 0, time.UTC), File: messages, Line: 2, Reason: EndBoot}
	if first.Device != "dm-0" || first.End == nil || *first.End != wantEnd {
		t.Errorf("first device =\n%s\nwant dm-0 with the end %+v", describeDevices(got.DeviceMapperDevices[:1]), wantEnd)
	}
	if second.Device != "dm-1" || second.End != nil {
		t.Errorf("second device =\n%s\nwant dm-1 with no end", describeDevices(got.DeviceMapperDevices[1:]))
	}

	// Without the system log, the tool does not know about the boot. The
	// first device then ends where the other volume got its number.
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/instance-manager-v2.log": lines(
			creatingDMDevice("07:00:00", "vol-1"),
			creatingDeviceNode("07:00:01", "vol-1", "254:0"),
			creatingDMDevice("07:12:00", "res-vol-1"),
			creatingDeviceNode("07:12:01", "res-vol-1", "254:0"),
		),
	})
	got, err = Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	wantEnd = LogPosition{Time: time.Date(2026, 11, 25, 7, 12, 0, 0, time.UTC), File: nodeFile, Line: 3, Reason: EndReplaced}
	if len(got.DeviceMapperDevices) != 1 || got.DeviceMapperDevices[0].End == nil || *got.DeviceMapperDevices[0].End != wantEnd {
		t.Errorf("DeviceMapperDevices =\n%s\nwant one device with the end %+v", describeDevices(got.DeviceMapperDevices), wantEnd)
	}
}

// The logs have a boot of node-1, the starts of four
// instance-managers, and a start of an spdk_tgt. They are events of the
// kind "node", in time order with the events of the volume. The
// instance-manager that cannot have the volume is not among them.
func TestBuildNodeEvents(t *testing.T) {
	const (
		podLogs     = "logs/longhorn-system/"
		v1PodLog    = podLogs + "instance-manager-v1aaa/instance-manager.log"
		node2PodLog = podLogs + "instance-manager-v2bbb/instance-manager.log"
		gonePodLog  = podLogs + "instance-manager-gone/instance-manager.log"
		nodeFile    = "nodes/node-1.zip/node-1/logs/instance-manager-v2.log"
		spdkLog     = "nodes/node-1.zip/node-1/logs/spdk_tgt.log"

		boot      = `2026-11-25T07:10:00.000000+00:00 node-1 kernel: [    T0] Linux version 6.12.0-160000.40-default (geeko@buildhost)`
		spdkStart = "[2026-11-25 07:10:10.250000] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization..."
	)
	// The first line of an instance-manager process. It does not have
	// the prefix of the other lines.
	start := func(clock string) string {
		return `time="2026-11-25T` + clock + `Z" level=info msg="Storing process logs at path: /var/log/instances" func=util.SetUpLogger file="log.go:62"`
	}

	files := testFiles()
	files[podsFile] += imPodYAML("instance-manager-v1aaa", "node-1", "v1") +
		imPodYAML("instance-manager-v2bbb", "node-2", "v2")
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/messages": lines(boot),
		// The node file has the lines of two processes.
		"logs/instance-manager-v2.log": lines(
			"warning: GOCOVERDIR not set, no coverage data emitted",
			start("07:00:00"),
			imLine("07:00:01", "Start watching instances", ""),
			"warning: GOCOVERDIR not set, no coverage data emitted",
			start("07:10:11.5"),
		),
		"logs/spdk_tgt.log": lines(
			spdkStart,
			"[2026-11-25 07:10:10.300000] app.c: 993:spdk_app_start: *NOTICE*: Total cores available: 1",
		),
	})
	// vol-1 has the data engine v2. This instance-manager cannot have it.
	files[v1PodLog] = lines("2026-11-25T07:10:10.000000000Z " + start("07:10:10"))
	node2Start := "2026-11-25T06:00:00.000000000Z " + start("06:00:00")
	files[node2PodLog] = lines(node2Start)
	// The pod is not in pods.yaml, so its node and its data engine are
	// not known.
	files[gonePodLog] = lines(start("07:05:00"))

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	// The object of a node event is its node.
	wantEvents := []row{
		{"node-2", "node-2", node2PodLog, 1, node2Start},
		{"node-1", "node-1", nodeFile, 2, start("07:00:00")},
		{"", "", gonePodLog, 1, start("07:05:00")},
		{"node-1", "node-1", messages, 1, boot},
		{"node-1", "node-1", spdkLog, 1, spdkStart},
		{"node-1", "node-1", nodeFile, 5, start("07:10:11.5")},
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
	}
	if !slices.Equal(rows(got.Events), wantEvents) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), wantEvents)
	}
	wantChanges := []string{
		"im instance-manager started v2",
		"im instance-manager started v2",
		"im instance-manager started ",
		"kernel booted ",
		"spdk spdk_tgt started ",
		"im instance-manager started v2",
	}
	for i, want := range wantChanges {
		e := got.Events[i]
		if change := fmt.Sprintf("%s %s %s", e.Source, e.Fields["to"], e.Fields["dataEngine"]); e.Kind != event.KindNode || e.Type != event.TypeState || change != want {
			t.Errorf("event %d = %+v, want a node event %q", i, e, want)
		}
	}

	// The log sources count the node events.
	kernelLogs, imLogs, spdkLogs := got.LogSources[1], got.LogSources[2], got.LogSources[3]
	if kernelLogs.Events != 1 || imLogs.Events != 4 || spdkLogs.Events != 1 {
		t.Errorf("events: kernel %d, im %d, spdk %d; want 1, 4, and 1", kernelLogs.Events, imLogs.Events, spdkLogs.Events)
	}
	if kernelLogs.LinesLeftOut != 0 || imLogs.LinesLeftOut != 0 {
		t.Errorf("lines left out: kernel %d, im %d; want 0 and 0", kernelLogs.LinesLeftOut, imLogs.LinesLeftOut)
	}

	// A node event has the source of its log, so ShowOnly hides it.
	got.ShowOnly([]event.Source{event.SourceManager})
	if !slices.Equal(rows(got.Events), wantEvents[6:]) {
		t.Errorf("Events after ShowOnly =\n%+v\nwant\n%+v", rows(got.Events), wantEvents[6:])
	}

	// The node events are not about a volume. A name that is in no log
	// and not in the YAML is still an error.
	if _, err := Build(openBundle(t, files), "vol-2"); err == nil || !strings.Contains(err.Error(), `"vol-2" is not in the bundle`) {
		t.Errorf("Build() error = %v, want it to say that vol-2 is not in the bundle", err)
	}
}

// The engine frontend writes the same line two times. The timeline has one
// event for the two lines, with the count 2. The log source still counts
// both lines. The same line after another event of the engine frontend,
// and the same line a long time later, are events of their own.
func TestBuildCollapsesEqualEvents(t *testing.T) {
	const podLog = "logs/longhorn-system/instance-manager-v2aaa/instance-manager.log"
	frontend := " engineFrontendName=vol-1-ef-0 engineName=vol-1-e-0"
	created := imLine("07:30:00", "Created engine frontend", frontend)
	deleting := imLine("07:30:02", "Deleting engine frontend", frontend)
	createdAgain := imLine("07:30:03", "Created engine frontend", frontend)
	createdLater := imLine("07:40:00", "Created engine frontend", frontend)

	files := testFiles()
	files[podsFile] += imPodYAML("instance-manager-v2aaa", "node-1", "v2")
	files[podLog] = lines(
		created,
		imLine("07:30:01", "Created engine frontend", frontend),
		deleting,
		createdAgain,
		createdLater,
	)

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []row{
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
		{"vol-1-ef-0", "node-1", podLog, 1, created},
		{"vol-1-ef-0", "node-1", podLog, 3, deleting},
		{"vol-1-ef-0", "node-1", podLog, 4, createdAgain},
		{"vol-1-ef-0", "node-1", podLog, 5, createdLater},
	}
	if !slices.Equal(rows(got.Events), want) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), want)
	}
	first := got.Events[3]
	if first.Count != 2 || !first.LastTime.Equal(time.Date(2026, 11, 25, 7, 30, 1, 0, time.UTC)) {
		t.Errorf("event has the count %d and the last time %s, want 2 and 07:30:01", first.Count, first.LastTime)
	}
	for _, e := range got.Events[4:] {
		if e.Count != 0 || !e.LastTime.IsZero() {
			t.Errorf("event of line %d has the count %d and the last time %s, want none", e.Line, e.Count, e.LastTime)
		}
	}
	if imLogs := got.LogSources[2]; imLogs.Events != 5 {
		t.Errorf("im logs: %d events, want the 5 log lines", imLogs.Events)
	}
}

// The spdk_tgt log of node-1 has lines about vol-1 and about res-vol-1.
// The line of a reset is an event of the replica. The other lines that
// name vol-1 are lines left out. The first line is the start of spdk_tgt,
// which is an event of the node.
func TestBuildSPDKLines(t *testing.T) {
	const (
		spdkLog   = "nodes/node-1.zip/node-1/logs/spdk_tgt.log"
		spdkStart = "[2026-11-25 07:20:00.000000] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization..."
		reset     = "[2026-11-25 07:30:01.000000] bdev_nvme.c:2428:bdev_nvme_reset_ctrlr_complete: *ERROR*: [nqn.2023-01.io.longhorn.spdk:vol-1-r-aaa,10.42.1.17:20030,cntlid:1] Resetting controller failed."
	)
	files := testFiles()
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/spdk_tgt.log": lines(
			spdkStart,
			"[2026-11-25 07:24:30.000000] bdev.c:9024:bdev_open_ext: *NOTICE*: Currently unable to find bdev with name: vol-1-e-0",
			"[2026-11-25 07:24:31.000000] bdev.c:9024:bdev_open_ext: *NOTICE*: Currently unable to find bdev with name: res-vol-1-e-0",
			"[2026-11-25 07:30:00.000000] nvme_ctrlr.c:1134:nvme_ctrlr_fail: *ERROR*: [nqn.2023-01.io.longhorn.spdk:internal-host,nqn.2023-01.io.longhorn.spdk:vol-1-r-aaa,10.42.1.17,cntlid:1] in failed state.",
			reset,
			"[2026-11-25 07:30:02.000000] bdev_nvme.c:2428:bdev_nvme_reset_ctrlr_complete: *ERROR*: [nqn.2023-01.io.longhorn.spdk:res-vol-1-r-bbb,10.42.1.17:20031,cntlid:1] Resetting controller failed.",
			// A line without a time is not read, whatever it names.
			`{"jsonrpc":"2.0","id":1,"result":"vol-1-e-0"}`,
		),
	})

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	spdkLogs := got.LogSources[3]
	wantFiles := []source.LogFile{{Path: spdkLog, Node: "node-1", FirstTime: lastLine("07:20:00"), LastTime: lastLine("07:30:02")}}
	if spdkLogs.Source != event.SourceSPDK || !slices.Equal(spdkLogs.Files, wantFiles) {
		t.Errorf("spdk logs = %s with files %v, want spdk with %v", spdkLogs.Source, spdkLogs.Files, wantFiles)
	}
	if spdkLogs.Events != 2 || spdkLogs.LinesLeftOut != 2 || spdkLogs.LinesNotLinked != nil || spdkLogs.LinesFromOtherPrograms != nil {
		t.Errorf("spdk logs: %d events, %d lines left out, lines not linked %v, lines from other programs %v; want 2, 2, nil, and nil",
			spdkLogs.Events, spdkLogs.LinesLeftOut, spdkLogs.LinesNotLinked, spdkLogs.LinesFromOtherPrograms)
	}

	wantEvents := []row{
		{"node-1", "node-1", spdkLog, 1, spdkStart},
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
		// The node is the node of the log, and not the node of the
		// replica.
		{"vol-1-r-aaa", "node-1", spdkLog, 5, reset},
	}
	if !slices.Equal(rows(got.Events), wantEvents) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), wantEvents)
	}
	if e := got.Events[4]; e.Source != event.SourceSPDK || e.Kind != event.KindReplica || e.Type != event.TypeConnection || e.Fields["to"] != "reconnect failed" {
		t.Errorf("event = %+v, want an spdk event \"reconnect failed\" of a replica", e)
	}
}

// vol-2 is not in the YAML, and no log line mentions it. That is most
// likely a typing mistake, so it is an error.
func TestBuildUnknownVolume(t *testing.T) {
	_, err := Build(openBundle(t, testFiles()), "vol-2")
	if err == nil || !strings.Contains(err.Error(), `"vol-2" is not in the bundle`) || !strings.Contains(err.Error(), "res-vol-1, vol-1") {
		t.Errorf("Build() error = %v, want it to say that vol-2 is not in the bundle, and to list the volumes in the YAML", err)
	}
}

// The volume was deleted before the bundle was collected: the YAML does
// not have it and its objects, but the logs have its lines. The timeline
// is built from the logs alone.
func TestBuildVolumeNotInYAML(t *testing.T) {
	const (
		podLogs  = "logs/longhorn-system/"
		v1PodLog = podLogs + "instance-manager-v1aaa/instance-manager.log"
		v2PodLog = podLogs + "instance-manager-v2aaa/instance-manager.log"
		start    = `level=info msg="Storing process logs at path: /var/log/instances" func=util.SetUpLogger file="log.go:62"`
	)
	files := testFiles()
	files[crDir+"volumes.yaml"] = "items:\n" + itemYAML("res-vol-1", "", "node-1")
	files[crDir+"engines.yaml"] = "items: []\n"
	files[crDir+"replicas.yaml"] = "items: []\n"
	files[podsFile] += imPodYAML("instance-manager-v1aaa", "node-1", "v1") + imPodYAML("instance-manager-v2aaa", "node-1", "v2")
	files[v1PodLog] = lines(`time="2026-11-25T07:00:00Z" ` + start)
	files[v2PodLog] = lines(`time="2026-11-25T07:00:01Z" ` + start)

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	wantObjects := []resolve.Object{{Kind: event.KindVolume, Name: "vol-1", NameOnly: true}}
	if !got.VolumeNotInYAML || got.DataEngine != "" || !slices.Equal(got.Objects, wantObjects) {
		t.Errorf("timeline: not in YAML %v, data engine %q, objects %+v; want true, none, and %+v",
			got.VolumeNotInYAML, got.DataEngine, got.Objects, wantObjects)
	}

	// The engine is found by the form of its name. vol-1-r-aaa does not
	// have the form of a replica name, which ends with eight hex digits,
	// so its line is not an event. It still mentions the volume.
	//
	// The data engine of the volume is not known, so the timeline has
	// the starts of the instance-managers of every data engine.
	want := []row{
		{"node-1", "node-1", v1PodLog, 1, `time="2026-11-25T07:00:00Z" ` + start},
		{"node-1", "node-1", v2PodLog, 1, `time="2026-11-25T07:00:01Z" ` + start},
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
	}
	if !slices.Equal(rows(got.Events), want) {
		t.Fatalf("Events =\n%+v\nwant\n%+v", rows(got.Events), want)
	}
	if v1, v2 := got.Events[0].Fields["dataEngine"], got.Events[1].Fields["dataEngine"]; v1 != "v1" || v2 != "v2" {
		t.Errorf("data engines of the instance-managers = %q and %q, want v1 and v2", v1, v2)
	}
}

// The YAML has the state and the robustness of the volume. They are two
// events at the time when the bundle was collected, which is after the
// last log line here.
func TestBuildYAMLEvents(t *testing.T) {
	const status = "  status:\n    robustness: faulted\n    state: detached\n"
	volumesFile := crDir + "volumes.yaml"

	tests := []struct {
		name      string
		volumes   string
		metadata  string // text of metadata.yaml; no file if empty
		wantFiles []source.LogFile
		want      []string // type and value of each event
	}{
		{
			name:      "state and robustness",
			volumes:   itemYAML("vol-1", "", "node-1") + status,
			metadata:  "bundlecreatedat: \"2026-11-25T07:33:32Z\"\n",
			wantFiles: []source.LogFile{{Path: volumesFile}},
			want:      []string{"robustness faulted", "state detached"},
		},
		{
			name:      "volume without a status",
			volumes:   itemYAML("vol-1", "", "node-1"),
			metadata:  "bundlecreatedat: \"2026-11-25T07:33:32Z\"\n",
			wantFiles: []source.LogFile{{Path: volumesFile}},
		},
		{
			name:      "no metadata.yaml",
			volumes:   itemYAML("vol-1", "", "node-1") + status,
			wantFiles: []source.LogFile{{Path: volumesFile}},
		},
		{
			name:      "time that the tool cannot read",
			volumes:   itemYAML("vol-1", "", "node-1") + status,
			metadata:  "bundlecreatedat: yesterday\n",
			wantFiles: []source.LogFile{{Path: volumesFile}},
		},
		{
			// The logs mention vol-1, so it still has a timeline.
			name:      "volume not in the YAML",
			volumes:   itemYAML("res-vol-1", "", "node-1") + status,
			metadata:  "bundlecreatedat: \"2026-11-25T07:33:32Z\"\n",
			wantFiles: []source.LogFile{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := testFiles()
			files[volumesFile] = "items:\n" + tt.volumes
			if tt.metadata != "" {
				files["metadata.yaml"] = tt.metadata
			}
			got, err := Build(openBundle(t, files), "vol-1")
			if err != nil {
				t.Fatal(err)
			}

			yamlSource := got.LogSources[4]
			if yamlSource.Source != event.SourceYAML || !slices.Equal(yamlSource.Files, tt.wantFiles) || yamlSource.Events != len(tt.want) {
				t.Errorf("last source = %s with files %v and %d events, want yaml with %v and %d",
					yamlSource.Source, yamlSource.Files, yamlSource.Events, tt.wantFiles, len(tt.want))
			}

			// The events of the YAML are the last ones: the logs of
			// the test end before the bundle was collected.
			var fromYAML []string
			for i, e := range got.Events {
				if e.Source != event.SourceYAML {
					continue
				}
				fromYAML = append(fromYAML, string(e.Type)+" "+e.Fields["to"])
				wantEvent := event.Event{
					Time: lastLine("07:33:32"), Source: event.SourceYAML, Kind: event.KindVolume, Object: "vol-1",
					Type: e.Type, Fields: e.Fields, File: volumesFile,
				}
				if !reflect.DeepEqual(e, wantEvent) {
					t.Errorf("event =\n%+v\nwant\n%+v", e, wantEvent)
				}
				if i < len(got.Events)-len(tt.want) {
					t.Errorf("event %d of %d is from the YAML, want the YAML events last", i+1, len(got.Events))
				}
			}
			if !slices.Equal(fromYAML, tt.want) {
				t.Errorf("YAML events = %v, want %v", fromYAML, tt.want)
			}
		})
	}
}

// withoutFirstTime returns the files with no FirstTime, for a test that
// is not about it.
func withoutFirstTime(files []source.LogFile) []source.LogFile {
	result := slices.Clone(files)
	for i := range result {
		result[i].FirstTime = time.Time{}
	}
	return result
}

// The first event of vol-1 is at 07:24:36.1, from the longhorn-manager
// log of node-1. The longhorn-manager log and the instance-manager log
// of node-2 start after that time, so they are late. The logs that start
// before it are not, and the log of an instance-manager that cannot have
// the volume does not count.
func TestBuildLateLogs(t *testing.T) {
	const podLogs = "logs/longhorn-system/"
	files := testFiles()
	files[podsFile] += imPodYAML("instance-manager-v1aaa", "node-1", "v1") + imPodYAML("instance-manager-v2bbb", "node-2", "v2")
	files[podLogs+"instance-manager-v1aaa/instance-manager.log"] = lines(imLine("07:26:00", "Start watching instances", ""))
	files[podLogs+"instance-manager-v2bbb/instance-manager.log"] = lines(imLine("07:25:00", "Start watching instances", ""))
	// The pod is not in pods.yaml, so its node is not known.
	files[podLogs+"instance-manager-gone/instance-manager.log"] = lines(imLine("07:27:00", "Start watching instances", ""))
	// The system log and the spdk_tgt log of node-1 start before the
	// first event. Their lines are not events of the volume.
	files["nodes/node-1.zip"] = nodeZip("node-1", map[string]string{
		"logs/messages":     lines(`2026-11-25T07:20:00.000000+00:00 node-1 kernel: [T100] nvme nvme7: creating 4 I/O queues.`),
		"logs/spdk_tgt.log": lines("[2026-11-25 07:20:00.000000] app.c: 993:spdk_app_start: *NOTICE*: Total cores available: 1"),
	})

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []LateLog{
		{Node: "node-2", Source: event.SourceManager, FirstTime: lastLine("07:24:37.5")},
		{Node: "node-2", Source: event.SourceIM, DataEngine: "v2", FirstTime: lastLine("07:25:00")},
	}
	if !slices.Equal(got.LateLogs, want) {
		t.Errorf("LateLogs =\n%+v\nwant\n%+v", got.LateLogs, want)
	}
}

// A timeline with no event of the volume has no late logs: there is no
// time to compare the start of a log with. The events of a node and of
// the YAML are not events of the volume.
func TestLateLogsWithoutVolumeEvents(t *testing.T) {
	events := []event.Event{
		{Time: lastLine("07:00:00"), Kind: event.KindNode, Source: event.SourceKernel},
		{Time: lastLine("07:33:32"), Kind: event.KindVolume, Source: event.SourceYAML},
	}
	managerFiles := []source.LogFile{{Node: "node-1", FirstTime: lastLine("07:10:00")}}
	if got := lateLogs(events, "v2", managerFiles, nil, nil, nil); got == nil || len(got) != 0 {
		t.Errorf("lateLogs() = %#v, want an empty list that is not nil", got)
	}
}

func TestBuildWithoutLogFiles(t *testing.T) {
	files := testFiles()
	delete(files, logA)
	delete(files, logB)

	got, err := Build(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.LogSources) != 5 || got.Events == nil || len(got.Events) != 0 || got.NodesWithoutLog == nil {
		t.Fatalf("LogSources = %#v, Events = %#v, NodesWithoutLog = %#v; want five sources and lists that are not nil",
			got.LogSources, got.Events, got.NodesWithoutLog)
	}
	// The last source is the YAML, which is not a log.
	for _, logs := range got.LogSources[:4] {
		if logs.Files == nil || len(logs.Files) != 0 {
			t.Errorf("%s files = %#v, want an empty list that is not nil", logs.Source, logs.Files)
		}
	}
	if got.DeviceMapperDevices == nil || len(got.DeviceMapperDevices) != 0 {
		t.Errorf("DeviceMapperDevices = %#v, want an empty list that is not nil", got.DeviceMapperDevices)
	}
}

// openBundle writes the files into a new bundle directory and opens it.
// The file names are paths from the bundle root.
func openBundle(t *testing.T, files map[string]string) *bundle.Bundle {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, "supportbundle_test", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := bundle.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}
