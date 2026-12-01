// Package spdk reads the logs of spdk_tgt, the SPDK program of the v2 data
// engine. It runs in the instance-manager container of a node, and does
// the I/O of the engines and replicas on that node.
package spdk

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

// LogFile is one spdk_tgt log file in the bundle.
//
// The start script of the instance-manager container adds every line that
// spdk_tgt writes to a file on the node. A new container adds to the file
// of the container before it, so the file keeps the lines from before a
// crash or a boot.
//
// The same lines are also in the pod log of the instance-manager, between
// the lines of the other programs in the container. The tool does not
// read them there. To read them, it must also cut off the time that the
// container runtime writes in front of each line of a pod log.
type LogFile struct {
	Path string // path of the file in the bundle
	Node string // node of spdk_tgt
}

// logPath matches the path of an spdk_tgt log file. The file is inside the
// zip of its node:
//
//	nodes/node-1.zip/node-1/logs/spdk_tgt.log
//	nodes/node-1.zip/node-1/logs/spdk_tgt.log.1
//
// The instance-manager container starts a new file when the file has 20 MB.
// It keeps two old files, .1 and .2, and does not compress them. The file
// .2 is the oldest. This is the same rule as for the node file of the
// instance-manager. No bundle seen so far has an old file.
//
// The pattern has two groups: the node name, and the number of an old
// file.
var logPath = regexp.MustCompile(`^nodes/([^/]+)\.zip/[^/]+/logs/spdk_tgt\.log(?:\.(\d{1,9}))?$`)

// LogFiles returns the spdk_tgt log files in the bundle, in the order to
// read them: one node after the other, and for each node the oldest file
// first.
func LogFiles(b *bundle.Bundle) ([]LogFile, error) {
	paths, err := b.Files()
	if err != nil {
		return nil, err
	}

	type foundFile struct {
		LogFile
		number int // number of an old file, or 0
	}
	var found []foundFile
	for _, path := range paths {
		if m := logPath.FindStringSubmatch(path); m != nil {
			number, _ := strconv.Atoi(m[2]) // m[2] is empty or has only digits
			found = append(found, foundFile{LogFile{Path: path, Node: m[1]}, number})
		}
	}
	slices.SortFunc(found, func(x, y foundFile) int {
		return cmp.Or(
			cmp.Compare(x.Node, y.Node),
			cmp.Compare(y.number, x.number), // a higher number is older
		)
	})

	var files []LogFile
	for _, f := range found {
		files = append(files, f.LogFile)
	}
	return files, nil
}
