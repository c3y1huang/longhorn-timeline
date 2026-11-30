package timeline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

const (
	crDir = "yamls/namespaced/longhorn-system/longhorn.io/v1beta2/"

	logA = "logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log"
	logB = "logs/longhorn-system/longhorn-manager-bbb/longhorn-manager.log"

	ownerLine    = `2026-11-25T07:24:36.100Z time="2026-11-25T07:24:36.1Z" level=info msg="Volume got new owner node-1" owner= state= volume=vol-1`
	replicaLine  = `2026-11-25T07:24:38.000Z time="2026-11-25T07:24:38Z" level=info msg="Instance vol-1-r-aaa state is updated from stopped to running" instance=vol-1-r-aaa`
	engineLine   = `2026-11-25T07:24:39.000Z time="2026-11-25T07:24:39Z" level=info msg="Instance vol-1-e-0 state is updated from stopped to running" instance=vol-1-e-0`
	progressLine = `2026-11-25T07:24:36.200Z time="2026-11-25T07:24:36.2Z" level=info msg="Creating new Replica" replica=vol-1-r-aaa volume=vol-1`
	otherVolLine = `2026-11-25T07:24:36.300Z time="2026-11-25T07:24:36.3Z" level=info msg="Volume got new owner node-1" owner= state= volume=res-vol-1`
	httpLine     = `2026-11-25T07:24:37.000Z 10.42.0.1 - - [25/Nov/2026:07:24:37 +0000] "GET /v1/volumes/vol-1 HTTP/1.1" 200 4096`
	unrelated    = `2026-11-25T07:24:37.500Z time="2026-11-25T07:24:37.5Z" level=info msg="Webhook leader elected: node-2"`
)

// testFiles is a bundle with two volumes and two longhorn-manager logs.
func testFiles() map[string]string {
	return map[string]string{
		crDir + "volumes.yaml":  "items:\n" + itemYAML("vol-1", "", "node-1") + itemYAML("res-vol-1", "", "node-1"),
		crDir + "engines.yaml":  "items:\n" + itemYAML("vol-1-e-0", "vol-1", "node-1"),
		crDir + "replicas.yaml": "items:\n" + itemYAML("vol-1-r-aaa", "vol-1", "node-2"),
		"yamls/namespaced/longhorn-system/v1/pods.yaml": "items:\n" +
			"- metadata:\n    name: longhorn-manager-aaa\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    name: longhorn-manager-bbb\n  spec:\n    nodeName: node-2\n",
		logA: strings.Join([]string{ownerLine, progressLine, otherVolLine, httpLine, engineLine}, "\n") + "\n",
		logB: strings.Join([]string{replicaLine, unrelated}, "\n") + "\n",
	}
}

func itemYAML(name, volumeName, nodeID string) string {
	return "- metadata:\n    name: " + name + "\n  spec:\n    dataEngine: v2\n    nodeID: " + nodeID + "\n    volumeName: \"" + volumeName + "\"\n"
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
	if want := []string{logA, logB}; !slices.Equal(got.LogFiles, want) {
		t.Errorf("LogFiles = %v, want %v", got.LogFiles, want)
	}
	// The progress line and the HTTP line mention vol-1 but are not events.
	if got.LinesLeftOut != 2 {
		t.Errorf("LinesLeftOut = %d, want 2", got.LinesLeftOut)
	}

	// The events come from two files and are in time order.
	type row struct {
		object, node, file string
		line               int
		raw                string
	}
	want := []row{
		{"vol-1", "node-1", logA, 1, ownerLine},
		{"vol-1-r-aaa", "node-2", logB, 1, replicaLine},
		{"vol-1-e-0", "node-1", logA, 5, engineLine},
	}
	var rows []row
	for _, e := range got.Events {
		rows = append(rows, row{e.Object, e.Node, e.File, e.Line, e.Raw})
	}
	if !slices.Equal(rows, want) {
		t.Errorf("Events =\n%+v\nwant\n%+v", rows, want)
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
	if got.LogFiles == nil || len(got.LogFiles) != 0 || got.Events == nil || len(got.Events) != 0 {
		t.Errorf("LogFiles = %#v, Events = %#v, want two empty lists that are not nil", got.LogFiles, got.Events)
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
