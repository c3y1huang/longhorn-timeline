package resolve

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// testFiles holds two volumes. The name of the first is contained in the
// name of the second, as in a real bundle with a restored volume.
func testFiles() map[string]string {
	return map[string]string{
		crDir + "volumes.yaml":         listYAML(itemYAML("vol-1", "", "node-1"), itemYAML("res-vol-1", "", "node-1")),
		crDir + "engines.yaml":         listYAML(itemYAML("vol-1-e-0", "vol-1", "node-1"), itemYAML("res-vol-1-e-0", "res-vol-1", "node-1")),
		crDir + "enginefrontends.yaml": listYAML(itemYAML("vol-1-ef-0", "vol-1", "node-1"), itemYAML("res-vol-1-ef-0", "res-vol-1", "node-1")),
		crDir + "replicas.yaml": listYAML(
			itemYAML("vol-1-r-bbb", "vol-1", "node-2"),
			itemYAML("res-vol-1-r-ccc", "res-vol-1", "node-3"),
			itemYAML("vol-1-r-aaa", "vol-1", "node-1"),
		),
	}
}

func TestResolve(t *testing.T) {
	v, err := Resolve(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "vol-1" || v.DataEngine != "v2" {
		t.Errorf("volume = %q with data engine %q, want vol-1 with v2", v.Name, v.DataEngine)
	}
	want := []Object{
		{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"},
		{Kind: event.KindEngine, Name: "vol-1-e-0", Node: "node-1"},
		{Kind: event.KindEngineFrontend, Name: "vol-1-ef-0", Node: "node-1"},
		{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-1"},
		{Kind: event.KindReplica, Name: "vol-1-r-bbb", Node: "node-2"},
	}
	if !slices.Equal(v.Objects, want) {
		t.Errorf("Objects =\n%+v\nwant\n%+v", v.Objects, want)
	}
}

func TestResolveWithoutEngineFrontendFile(t *testing.T) {
	files := testFiles()
	delete(files, crDir+"enginefrontends.yaml")

	v, err := Resolve(openBundle(t, files), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Objects) != 4 {
		t.Errorf("got %d objects, want 4: %+v", len(v.Objects), v.Objects)
	}
}

// A volume that is not in the YAML is known by its name only. Its objects
// are still found by their names.
func TestResolveVolumeNotInYAML(t *testing.T) {
	v, err := Resolve(openBundle(t, testFiles()), "vol-2")
	if err != nil {
		t.Fatal(err)
	}
	want := []Object{{Kind: event.KindVolume, Name: "vol-2", NameOnly: true}}
	if v.Name != "vol-2" || !v.NotInYAML || v.DataEngine != "" || !slices.Equal(v.Objects, want) {
		t.Errorf("volume = %+v, want vol-2, not in the YAML, with no data engine and with the objects %+v", v, want)
	}

	wantEngine := Object{Kind: event.KindEngine, Name: "vol-2-e-0", NameOnly: true}
	if got, ok := v.Find("vol-2-e-0"); !ok || got != wantEngine {
		t.Errorf("Find(vol-2-e-0) = %+v, %v, want %+v, true", got, ok, wantEngine)
	}
	if got, ok := v.Find("vol-1-e-0"); ok {
		t.Errorf("Find(vol-1-e-0) = %+v, true; want false for the engine of another volume", got)
	}

	// A volume that is in the YAML does not have the mark.
	inYAML, err := Resolve(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}
	if inYAML.NotInYAML {
		t.Error("vol-1 has NotInYAML set, but it is in the YAML")
	}
}

func TestFind(t *testing.T) {
	v, err := Resolve(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		want   Object
		wantOK bool
	}{
		{"vol-1", Object{Kind: event.KindVolume, Name: "vol-1", Node: "node-1"}, true},
		{"vol-1-r-aaa", Object{Kind: event.KindReplica, Name: "vol-1-r-aaa", Node: "node-1"}, true},

		// Objects that are not in the YAML.
		{"vol-1-r-501dc78a", Object{Kind: event.KindReplica, Name: "vol-1-r-501dc78a", NameOnly: true}, true},
		{"vol-1-e-9", Object{Kind: event.KindEngine, Name: "vol-1-e-9", NameOnly: true}, true},
		{"vol-1-e-1a2b3c4d", Object{Kind: event.KindEngine, Name: "vol-1-e-1a2b3c4d", NameOnly: true}, true},
		{"vol-1-ef-9", Object{Kind: event.KindEngineFrontend, Name: "vol-1-ef-9", NameOnly: true}, true},

		// The restore frontend of an engine. It is an engine frontend,
		// and not the engine.
		{"vol-1-e-0-restore", Object{Kind: event.KindEngineFrontend, Name: "vol-1-e-0-restore", NameOnly: true}, true},
		{"vol-1-e-9-restore", Object{Kind: event.KindEngineFrontend, Name: "vol-1-e-9-restore", NameOnly: true}, true},
		{"res-vol-1-e-0-restore", Object{}, false},
		{"vol-1-e-0-restorex", Object{}, false},
		{"vol-1-e-0-restore-1", Object{}, false},
		{"vol-1-ef-0-restore", Object{}, false},
		{"vol-1-r-501dc78a-restore", Object{}, false},

		// The name of the volume is part of another name.
		{"res-vol-1", Object{}, false},
		{"res-vol-1-r-ccc", Object{}, false},
		{"vol-10-r-aaa", Object{}, false},

		// The name starts like the name of an object, and has more text.
		{"vol-1-r-501dc78a-rebuilding", Object{}, false},
		{"vol-1-r-501dc78an1", Object{}, false},
		{"vol-1-r-deleted", Object{}, false},
		{"vol-1-e-0-snapshot", Object{}, false},
		{"vol-1-e-0n1", Object{}, false},
		{"vol-1-e-", Object{}, false},
	}
	for _, tt := range tests {
		got, ok := v.Find(tt.name)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("Find(%q) = %+v, %v, want %+v, %v", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestMentionedIn(t *testing.T) {
	v, err := Resolve(openBundle(t, testFiles()), "vol-1")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		text string
		want bool
	}{
		{`MountVolume.WaitForAttach succeeded for volume "vol-1"`, true},
		{"Creating new Replica vol-1-r-aaa", true},
		{"Deleted replica vol-1-r-501dc78a.", true},
		{"GET /v1/volumes/vol-1 HTTP/1.1", true},
		{"/dev/mapper/vol-1: File exists", true},
		{"volumeName:kubernetes.io/csi/driver.longhorn.io^vol-1 podName:", true},

		// A name that is built on the name of a replica.
		{"Stopping exposing bdev with nqn nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a-rebuilding", true},
		{"Cleaning up cloning lvol vol-1-r-501dc78a-cloning", true},
		{"Deleting snapshot lvol vol-1-r-501dc78a-snap-snap-0f1e2d3c", true},

		// The restore frontend of an engine.
		{"Created the restore frontend vol-1-e-0-restore", true},

		// The name of the volume is part of another name.
		{"Volume got new owner for res-vol-1", false},
		{"Creating new Replica res-vol-1-r-ccc", false},
		{"Instance vol-10-e-0 is running", false},
		{"Started share-manager-vol-1", false},

		// The name starts like the name of an object, and has more text.
		{"Opened the bdev vol-1-e-0n1", false},

		{"Webhook leader elected: node-2", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := v.MentionedIn(tt.text); got != tt.want {
			t.Errorf("MentionedIn(%q) = %v, want %v", tt.text, got, tt.want)
		}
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

func listYAML(items ...string) string {
	return "apiVersion: v1\nitems:\n" + strings.Join(items, "") + "kind: List\n"
}

func itemYAML(name, volumeName, nodeID string) string {
	return fmt.Sprintf("- metadata:\n    name: %s\n  spec:\n    dataEngine: v2\n    nodeID: %s\n    volumeName: %q\n", name, nodeID, volumeName)
}
