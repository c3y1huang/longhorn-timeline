package render

import (
	"bytes"
	"errors"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/contents"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
)

func testContents() *contents.Contents {
	return &contents.Contents{
		LonghornVersion:   "v1.13.1",
		KubernetesVersion: "v1.37.2+k3s1",
		CollectedAt:       "2026-11-25T07:33:32Z",
		Volumes: []resolve.VolumeSummary{
			{Name: "vol-1", State: "attached", Robustness: "healthy", DataEngine: "v2", Node: "node-1", Engines: 1, EngineFrontends: 1, Replicas: 3},
			{Name: "volume-with-a-long-name", State: "detached", Robustness: "faulted", Engines: 1},
		},
		LogSources: []source.Logs{
			{Source: event.SourceManager, Files: []source.LogFile{
				{Path: "logs/manager-1.log", Node: "node-1", FirstTime: at("07:17:22.459"), LastTime: at("07:33:45.765")},
				{Path: "logs/manager-2.log"},
			}},
			{Source: event.SourceKernel, Files: []source.LogFile{
				{Path: "nodes/node-1.zip/node-1/logs/messages-20250608.xz", Node: "node-1", Skip: "compressed"},
				{Path: "nodes/node-1.zip/node-1/logs/messages", Node: "node-1"},
			}},
		},
	}
}

func TestContentsText(t *testing.T) {
	const want = `Longhorn:    v1.13.1
Kubernetes:  v1.37.2+k3s1
Collected:   2026-11-25T07:33:32Z

VOLUME                   STATE     ROBUSTNESS  DATA ENGINE  NODE    ENGINES  ENGINE FRONTENDS  REPLICAS
vol-1                    attached  healthy     v2           node-1  1        1                 3
volume-with-a-long-name  detached  faulted     -            -       1        0                 0

LOG SOURCE  FILES  SKIPPED
manager     2      0
kernel      2      1

LOG SOURCE  NODE    FIRST LINE                LAST LINE                 FILE
manager     node-1  2026-11-25T07:17:22.459Z  2026-11-25T07:33:45.765Z  logs/manager-1.log
manager     -       -                         -                         logs/manager-2.log
kernel      node-1  -                         -                         nodes/node-1.zip/node-1/logs/messages-20250608.xz (not read: compressed)
kernel      node-1  -                         -                         nodes/node-1.zip/node-1/logs/messages
`
	var out bytes.Buffer
	if err := ContentsText(&out, testContents()); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("ContentsText() =\n%s\nwant\n%s", got, want)
	}
}

// A bundle can have no volumes, no log files, and none of the facts that
// are printed at the top.
func TestContentsTextAlmostEmptyBundle(t *testing.T) {
	const want = `No volumes in this bundle.

LOG SOURCE  FILES  SKIPPED
manager     0      0
kernel      0      0
`
	c := &contents.Contents{
		Volumes: []resolve.VolumeSummary{},
		LogSources: []source.Logs{
			{Source: event.SourceManager, Files: []source.LogFile{}},
			{Source: event.SourceKernel, Files: []source.LogFile{}},
		},
	}
	var out bytes.Buffer
	if err := ContentsText(&out, c); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("ContentsText() =\n%s\nwant\n%s", got, want)
	}
}

func TestContentsTextOnlyOneFact(t *testing.T) {
	c := testContents()
	c.LonghornVersion, c.KubernetesVersion = "", ""
	var out bytes.Buffer
	if err := ContentsText(&out, c); err != nil {
		t.Fatal(err)
	}
	if want := "Collected:   2026-11-25T07:33:32Z\n\nVOLUME "; !bytes.HasPrefix(out.Bytes(), []byte(want)) {
		t.Errorf("ContentsText() =\n%s\nwant it to start with %q", out.String(), want)
	}
}

func TestContentsJSON(t *testing.T) {
	c := testContents()
	c.KubernetesVersion = ""
	c.Volumes = c.Volumes[1:]
	c.LogSources = c.LogSources[1:]

	const want = `{
  "longhornVersion": "v1.13.1",
  "collectedAt": "2026-11-25T07:33:32Z",
  "volumes": [
    {
      "name": "volume-with-a-long-name",
      "state": "detached",
      "robustness": "faulted",
      "dataEngine": "",
      "node": "",
      "engines": 1,
      "engineFrontends": 0,
      "replicas": 0
    }
  ],
  "logSources": [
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
          "node": "node-1"
        }
      ]
    }
  ]
}
`
	var out bytes.Buffer
	if err := ContentsJSON(&out, c); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != want {
		t.Errorf("ContentsJSON() =\n%s\nwant\n%s", got, want)
	}
}

func TestContentsWriteErrorIsReturned(t *testing.T) {
	if err := ContentsText(failingWriter{}, testContents()); !errors.Is(err, errWrite) {
		t.Errorf("ContentsText() error = %v, want %v", err, errWrite)
	}
	if err := ContentsJSON(failingWriter{}, testContents()); !errors.Is(err, errWrite) {
		t.Errorf("ContentsJSON() error = %v, want %v", err, errWrite)
	}
}
