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
