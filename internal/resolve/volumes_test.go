package resolve

import (
	"slices"
	"testing"
)

// volumeYAML is a volume with a status. An empty dataEngine leaves the
// field out, as in a bundle of an old Longhorn version.
func volumeYAML(name, state, robustness, dataEngine, nodeID string) string {
	spec := "    nodeID: " + nodeID + "\n"
	if dataEngine != "" {
		spec = "    dataEngine: " + dataEngine + "\n" + spec
	}
	return "- metadata:\n    name: " + name + "\n  spec:\n" + spec +
		"  status:\n    robustness: " + robustness + "\n    state: " + state + "\n"
}

func TestVolumes(t *testing.T) {
	b := openBundle(t, map[string]string{
		crDir + "volumes.yaml": listYAML(
			volumeYAML("vol-b", "attached", "healthy", "v2", "node-1"),
			volumeYAML("vol-a", "detached", "faulted", "", `"null"`),
		),
		crDir + "engines.yaml": listYAML(
			itemYAML("vol-a-e-0", "vol-a", `"null"`),
			itemYAML("vol-b-e-0", "vol-b", "node-1"),
			itemYAML("vol-b-e-1", "vol-b", "node-2"),
		),
		crDir + "replicas.yaml": listYAML(
			itemYAML("vol-b-r-aaa", "vol-b", "node-1"),
			itemYAML("vol-b-r-bbb", "vol-b", "node-2"),
			itemYAML("vol-b-r-ccc", "vol-b", "node-3"),
		),
		// There is no enginefrontends.yaml.
	})

	got, err := Volumes(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []VolumeSummary{
		{Name: "vol-a", State: "detached", Robustness: "faulted", Engines: 1},
		{Name: "vol-b", State: "attached", Robustness: "healthy", DataEngine: "v2", Node: "node-1", Engines: 2, Replicas: 3},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Volumes() =\n%+v\nwant\n%+v", got, want)
	}
}

// The bundle of a cluster without volumes usually has no volumes.yaml.
// Sometimes it has the file with an empty list.
func TestVolumesWithoutVolumes(t *testing.T) {
	bundles := map[string]map[string]string{
		"no volumes.yaml":    {crDir + "nodes.yaml": listYAML()},
		"empty volumes.yaml": {crDir + "volumes.yaml": "apiVersion: v1\nitems: []\nkind: List\n"},
	}
	for name, files := range bundles {
		got, err := Volumes(openBundle(t, files))
		if err != nil || len(got) != 0 {
			t.Errorf("%s: Volumes() = %+v, %v, want no volumes and no error", name, got, err)
		}
	}
}

func TestLonghornVersion(t *testing.T) {
	setting := func(name, value string) string {
		return "- metadata:\n    name: " + name + "\n  value: " + value + "\n"
	}
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "setting is there",
			files: map[string]string{crDir + "settings.yaml": listYAML(
				setting("backup-target", "nfs://host/path"),
				setting("current-longhorn-version", "v1.13.1"),
			)},
			want: "v1.13.1",
		},
		{
			name:  "setting is not there",
			files: map[string]string{crDir + "settings.yaml": listYAML(setting("backup-target", "nfs://host/path"))},
		},
		{
			name:  "no settings.yaml",
			files: map[string]string{crDir + "nodes.yaml": listYAML()},
		},
	}
	for _, tt := range tests {
		got, err := LonghornVersion(openBundle(t, tt.files))
		if err != nil || got != tt.want {
			t.Errorf("%s: LonghornVersion() = %q, %v, want %q and no error", tt.name, got, err, tt.want)
		}
	}
}
