package manager

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

func TestLogFiles(t *testing.T) {
	b := openBundle(t, map[string]string{
		"logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log":               "",
		"logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log.1":             "",
		"logs/longhorn-system/longhorn-manager-aaa/pre-pull-share-manager-image.log":   "",
		"logs/longhorn-system/longhorn-manager-bbb/longhorn-manager.log":               "",
		"logs/longhorn-system/longhorn-global-manager-ccc/longhorn-global-manager.log": "",
		"logs/kube-system/longhorn-manager-ddd/longhorn-manager.log":                   "",
		"yamls/namespaced/longhorn-system/v1/pods.yaml": "items:\n" +
			"- metadata:\n    name: longhorn-manager-aaa\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    name: instance-manager-eee\n  spec:\n    nodeName: node-2\n",
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: "logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log", Pod: "longhorn-manager-aaa", Node: "node-1"},
		{Path: "logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log.1", Pod: "longhorn-manager-aaa", Node: "node-1"},
		// This pod is not in pods.yaml, so its node is not known.
		{Path: "logs/longhorn-system/longhorn-manager-bbb/longhorn-manager.log", Pod: "longhorn-manager-bbb"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestLogFilesWithoutPodsFile(t *testing.T) {
	b := openBundle(t, map[string]string{
		"logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log": "",
	})
	if _, err := LogFiles(b); err == nil {
		t.Error("LogFiles() returned no error for a bundle without pods.yaml")
	}
}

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
