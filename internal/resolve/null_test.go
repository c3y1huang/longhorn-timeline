package resolve

import (
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// A detached volume and its stopped engine have no node.
// The bundle writes that as nodeID: "null".
func TestResolveDetachedVolumeHasNoNode(t *testing.T) {
	b := openBundle(t, map[string]string{
		crDir + "volumes.yaml":  listYAML(itemYAML("vol-1", "", `"null"`)),
		crDir + "engines.yaml":  listYAML(itemYAML("vol-1-e-0", "vol-1", `"null"`)),
		crDir + "replicas.yaml": listYAML(itemYAML("vol-1-r-aaa", "vol-1", "node-2")),
	})

	v, err := Resolve(b, "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []Object{
		{Kind: event.KindVolume, Name: "vol-1"},
		{Kind: event.KindEngine, Name: "vol-1-e-0"},
		{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-2"},
	}
	if len(v.Objects) != len(want) {
		t.Fatalf("Objects = %+v, want %+v", v.Objects, want)
	}
	for i := range want {
		if v.Objects[i] != want[i] {
			t.Errorf("Objects[%d] = %+v, want %+v", i, v.Objects[i], want[i])
		}
	}
}

// A pod that is not scheduled has no node.
// The bundle writes that as nodeName: "null".
func TestPodNodesPodWithoutNode(t *testing.T) {
	b := openBundle(t, map[string]string{
		podsFile: "items:\n" +
			"- metadata:\n    name: longhorn-manager-aaa\n  spec:\n    nodeName: node-1\n" +
			"- metadata:\n    name: longhorn-manager-bbb\n  spec:\n    nodeName: \"null\"\n",
	})

	nodes, err := PodNodes(b)
	if err != nil {
		t.Fatal(err)
	}
	if nodes["longhorn-manager-aaa"] != "node-1" || nodes["longhorn-manager-bbb"] != "" {
		t.Errorf("PodNodes() = %v, want node-1 for aaa and no node for bbb", nodes)
	}
}
