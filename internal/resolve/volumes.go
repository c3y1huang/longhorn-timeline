package resolve

import (
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// versionSetting is the Longhorn setting that holds the Longhorn version.
const versionSetting = "current-longhorn-version"

// VolumeSummary describes one volume as it was when the bundle was collected.
type VolumeSummary struct {
	Name       string `json:"name"`
	State      string `json:"state"`      // attached, detached, attaching, or detaching
	Robustness string `json:"robustness"` // healthy, degraded, faulted, or unknown
	DataEngine string `json:"dataEngine"` // v1 or v2, or empty if the bundle does not say
	Node       string `json:"node"`       // node the volume is attached to, or empty

	// The number of objects that are linked to the volume.
	Engines         int `json:"engines"`
	EngineFrontends int `json:"engineFrontends"`
	Replicas        int `json:"replicas"`
}

// Volumes returns every volume in the bundle, sorted by name.
//
// It reads each YAML file once, so it stays fast for a bundle with many
// volumes.
//
// A cluster without volumes has no volumes.yaml in its bundle. Volumes then
// returns no volumes and no error.
func Volumes(b *bundle.Bundle) ([]VolumeSummary, error) {
	items, err := readItems(b, "volumes.yaml")
	if err != nil {
		return nil, err
	}

	// count[kind][volume] is the number of objects of that kind that are
	// linked to the volume.
	count := map[event.Kind]map[string]int{}
	for _, linked := range linkedKinds {
		objects, err := readItems(b, linked.yamlFile)
		if err != nil {
			return nil, err
		}
		count[linked.kind] = map[string]int{}
		for _, o := range objects {
			count[linked.kind][o.Spec.VolumeName]++
		}
	}

	volumes := make([]VolumeSummary, 0, len(items))
	for _, it := range items {
		name := it.Metadata.Name
		volumes = append(volumes, VolumeSummary{
			Name:            name,
			State:           it.Status.State,
			Robustness:      it.Status.Robustness,
			DataEngine:      it.Spec.DataEngine,
			Node:            it.Spec.NodeID,
			Engines:         count[event.KindEngine][name],
			EngineFrontends: count[event.KindEngineFrontend][name],
			Replicas:        count[event.KindReplica][name],
		})
	}
	slices.SortFunc(volumes, func(x, y VolumeSummary) int { return strings.Compare(x.Name, y.Name) })
	return volumes, nil
}

// LonghornVersion returns the Longhorn version of the cluster, for example
// v1.13.1. Longhorn keeps it in a setting.
//
// It returns an empty string, and no error, if the bundle does not have
// the setting.
func LonghornVersion(b *bundle.Bundle) (string, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Value string `yaml:"value"`
		} `yaml:"items"`
	}
	err := b.ReadYAML(crDir+"settings.yaml", &list)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	for _, setting := range list.Items {
		if setting.Metadata.Name == versionSetting {
			return setting.Value, nil
		}
	}
	return "", nil
}
