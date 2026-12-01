// Package manager reads longhorn-manager logs.
package manager

import (
	"regexp"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// LogFile is a longhorn-manager log file in the bundle, with the pod and
// node it came from.
type LogFile struct {
	Path string // path of the file in the bundle
	Pod  string // pod that wrote the log
	Node string // node the pod ran on, or empty if pods.yaml does not list the pod
}

// logPath matches the path of a longhorn-manager log file in the bundle:
//
//	logs/longhorn-system/longhorn-manager-abcde/longhorn-manager.log
//	logs/longhorn-system/longhorn-manager-abcde/longhorn-manager.log.1
//
// The file that ends in .1 is the log from before the container restarted.
// The first group in the pattern is the pod name.
var logPath = regexp.MustCompile(`^logs/longhorn-system/(longhorn-manager-[^/]+)/longhorn-manager\.log(\.\d+)?$`)

// LogFiles returns the longhorn-manager log files in the bundle, in the
// order of their paths. Each file comes with its pod and node.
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

	var files []LogFile
	for _, path := range paths {
		m := logPath.FindStringSubmatch(path)
		if m == nil {
			continue
		}
		pod := m[1]
		files = append(files, LogFile{Path: path, Pod: pod, Node: nodes[pod]})
	}
	return files, nil
}
