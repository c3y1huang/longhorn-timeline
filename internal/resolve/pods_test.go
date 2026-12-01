package resolve

import (
	"errors"
	"io/fs"
	"maps"
	"testing"
)

func TestPodNodes(t *testing.T) {
	b := openBundle(t, map[string]string{
		podsFile: "items:\n" +
			"- metadata:\n    name: longhorn-manager-aaa\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    name: instance-manager-bbb\n  spec:\n    nodeName: node-2\n",
	})

	got, err := PodNodes(b)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"longhorn-manager-aaa": "node-1", "instance-manager-bbb": "node-2"}
	if !maps.Equal(got, want) {
		t.Errorf("PodNodes() = %v, want %v", got, want)
	}
}

func TestPodNodesWithoutPodsFile(t *testing.T) {
	b := openBundle(t, map[string]string{crDir + "volumes.yaml": listYAML()})

	if _, err := PodNodes(b); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("PodNodes() error = %v, want fs.ErrNotExist", err)
	}
}

func TestPodDataEngines(t *testing.T) {
	b := openBundle(t, map[string]string{
		podsFile: "items:\n" +
			"- metadata:\n    labels:\n      app: longhorn-manager\n    name: longhorn-manager-aaa\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    labels:\n      longhorn.io/component: instance-manager\n      longhorn.io/data-engine: v1\n    name: instance-manager-bbb\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    labels:\n      longhorn.io/data-engine: v2\n    name: instance-manager-ccc\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    name: csi-attacher-ddd\n  spec:\n    nodeName: node-2\n",
	})

	got, err := PodDataEngines(b)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"instance-manager-bbb": "v1", "instance-manager-ccc": "v2"}
	if !maps.Equal(got, want) {
		t.Errorf("PodDataEngines() = %v, want %v", got, want)
	}
}

func TestPodDataEnginesWithoutPodsFile(t *testing.T) {
	b := openBundle(t, map[string]string{crDir + "volumes.yaml": listYAML()})

	if _, err := PodDataEngines(b); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("PodDataEngines() error = %v, want fs.ErrNotExist", err)
	}
}
