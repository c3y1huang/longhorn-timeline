// Package instancemanager reads the logs of the instance-manager, the
// Longhorn program that runs the engines and replicas of a node.
package instancemanager

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// SkipNodeFileRead is the reason why the tool does not read a pod log: it
// reads the node file of the same instance-manager instead. The node file
// has the same lines, and more.
const SkipNodeFileRead = "node file read instead"

// LogFile is one instance-manager log file in the bundle.
//
// A bundle can have the log of an instance-manager in two places:
//
//   - The node file. The start script of the instance-manager container
//     adds every line that the instance-manager writes to a file on the
//     node. A new pod adds to the file of the pod before it, so the file
//     keeps the lines from before a crash. Only the instance-manager of
//     the v2 data engine has a node file.
//   - The pod log, which Kubernetes keeps for the pod. It has the same
//     lines, and also the lines of the other programs in the container.
//     It ends when the bundle is collected, which is a short time before
//     the node file ends. It is gone when the pod is deleted, for example
//     after a crash.
type LogFile struct {
	Path string // path of the file in the bundle
	Node string // node of the instance-manager; empty for a pod log if pods.yaml does not list the pod

	// DataEngine is the data engine of the instance-manager, v1 or v2. A
	// node has one instance-manager for each data engine that is in use.
	// It is empty for a pod log if pods.yaml does not say it.
	DataEngine string

	// Pod is the pod that wrote the log. It is empty for a node file.
	Pod string

	// Skip is the reason why the tool does not read this file. It is
	// empty when the tool reads the file.
	Skip string
}

// nodeLogPath matches the path of a node file. The file is inside the zip
// of its node:
//
//	nodes/node-1.zip/node-1/logs/instance-manager-v2.log
//	nodes/node-1.zip/node-1/logs/instance-manager-v2.log.1
//
// The instance-manager container starts a new file when the file has 20 MB.
// It keeps two old files, .1 and .2, and does not compress them. The file
// .2 is the oldest.
//
// The pattern has three groups: the node name, the data engine, and the
// number of an old file.
var nodeLogPath = regexp.MustCompile(`^nodes/([^/]+)\.zip/[^/]+/logs/instance-manager-(v\d+)\.log(?:\.(\d{1,9}))?$`)

// podLogPath matches the path of a pod log:
//
//	logs/longhorn-system/instance-manager-0a1b2c3d/instance-manager.log
//
// The pattern has two groups: the pod name, and the number of an old file.
// No bundle seen so far has an old file of a pod log: Kubernetes does not
// start the container of an instance-manager pod again.
var podLogPath = regexp.MustCompile(`^logs/longhorn-system/(instance-manager-[^/]+)/instance-manager\.log(?:\.(\d{1,9}))?$`)

// LogFiles returns the instance-manager log files in the bundle, in the
// order to read them:
//   - One node after the other. The pod logs with no known node are first.
//   - For each node, one data engine after the other.
//   - For each data engine, the node files and then the pod logs. The
//     oldest file is first.
//
// LogFiles sets Skip on a pod log if the bundle has a node file for the
// same node and the same data engine. The tool then reads the node file.
// A pod log with no known node or data engine is never skipped, because
// the tool cannot tell which node file has its lines.
//
// LogFiles returns an error if the bundle has no pods.yaml.
func LogFiles(b *bundle.Bundle) ([]LogFile, error) {
	paths, err := b.Files()
	if err != nil {
		return nil, err
	}
	nodes, err := resolve.PodNodes(b)
	if err != nil {
		return nil, err
	}
	dataEngines, err := resolve.PodDataEngines(b)
	if err != nil {
		return nil, err
	}

	type foundFile struct {
		LogFile
		number int // number of an old file, or 0
	}
	type nodeAndDataEngine struct{ node, dataEngine string }

	var found []foundFile
	hasNodeFile := map[nodeAndDataEngine]bool{}
	for _, path := range paths {
		if m := nodeLogPath.FindStringSubmatch(path); m != nil {
			number, _ := strconv.Atoi(m[3]) // m[3] is empty or has only digits
			found = append(found, foundFile{LogFile{Path: path, Node: m[1], DataEngine: m[2]}, number})
			hasNodeFile[nodeAndDataEngine{m[1], m[2]}] = true
		} else if m := podLogPath.FindStringSubmatch(path); m != nil {
			number, _ := strconv.Atoi(m[2])
			pod := m[1]
			found = append(found, foundFile{LogFile{Path: path, Node: nodes[pod], DataEngine: dataEngines[pod], Pod: pod}, number})
		}
	}

	slices.SortFunc(found, func(x, y foundFile) int {
		return cmp.Or(
			cmp.Compare(x.Node, y.Node),
			cmp.Compare(x.DataEngine, y.DataEngine),
			cmp.Compare(x.Pod, y.Pod),       // a node file has no pod, so it is first
			cmp.Compare(y.number, x.number), // a higher number is older
		)
	})

	var files []LogFile
	for _, f := range found {
		if f.Pod != "" && f.Node != "" && f.DataEngine != "" && hasNodeFile[nodeAndDataEngine{f.Node, f.DataEngine}] {
			f.Skip = SkipNodeFileRead
		}
		files = append(files, f.LogFile)
	}
	return files, nil
}
