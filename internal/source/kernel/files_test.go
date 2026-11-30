package kernel

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

func TestLogFiles(t *testing.T) {
	b := openBundle(t, map[string][]string{
		// SUSE, RHEL, Fedora: rotated files have a date.
		"node-a": {"logs/messages", "logs/messages-20250615.xz", "logs/messages-20250608", "logs/dmesg.log", "logs/kubelet.log", "hostinfos/messages"},
		// Debian, Ubuntu: rotated files have a number.
		"node-b": {"logs/syslog.2.gz", "logs/syslog", "logs/syslog.10.gz", "logs/syslog.1", "logs/syslogd.log"},
		// Harvester.
		"node-c": {"logs/kernel.log.1", "logs/kernel.log", "logs/kernel.log.2"},
		// A node without a system log.
		"node-d": {"logs/dmesg.log"},
		// Not seen in a real bundle: a date and a number for one name.
		"node-e": {"logs/messages", "logs/messages.1", "logs/messages-20250608"},
	}, "logs/longhorn-system/longhorn-manager-abcde/messages")

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: "nodes/node-a.zip/node-a/logs/messages-20250608", Node: "node-a"},
		{Path: "nodes/node-a.zip/node-a/logs/messages-20250615.xz", Node: "node-a", Skip: SkipCompressed},
		{Path: "nodes/node-a.zip/node-a/logs/messages", Node: "node-a"},

		{Path: "nodes/node-b.zip/node-b/logs/syslog.10.gz", Node: "node-b", Skip: SkipCompressed},
		{Path: "nodes/node-b.zip/node-b/logs/syslog.2.gz", Node: "node-b", Skip: SkipCompressed},
		{Path: "nodes/node-b.zip/node-b/logs/syslog.1", Node: "node-b"},
		{Path: "nodes/node-b.zip/node-b/logs/syslog", Node: "node-b"},

		{Path: "nodes/node-c.zip/node-c/logs/kernel.log.2", Node: "node-c"},
		{Path: "nodes/node-c.zip/node-c/logs/kernel.log.1", Node: "node-c"},
		{Path: "nodes/node-c.zip/node-c/logs/kernel.log", Node: "node-c"},

		{Path: "nodes/node-e.zip/node-e/logs/messages-20250608", Node: "node-e"},
		{Path: "nodes/node-e.zip/node-e/logs/messages.1", Node: "node-e"},
		{Path: "nodes/node-e.zip/node-e/logs/messages", Node: "node-e"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%s\nwant\n%s", describe(got), describe(want))
	}
}

func TestLogFilesWithoutSystemLogs(t *testing.T) {
	b := openBundle(t, map[string][]string{"node-a": {"logs/dmesg.log"}}, "yamls/cluster.yaml")

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("LogFiles() =\n%s\nwant no files", describe(got))
	}
}

func TestLogFilesTimeFormat(t *testing.T) {
	const (
		iso         = "2026-11-25T07:25:17.548123+00:00 node-a kernel: [T1234] nvme nvme1: creating 2 I/O queues.\n"
		traditional = "Nov 25 07:25:17 node-a kernel: nvme nvme1: creating 2 I/O queues.\n"
		journald    = "Nov 25 07:25:17.548123 node-b kernel: nvme nvme1: creating 2 I/O queues.\n"
	)
	b := openBundleWithText(t, map[string]map[string]string{
		"node-a": {
			"logs/messages-20250608":    traditional + traditional,
			"logs/messages-20250615.xz": "not text",
			// Only the first line counts.
			"logs/messages": iso + traditional,
		},
		"node-b": {
			"logs/kernel.log.1": "",
			"logs/kernel.log":   journald,
		},
	})

	got, err := LogFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogFile{
		{Path: "nodes/node-a.zip/node-a/logs/messages-20250608", Node: "node-a", Skip: SkipTimeFormat},
		{Path: "nodes/node-a.zip/node-a/logs/messages-20250615.xz", Node: "node-a", Skip: SkipCompressed},
		{Path: "nodes/node-a.zip/node-a/logs/messages", Node: "node-a"},

		{Path: "nodes/node-b.zip/node-b/logs/kernel.log.1", Node: "node-b"},
		{Path: "nodes/node-b.zip/node-b/logs/kernel.log", Node: "node-b", Skip: SkipTimeFormat},
	}
	if !slices.Equal(got, want) {
		t.Errorf("LogFiles() =\n%s\nwant\n%s", describe(got), describe(want))
	}
}

func describe(files []LogFile) string {
	var out bytes.Buffer
	for _, f := range files {
		out.WriteString("  " + f.Path)
		if f.Skip != "" {
			out.WriteString("  (" + string(f.Skip) + ")")
		}
		out.WriteString("\n")
	}
	return out.String()
}

// openBundle makes a bundle directory and opens it.
//
// nodeFiles gives the files of each node zip, as paths inside the node's
// directory. otherFiles are paths from the bundle root. All files are empty.
func openBundle(t *testing.T, nodeFiles map[string][]string, otherFiles ...string) *bundle.Bundle {
	t.Helper()
	withText := map[string]map[string]string{}
	for node, files := range nodeFiles {
		withText[node] = map[string]string{}
		for _, file := range files {
			withText[node][file] = ""
		}
	}
	return openBundleWithText(t, withText, otherFiles...)
}

// openBundleWithText makes a bundle directory and opens it.
//
// nodeFiles gives the files of each node zip. It maps a path inside the
// node's directory to the text of the file. otherFiles are paths from the
// bundle root. Those files are empty.
func openBundleWithText(t *testing.T, nodeFiles map[string]map[string]string, otherFiles ...string) *bundle.Bundle {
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

	for node, files := range nodeFiles {
		var content bytes.Buffer
		zw := zip.NewWriter(&content)
		for file, text := range files {
			w, err := zw.Create(node + "/" + file)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(text)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		write("nodes/"+node+".zip", content.Bytes())
	}
	for _, file := range otherFiles {
		write(file, nil)
	}

	b, err := bundle.Open(filepath.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}
