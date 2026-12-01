package contents

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
)

const (
	crDir      = "yamls/namespaced/longhorn-system/longhorn.io/v1beta2/"
	podsFile   = "yamls/namespaced/longhorn-system/v1/pods.yaml"
	managerLog = "logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log"

	podsYAML = "items:\n- metadata:\n    name: longhorn-manager-aaa\n  spec:\n    nodeName: node-1\n" +
		"- metadata:\n    labels:\n      longhorn.io/data-engine: v2\n    name: instance-manager-bbb\n  spec:\n    nodeName: node-1\n"
	imPodLog = "logs/longhorn-system/instance-manager-bbb/instance-manager.log"
)

func TestBuild(t *testing.T) {
	b := openBundle(t, map[string]string{
		"metadata.yaml":         "bundlename: test\nbundleversion: 0.1.0\nkubernetesversion: v1.37.2+k3s1\nbundlecreatedat: \"2026-11-25T07:33:32Z\"\n",
		crDir + "settings.yaml": "items:\n- metadata:\n    name: current-longhorn-version\n  value: v1.13.1\n",
		crDir + "volumes.yaml": "items:\n- metadata:\n    name: vol-1\n  spec:\n    dataEngine: v2\n    nodeID: node-1\n" +
			"  status:\n    robustness: healthy\n    state: attached\n",
		crDir + "engines.yaml": "items:\n- metadata:\n    name: vol-1-e-0\n  spec:\n    volumeName: vol-1\n",
		podsFile:               podsYAML,
		// The second line has the earliest time of the file.
		managerLog: "2026-11-25T07:20:05.000Z time=\"2026-11-25T07:20:05Z\" level=info msg=\"Starting\"\n" +
			"2026-11-25T07:20:01.000Z time=\"2026-11-25T07:20:01Z\" level=info msg=\"Listening\"\n" +
			"a line with no time\n" +
			"2026-11-25T07:33:40.500Z time=\"2026-11-25T07:33:40.5Z\" level=info msg=\"Stopping\"\n",
		imPodLog: "",
	}, map[string][]string{
		"node-1": {"logs/messages", "logs/messages-20250608.xz", "logs/dmesg.log", "logs/instance-manager-v2.log", "logs/spdk_tgt.log"},
	})

	got, err := Build(b)
	if err != nil {
		t.Fatal(err)
	}
	want := &Contents{
		LonghornVersion:   "v1.13.1",
		KubernetesVersion: "v1.37.2+k3s1",
		CollectedAt:       "2026-11-25T07:33:32Z",
		Volumes: []resolve.VolumeSummary{
			{Name: "vol-1", State: "attached", Robustness: "healthy", DataEngine: "v2", Node: "node-1", Engines: 1},
		},
		LogSources: []source.Logs{
			// A file with no line that has a time, and a file that the
			// tool does not read, have no times.
			{Source: event.SourceManager, Files: []source.LogFile{
				{
					Path: managerLog, Node: "node-1",
					FirstTime: time.Date(2026, 11, 25, 7, 20, 1, 0, time.UTC),
					LastTime:  time.Date(2026, 11, 25, 7, 33, 40, 500000000, time.UTC),
				},
			}},
			{Source: event.SourceKernel, Files: []source.LogFile{
				{Path: "nodes/node-1.zip/node-1/logs/messages-20250608.xz", Node: "node-1", Skip: "compressed"},
				{Path: "nodes/node-1.zip/node-1/logs/messages", Node: "node-1"},
			}},
			{Source: event.SourceIM, Files: []source.LogFile{
				{Path: "nodes/node-1.zip/node-1/logs/instance-manager-v2.log", Node: "node-1"},
				{Path: imPodLog, Node: "node-1", Skip: "node file read instead"},
			}},
			{Source: event.SourceSPDK, Files: []source.LogFile{
				{Path: "nodes/node-1.zip/node-1/logs/spdk_tgt.log", Node: "node-1"},
			}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Build() =\n%+v\nwant\n%+v", got, want)
	}
}

// A bundle with almost nothing in it still gives a result.
// Its lists are empty, and not nil.
func TestBuildBundleWithoutVolumesAndLogs(t *testing.T) {
	got, err := Build(openBundle(t, map[string]string{podsFile: podsYAML}, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := &Contents{
		Volumes: []resolve.VolumeSummary{},
		LogSources: []source.Logs{
			{Source: event.SourceManager, Files: []source.LogFile{}},
			{Source: event.SourceKernel, Files: []source.LogFile{}},
			{Source: event.SourceIM, Files: []source.LogFile{}},
			{Source: event.SourceSPDK, Files: []source.LogFile{}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Build() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestBuildBadMetadata(t *testing.T) {
	b := openBundle(t, map[string]string{"metadata.yaml": "bundlename: [unclosed", podsFile: podsYAML}, nil)
	if _, err := Build(b); err == nil {
		t.Error("Build() returned no error for a metadata.yaml that is not YAML")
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
