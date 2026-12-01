package spdk

import (
	"regexp"
	"strings"

	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// name matches a word that can be a name in a message: an NQN, or the name
// of a bdev. A bdev is a block device inside spdk_tgt.
var name = regexp.MustCompile(`[a-z0-9][a-z0-9.:/-]*[a-z0-9]`)

// namespaceSuffix matches the end of the name of a bdev that spdk_tgt made
// for an NVMe target that it connected to. spdk_tgt names such a bdev
// after the target, and adds "n" and the number of the namespace, as in
// vol-1-r-501dc78an1.
var namespaceSuffix = regexp.MustCompile(`n\d+$`)

// Mentions reports whether the message of a line names the volume or one
// of its objects.
//
// A message names an object in one of two ways:
//
//   - With the NQN of a Longhorn target. See resolve.FindNQN.
//   - With the name of a bdev. See findBdev.
//
// Mentions does not know the names of the parts of a volume with erasure
// coding, such as shard-vol-1-0 and vol-1-ec. See resolve.ObjectInName.
func Mentions(message string, v *resolve.Volume) bool {
	// Most messages do not have the volume name in them at all. See
	// resolve.MentionedIn for why this check is safe.
	if !strings.Contains(message, v.Name) {
		return false
	}
	for _, word := range name.FindAllString(message, -1) {
		if _, _, ok := v.FindNQN(word); ok {
			return true
		}
		if _, ok := findBdev(word, v); ok {
			return true
		}
	}
	return false
}

// findBdev returns the Longhorn object that the name of a bdev is built
// on. It returns false if the object does not belong to the volume.
//
// The name of a bdev has these forms:
//
//	vol-1-e-0                                   the bdev of an engine
//	block-disk/vol-1-r-501dc78a                 the bdev of a replica, in the disk block-disk
//	block-disk/vol-1-r-501dc78a-snap-snap-0f1e  a snapshot of a replica
//	vol-1-r-501dc78an1                          a replica on another node, connected as an NVMe target
//
// findBdev compares whole names, as resolve.FindNQN does. It tries the
// name as it is before it cuts the namespace number off, because the name
// of an object can also end with "n" and a number.
func findBdev(bdev string, v *resolve.Volume) (resolve.Object, bool) {
	// The disk name is in front of the last slash.
	bdev = bdev[strings.LastIndex(bdev, "/")+1:]

	object, _ := resolve.ObjectInName(bdev)
	if o, ok := v.Find(object); ok {
		return o, true
	}
	suffix := namespaceSuffix.FindStringIndex(bdev)
	if suffix == nil {
		return resolve.Object{}, false
	}
	object, _ = resolve.ObjectInName(bdev[:suffix[0]])
	return v.Find(object)
}
