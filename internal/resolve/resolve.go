// Package resolve finds the Longhorn objects that belong to a volume.
package resolve

import (
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// crDir is the directory in the bundle where the Longhorn custom resources are stored.
const crDir = "yamls/namespaced/longhorn-system/longhorn.io/v1beta2/"

// VolumesFile is the path of the YAML file of the volumes in the bundle.
const VolumesFile = crDir + "volumes.yaml"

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
// Each row gives the YAML file, the part of the name that comes right
// after the volume name, and what the rest of the name looks like: a
// number or a short ID for an engine and an engine frontend, and an ID of
// eight hex digits for a replica.
var linkedKinds = []struct {
	kind            event.Kind
	yamlFile        string
	afterVolumeName string
	restOfName      *regexp.Regexp
}{
	{kind: event.KindEngine, yamlFile: "engines.yaml", afterVolumeName: "-e-", restOfName: regexp.MustCompile(`^[0-9a-f]+$`)},
	{kind: event.KindEngineFrontend, yamlFile: "enginefrontends.yaml", afterVolumeName: "-ef-", restOfName: regexp.MustCompile(`^[0-9a-f]+$`)},
	{kind: event.KindReplica, yamlFile: "replicas.yaml", afterVolumeName: "-r-", restOfName: regexp.MustCompile(`^[0-9a-f]{8}$`)},
}

// restoreFrontend matches the name of a restore frontend after the volume
// name. A restore frontend is the engine frontend that an instance-manager
// makes for the time of a backup restore. Its name is the name of the
// engine and "-restore":
//
//	vol-1-e-0-restore   restore frontend of the engine vol-1-e-0
//
// A restore frontend is never in the YAML of the bundle: Longhorn has no
// custom resource for it.
var restoreFrontend = regexp.MustCompile(`^-e-[0-9a-f]+-restore$`)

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
	DataEngine string // v1 or v2; empty if the bundle does not say

	// State and Robustness are the status of the volume when the bundle
	// was collected, for example attached and healthy. They are empty if
	// the YAML does not say them.
	State      string
	Robustness string

	// NotInYAML says that the YAML of the bundle does not have the
	// volume, for example because it was deleted before the bundle was
	// collected. The volume is then known by its name only: it has no
	// data engine, and Objects has only the volume itself. Find still
	// recognizes its engines, engine frontends, and replicas by their
	// names.
	NotInYAML bool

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
// A volume that is not in the YAML is not an error: the logs can still
// have its lines. Resolve returns it with NotInYAML set. The caller must
// find out whether the logs mention the name at all, because a name with
// a typing mistake looks the same here.
func Resolve(b *bundle.Bundle, volumeName string) (*Volume, error) {
	volumes, err := readItems(b, "volumes.yaml")
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(volumes, func(it item) bool { return it.Metadata.Name == volumeName })
	if i < 0 {
		return &Volume{
			Name:      volumeName,
			NotInYAML: true,
			Objects:   []Object{{Kind: event.KindVolume, Name: volumeName, NameOnly: true}},
		}, nil
	}

	v := &Volume{
		Name:       volumeName,
		DataEngine: volumes[i].Spec.DataEngine,
		State:      volumes[i].Status.State,
		Robustness: volumes[i].Status.Robustness,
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
// An object belongs to the volume in one of three cases:
//   - It is in the bundle's YAML. Find returns it as Resolve recorded it.
//   - It is not in the YAML, but it has the name of an object of the
//     volume: the volume name, then -e-, -ef-, or -r-, then a number or an
//     ID. See linkedKinds. This is an object that was deleted before the
//     bundle was collected, such as an old replica. Find returns it with
//     NameOnly set.
//   - It has the name of the restore frontend of an engine of the volume,
//     such as vol-1-e-0-restore. See restoreFrontend. Find returns it as
//     an engine frontend with NameOnly set.
//
// Find compares whole names. A name with more text after it, such as
// vol-1-r-501dc78a-rebuilding or vol-1-e-0n1, is not the name of an
// object. Use ObjectInName to take such a name apart first.
func (v *Volume) Find(name string) (Object, bool) {
	for _, o := range v.Objects {
		if o.Name == name {
			return o, true
		}
	}
	for _, linked := range linkedKinds {
		rest, ok := strings.CutPrefix(name, v.Name+linked.afterVolumeName)
		if ok && linked.restOfName.MatchString(rest) {
			return Object{Kind: linked.kind, Name: name, NameOnly: true}, true
		}
	}
	if rest, ok := strings.CutPrefix(name, v.Name); ok && restoreFrontend.MatchString(rest) {
		return Object{Kind: event.KindEngineFrontend, Name: name, NameOnly: true}, true
	}
	return Object{}, false
}

// nameOnReplica matches a name that is built on the name of a replica. It
// has two groups: the replica name, and the snapshot name if there is one.
var nameOnReplica = regexp.MustCompile(`^(.+?-r-[0-9a-f]{8})(?:-snap-(.+)|-rebuilding|-cloning)$`)

// ObjectInName returns the name of the Longhorn object that a longer name
// is built on. Longhorn gives such names to the things that belong to an
// object, for example to the NVMe target of a snapshot.
//
// It knows these forms:
//
//	vol-1-r-501dc78a-snap-snap-0f1e2d3c   a snapshot of a replica
//	vol-1-r-501dc78a-rebuilding           a replica while it is rebuilt
//	vol-1-r-501dc78a-cloning              a replica while it is cloned
//
// For a snapshot of a replica, it also returns the snapshot name. The
// snapshot name often starts with "snap-", and then the longer name has
// "-snap-snap-" in it.
//
// ObjectInName returns any other name as it is. That includes the names of
// the parts of a volume with erasure coding, such as shard-vol-1-0: the
// tool does not know these objects yet. A new form belongs here.
func ObjectInName(name string) (object, snapshot string) {
	if m := nameOnReplica.FindStringSubmatch(name); m != nil {
		return m[1], m[2]
	}
	return name, ""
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
		name, _ := ObjectInName(word)
		if _, ok := v.Find(name); ok {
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
