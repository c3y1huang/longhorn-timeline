// Package resolve finds the Longhorn objects that belong to a volume.
package resolve

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// crDir is the directory in the bundle where the Longhorn custom resources are stored.
const crDir = "yamls/namespaced/longhorn-system/longhorn.io/v1beta2/"

// linkedKinds lists the kinds of object that are linked to a volume:
// engines, engine frontends, and replicas.
//
// Longhorn keeps each kind in its own YAML file, and names each object after
// its volume:
//
//	vol-1-e-0          engine of vol-1
//	vol-1-ef-0         engine frontend of vol-1
//	vol-1-r-501dc78a   replica of vol-1
//
// Each row gives the YAML file, and the part of the name that comes right
// after the volume name.
var linkedKinds = []struct {
	kind            event.Kind
	yamlFile        string
	afterVolumeName string
}{
	{kind: event.KindEngine, yamlFile: "engines.yaml", afterVolumeName: "-e-"},
	{kind: event.KindEngineFrontend, yamlFile: "enginefrontends.yaml", afterVolumeName: "-ef-"},
	{kind: event.KindReplica, yamlFile: "replicas.yaml", afterVolumeName: "-r-"},
}

// Object is a volume, or an engine, engine frontend, or replica that is linked to it.
type Object struct {
	Kind event.Kind `json:"kind"` // volume, engine, enginefrontend, or replica
	Name string     `json:"name"` // object name, for example vol-1-e-0
	Node string     `json:"node"` // node the object was on when the bundle was collected

	// NameOnly is true when the object is not in the bundle's YAML.
	// The tool recognized it by its name, so Node is empty.
	NameOnly bool `json:"nameOnly,omitempty"`
}

// Volume is a Longhorn volume together with its objects.
type Volume struct {
	Name       string // volume name
	DataEngine string // v1 or v2

	// Objects lists the volume first, then its engines, engine frontends,
	// and replicas. Within each kind, the objects are sorted by name.
	Objects []Object
}

// Resolve finds a volume in the bundle and returns it with its objects.
//
// It reads the YAML files in the bundle. These show the cluster as it was
// when the bundle was collected, so an object that was deleted earlier is
// not in the result. Use Find to recognize such an object by its name.
//
// Resolve returns an error if the volume is not in the bundle.
func Resolve(b *bundle.Bundle, volumeName string) (*Volume, error) {
	volumes, err := readItems(b, "volumes.yaml")
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(volumes, func(it item) bool { return it.Metadata.Name == volumeName })
	if i < 0 {
		return nil, fmt.Errorf("volume %q is not in the bundle; volumes in the bundle: %s", volumeName, names(volumes))
	}

	v := &Volume{
		Name:       volumeName,
		DataEngine: volumes[i].Spec.DataEngine,
		Objects:    []Object{{Kind: event.KindVolume, Name: volumeName, Node: volumes[i].Spec.NodeID}},
	}
	for _, linked := range linkedKinds {
		items, err := readItems(b, linked.yamlFile)
		if err != nil {
			return nil, err
		}
		var objects []Object
		for _, it := range items {
			if it.Spec.VolumeName == volumeName {
				objects = append(objects, Object{Kind: linked.kind, Name: it.Metadata.Name, Node: it.Spec.NodeID})
			}
		}
		slices.SortFunc(objects, func(x, y Object) int { return strings.Compare(x.Name, y.Name) })
		v.Objects = append(v.Objects, objects...)
	}
	return v, nil
}

// Find returns the object with the given name, and whether it belongs to
// the volume.
//
// An object belongs to the volume in one of two cases:
//   - It is in the bundle's YAML. Find returns it as Resolve recorded it.
//   - It is not in the YAML, but its name starts with the volume name
//     followed by -e-, -ef-, or -r-. This is an object that was deleted
//     before the bundle was collected, such as an old replica. Find returns
//     it with NameOnly set.
func (v *Volume) Find(name string) (Object, bool) {
	for _, o := range v.Objects {
		if o.Name == name {
			return o, true
		}
	}
	for _, linked := range linkedKinds {
		if strings.HasPrefix(name, v.Name+linked.afterVolumeName) {
			return Object{Kind: linked.kind, Name: name, NameOnly: true}, true
		}
	}
	return Object{}, false
}

// objectName matches a word that can be an object name, such as vol-1-r-aaa.
var objectName = regexp.MustCompile(`[a-z0-9]([a-z0-9.-]*[a-z0-9])?`)

// MentionedIn reports whether the text has the name of the volume or of
// one of its objects.
//
// The name must be a whole word. The volume vol-1 is not mentioned in a
// text about res-vol-1 or about vol-10.
func (v *Volume) MentionedIn(text string) bool {
	// Most texts do not have the volume name in them at all. Find that out
	// first, because it costs much less than to split the text into words.
	//
	// This relies on the name of every object of a volume starting with
	// the volume name. That is how Longhorn names engines, engine
	// frontends, and replicas, and it holds for every object in the
	// bundles seen so far.
	if !strings.Contains(text, v.Name) {
		return false
	}
	for _, word := range objectName.FindAllString(text, -1) {
		if _, ok := v.Find(word); ok {
			return true
		}
	}
	return false
}

// item is one object in a YAML file. It has only the fields this package uses.
type item struct {
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		VolumeName string `yaml:"volumeName"`
		NodeID     string `yaml:"nodeID"`
		DataEngine string `yaml:"dataEngine"`
	} `yaml:"spec"`
	Status struct {
		State      string `yaml:"state"`
		Robustness string `yaml:"robustness"`
	} `yaml:"status"`
}

// readItems returns the objects in one YAML file.
//
// If the file does not exist, readItems returns no objects and no error.
// A bundle without V2 volumes may have no enginefrontends.yaml.
func readItems(b *bundle.Bundle, file string) ([]item, error) {
	var list struct {
		Items []item `yaml:"items"`
	}
	err := b.ReadYAML(crDir+file, &list)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func names(items []item) string {
	if len(items) == 0 {
		return "none"
	}
	all := make([]string, len(items))
	for i, it := range items {
		all[i] = it.Metadata.Name
	}
	return strings.Join(all, ", ")
}
