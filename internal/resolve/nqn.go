package resolve

import (
	"regexp"
	"strings"
)

const (
	// LonghornNQN is how the NQN of a Longhorn target starts. An NQN is
	// the name of an NVMe target. A name follows the prefix. See FindNQN
	// for the forms of the name.
	LonghornNQN = "nqn.2023-01.io.longhorn.spdk:"

	// volumeTarget is in front of the volume name when the target is the
	// volume itself.
	volumeTarget = "volume-"
)

// replicaSnapshot matches the name of a target that is a snapshot of a
// replica:
//
//	vol-1-r-501dc78a-snap-snap-0f1e2d3c
//
// The pattern has two groups:
//  1. The replica name, which ends in -r- and eight hex digits.
//  2. The snapshot name. It often starts with "snap-", and then the
//     target name has "-snap-snap-" in it.
var replicaSnapshot = regexp.MustCompile(`^(.+?-r-[0-9a-f]{8})-snap-(.+)$`)

// FindNQN returns the Longhorn object that an NQN names. It returns false
// if the object does not belong to the volume.
//
// The NQN is LonghornNQN followed by a name in one of these forms:
//
//	volume-vol-1                          the volume vol-1
//	vol-1-e-0                             an engine
//	vol-1-r-501dc78a                      a replica
//	vol-1-r-501dc78a-snap-snap-0f1e2d3c   a snapshot of a replica
//
// For a snapshot of a replica, FindNQN returns the replica and the
// snapshot name.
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
	} else if m := replicaSnapshot.FindStringSubmatch(name); m != nil {
		name, snapshot = m[1], m[2]
	}

	target, ok = v.Find(name)
	if !ok {
		return Object{}, "", false
	}
	return target, snapshot, true
}
