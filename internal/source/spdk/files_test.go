package spdk

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

func nodeLog(node, name string) string {
	return "nodes/" + node + ".zip/" + node + "/logs/" + name
}

func TestLogFiles(t *testing.T) {
	b := openBundle(t, map[string]string{
		"logs/longhorn-system/instance-manager-aaa2/instance-manager.log": "",
	}, map[string][]string{
		"node-2": {"logs/spdk_tgt.log"},
		"node-1": {"logs/spdk_tgt.log", "logs/instance-manager-v2.log", "logs/messages"},
		"node-3": {"logs/messages"},
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: nodeLog("node-1", "spdk_tgt.log"), Node: "node-1"},
		{Path: nodeLog("node-2", "spdk_tgt.log"), Node: "node-2"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%+v\nwant\n%+v", got, want)
	}
}

// The old files of a node are read before the newest one, with the oldest
// file first.
func TestLogFilesOldFiles(t *testing.T) {
	b := openBundle(t, nil, map[string][]string{
		"node-1": {"logs/spdk_tgt.log", "logs/spdk_tgt.log.1", "logs/spdk_tgt.log.2", "logs/spdk_tgt.log.bak"},
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: nodeLog("node-1", "spdk_tgt.log.2"), Node: "node-1"},
		{Path: nodeLog("node-1", "spdk_tgt.log.1"), Node: "node-1"},
		{Path: nodeLog("node-1", "spdk_tgt.log"), Node: "node-1"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%+v\nwant\n%+v", got, want)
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

	// The directory exists also when the bundle has no file outside the
	// node zips.
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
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
