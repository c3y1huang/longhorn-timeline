package instancemanager

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

const podsFile = "yamls/namespaced/longhorn-system/v1/pods.yaml"

func podYAML(name, node, dataEngine string) string {
	labels := ""
	if dataEngine != "" {
		labels = "    labels:\n      longhorn.io/data-engine: " + dataEngine + "\n"
	}
	return "- metadata:\n" + labels + "    name: " + name + "\n  spec:\n    nodeName: " + node + "\n"
}

func podLog(pod string) string {
	return "logs/longhorn-system/" + pod + "/instance-manager.log"
}

func nodeLog(node, name string) string {
	return "nodes/" + node + ".zip/" + node + "/logs/" + name
}

// As in a real bundle: each node has an instance-manager for the v1 data
// engine and one for the v2 data engine. Only the v2 one has a node file.
func TestLogFiles(t *testing.T) {
	b := openBundle(t, map[string]string{
		podsFile: "items:\n" +
			podYAML("instance-manager-aaa1", "node-1", "v1") +
			podYAML("instance-manager-aaa2", "node-1", "v2") +
			podYAML("instance-manager-bbb1", "node-2", "v1") +
			podYAML("instance-manager-bbb2", "node-2", "v2") +
			podYAML("longhorn-manager-ccc", "node-1", ""),
		podLog("instance-manager-aaa1"):                                  "",
		podLog("instance-manager-aaa2"):                                  "",
		podLog("instance-manager-bbb1"):                                  "",
		podLog("instance-manager-bbb2"):                                  "",
		"logs/longhorn-system/longhorn-manager-ccc/longhorn-manager.log": "",
	}, map[string][]string{
		"node-1": {"logs/instance-manager-v2.log", "logs/spdk_tgt.log", "logs/messages"},
		"node-2": {"logs/instance-manager-v2.log"},
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: podLog("instance-manager-aaa1"), Node: "node-1", DataEngine: "v1", Pod: "instance-manager-aaa1"},
		{Path: nodeLog("node-1", "instance-manager-v2.log"), Node: "node-1", DataEngine: "v2"},
		{Path: podLog("instance-manager-aaa2"), Node: "node-1", DataEngine: "v2", Pod: "instance-manager-aaa2", Skip: SkipNodeFileRead},
		{Path: podLog("instance-manager-bbb1"), Node: "node-2", DataEngine: "v1", Pod: "instance-manager-bbb1"},
		{Path: nodeLog("node-2", "instance-manager-v2.log"), Node: "node-2", DataEngine: "v2"},
		{Path: podLog("instance-manager-bbb2"), Node: "node-2", DataEngine: "v2", Pod: "instance-manager-bbb2", Skip: SkipNodeFileRead},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%+v\nwant\n%+v", got, want)
	}
}

// The old files of a node are read before the newest one, with the oldest
// file first.
func TestLogFilesOldNodeFiles(t *testing.T) {
	b := openBundle(t, map[string]string{podsFile: "items: []\n"}, map[string][]string{
		"node-1": {"logs/instance-manager-v2.log", "logs/instance-manager-v2.log.1", "logs/instance-manager-v2.log.2", "logs/instance-manager-v2.log.bak"},
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: nodeLog("node-1", "instance-manager-v2.log.2"), Node: "node-1", DataEngine: "v2"},
		{Path: nodeLog("node-1", "instance-manager-v2.log.1"), Node: "node-1", DataEngine: "v2"},
		{Path: nodeLog("node-1", "instance-manager-v2.log"), Node: "node-1", DataEngine: "v2"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%+v\nwant\n%+v", got, want)
	}
}

// The tool reads a pod log when it cannot tell that a node file has the
// same lines.
func TestLogFilesPodLogIsRead(t *testing.T) {
	b := openBundle(t, map[string]string{
		podsFile: "items:\n" +
			podYAML("instance-manager-aaa2", "node-1", "v2") +
			podYAML("instance-manager-bbb2", "node-2", "v2") +
			podYAML("instance-manager-ccc2", "node-3", ""),
		podLog("instance-manager-aaa2"): "",
		podLog("instance-manager-bbb2"): "",
		podLog("instance-manager-ccc2"): "",
		podLog("instance-manager-gone"): "",
	}, map[string][]string{
		"node-1": {"logs/instance-manager-v2.log"},
		"node-2": {"logs/messages"},
		"node-3": {"logs/instance-manager-v2.log"},
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		// The pod is not in pods.yaml, so its node and data engine are
		// not known.
		{Path: podLog("instance-manager-gone"), Pod: "instance-manager-gone"},

		{Path: nodeLog("node-1", "instance-manager-v2.log"), Node: "node-1", DataEngine: "v2"},
		{Path: podLog("instance-manager-aaa2"), Node: "node-1", DataEngine: "v2", Pod: "instance-manager-aaa2", Skip: SkipNodeFileRead},

		// The node has no node file.
		{Path: podLog("instance-manager-bbb2"), Node: "node-2", DataEngine: "v2", Pod: "instance-manager-bbb2"},

		// The pod has no data engine in pods.yaml.
		{Path: podLog("instance-manager-ccc2"), Node: "node-3", Pod: "instance-manager-ccc2"},
		{Path: nodeLog("node-3", "instance-manager-v2.log"), Node: "node-3", DataEngine: "v2"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestLogFilesWithoutPodsFile(t *testing.T) {
	b := openBundle(t, map[string]string{podLog("instance-manager-aaa1"): ""}, nil)
	if _, err := LogFiles(b); err == nil {
		t.Error("LogFiles() returned no error for a bundle without pods.yaml")
	}
}

// openBundle makes a bundle directory and opens it.
//
// files maps a path from the bundle root to the text of the file.
// nodeFiles gives the files of each node zip, as paths inside the node's
// directory. Those files are empty.
func openBundle(t *testing.T, files map[string]string, nodeFiles map[string][]string) *bundle.Bundle {
	t.Helper()
	root := filepath.Join(t.TempDir(), "supportbundle_test")

	write := func(name string, content []byte) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for name, content := range files {
		write(name, []byte(content))
	}
	for node, names := range nodeFiles {
		var content bytes.Buffer
		zw := zip.NewWriter(&content)
		for _, name := range names {
			if _, err := zw.Create(node + "/" + name); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		write("nodes/"+node+".zip", content.Bytes())
	}

	b, err := bundle.Open(filepath.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}
