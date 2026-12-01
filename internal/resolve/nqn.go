package resolve

import "strings"

const (
	// LonghornNQN is how the NQN of a Longhorn target starts. An NQN is
	// the name of an NVMe target. A name follows the prefix. See FindNQN
	// for the forms of the name.
	LonghornNQN = "nqn.2023-01.io.longhorn.spdk:"

	// volumeTarget is in front of the volume name when the target is the
	// volume itself.
	volumeTarget = "volume-"
)

// FindNQN returns the Longhorn object that an NQN names. It returns false
// if the object does not belong to the volume.
//
// The NQN is LonghornNQN followed by a name in one of these forms:
//
//	volume-vol-1                          the volume vol-1
//	vol-1-e-0                             an engine
//	vol-1-r-501dc78a                      a replica
//	vol-1-r-501dc78a-snap-snap-0f1e2d3c   a snapshot of a replica
//	vol-1-r-501dc78a-rebuilding           a replica while it is rebuilt
//
// For a name that is built on the name of a replica, FindNQN returns the
// replica, and the snapshot name if there is one. See ObjectInName.
//
// FindNQN compares whole names. It does not look for the volume name
// inside a longer name: a bundle can have the volumes vol-1 and res-vol-1,
// and a device of res-vol-1 does not belong to vol-1.
//
// FindNQN also returns false for an NQN that is not from Longhorn, such as
// the discovery NQN nqn.2014-08.org.nvmexpress.discovery.
func (v *Volume) FindNQN(nqn string) (target Object, snapshot string, ok bool) {
	name, ok := strings.CutPrefix(nqn, LonghornNQN)
	if !ok {
		return Object{}, "", false
	}

	if name == volumeTarget+v.Name {
		name = v.Name
	} else {
		name, snapshot = ObjectInName(name)
	}

	target, ok = v.Find(name)
	if !ok {
		return Object{}, "", false
	}
	return target, snapshot, true
}
