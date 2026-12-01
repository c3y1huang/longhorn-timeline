package timeline

import (
	"archive/zip"
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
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

	if len(got.LogSources) != 2 {
		t.Fatalf("LogSources has %d entries, want 2", len(got.LogSources))
	}
	managerLogs := got.LogSources[0]
	wantFiles := []source.LogFile{{Path: logA, Node: "node-1"}, {Path: logB, Node: "node-2"}}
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
		{"all sources in another order", []event.Source{event.SourceKernel, event.SourceManager}, Sources, []string{"vol-1", "nvme1", "vol-1"}},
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
	want := []NodeWithoutLog{{Node: "node-1", Reason: "no system log"}, {Node: "node-2", Reason: "no system log"}}
	if !slices.Equal(got.NodesWithoutKernelLog, want) {
		t.Errorf("NodesWithoutKernelLog = %v, want %v", got.NodesWithoutKernelLog, want)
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
	wantFiles := []source.LogFile{
		{Path: messagesRotated, Node: "node-1"},
		{Path: messages, Node: "node-1"},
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

	wantWithout := []NodeWithoutLog{
		{Node: "node-2", Reason: "system log not read: compressed"},
		{Node: "node-3", Reason: "no system log"},
	}
	if !slices.Equal(got.NodesWithoutKernelLog, wantWithout) {
		t.Errorf("NodesWithoutKernelLog = %v, want %v", got.NodesWithoutKernelLog, wantWithout)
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
	wantWithout := []NodeWithoutLog{{Node: "node-2", Reason: "no system log"}}
	if !slices.Equal(got.NodesWithoutKernelLog, wantWithout) {
		t.Errorf("NodesWithoutKernelLog = %v, want %v", got.NodesWithoutKernelLog, wantWithout)
	}
}

func TestBuildUnknownVolume(t *testing.T) {
	_, err := Build(openBundle(t, testFiles()), "vol-2")
	if err == nil || !strings.Contains(err.Error(), `"vol-2" is not in the bundle`) {
		t.Errorf("Build() error = %v, want it to say that vol-2 is not in the bundle", err)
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
	if len(got.LogSources) != 2 || got.Events == nil || len(got.Events) != 0 || got.NodesWithoutKernelLog == nil {
		t.Fatalf("LogSources = %#v, Events = %#v, NodesWithoutKernelLog = %#v; want two log sources and lists that are not nil",
			got.LogSources, got.Events, got.NodesWithoutKernelLog)
	}
	for _, logs := range got.LogSources {
		if logs.Files == nil || len(logs.Files) != 0 {
			t.Errorf("%s files = %#v, want an empty list that is not nil", logs.Source, logs.Files)
		}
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
