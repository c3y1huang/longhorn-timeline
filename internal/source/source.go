// Package source describes the logs that the tool reads. The packages
// below it read them: manager reads the longhorn-manager logs, kernel
// reads the system log of each node, instancemanager reads the
// instance-manager logs, and spdk reads the spdk_tgt logs. Package logline reads one line of a log that a
// Longhorn program wrote.
package source

import (
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
)

// Logs is one kind of log, with its files in the bundle.
type Logs struct {
	Source event.Source `json:"source"`
	Files  []LogFile    `json:"files"`
}

// LogFile is one log file in the bundle.
type LogFile struct {
	Path string `json:"path"`           // path of the file in the bundle
	Node string `json:"node,omitempty"` // node the log comes from, if known

	// Skip is the reason why the tool does not read the file.
	// It is empty when the tool reads the file.
	Skip string `json:"skip,omitempty"`

	// FirstTime is the earliest time on a line of the file, in UTC. The
	// file says nothing about what happened before this time. Only the
	// show command sets it, for a file that it read. It is zero for a
	// file that has no line with a time.
	FirstTime time.Time `json:"firstTime,omitzero"`

	// LastTime is the latest time on a line of the file, in UTC. The log
	// says nothing about what happened after this time: the program
	// wrote no line, or the log was cut off. Only the show
	// command sets it, for a file that it read. It is zero for a file
	// that has no line with a time.
	LastTime time.Time `json:"lastTime,omitzero"`
}

// Skipped returns the number of files that the tool does not read.
func (l Logs) Skipped() int {
	skipped := 0
	for _, f := range l.Files {
		if f.Skip != "" {
			skipped++
		}
	}
	return skipped
}
