// Package timeline builds the timeline of one volume from a support bundle.
package timeline

import (
	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source/manager"
)

// Timeline is the events of one volume in order, together with what they
// were built from.
type Timeline struct {
	Volume     string `json:"volume"`     // volume name
	DataEngine string `json:"dataEngine"` // v1 or v2

	// Objects lists the volume and its engines, engine frontends, and
	// replicas, as they were when the bundle was collected.
	Objects []resolve.Object `json:"objects"`

	// LogFiles lists the log files that were read, by their path in the bundle.
	LogFiles []string `json:"logFiles"`

	// LinesLeftOut is the number of log lines that mention the volume or one
	// of its objects but are not events. A high number means that the logs
	// say more about the volume than the timeline shows.
	LinesLeftOut int `json:"linesLeftOut"`

	Events []event.Event `json:"events"`
}

// Build reads the bundle and returns the timeline of one volume.
//
// It does these steps:
//  1. Find the volume and its objects.
//  2. Read every line of every longhorn-manager log.
//  3. Turn each line that reports a change to the volume into an event.
//  4. Put the events in order.
//
// Build returns an error if the volume is not in the bundle.
//
// LogFiles and Events in the result are never nil, so that they print as an
// empty list in JSON.
func Build(b *bundle.Bundle, volumeName string) (*Timeline, error) {
	v, err := resolve.Resolve(b, volumeName)
	if err != nil {
		return nil, err
	}
	files, err := manager.LogFiles(b)
	if err != nil {
		return nil, err
	}

	t := &Timeline{
		Volume:     v.Name,
		DataEngine: v.DataEngine,
		Objects:    v.Objects,
		LogFiles:   []string{},
		Events:     []event.Event{},
	}
	for _, file := range files {
		t.LogFiles = append(t.LogFiles, file.Path)

		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			entry, parsed := manager.ParseLine(line.Text)
			if parsed {
				if e, ok := manager.Match(entry, v); ok {
					// Match does not know where the line came from.
					e.Node, e.File, e.Line, e.Raw = file.Node, line.File, line.Number, line.Text
					t.Events = append(t.Events, e)
					return nil
				}
			} else {
				// The line is not in the longhorn-manager log format, for
				// example a line from a Kubernetes library. It cannot be an
				// event, but it can still mention the volume. Look for the
				// volume in the whole line.
				entry = manager.Entry{Message: line.Text}
			}

			if manager.Mentions(entry, v) {
				t.LinesLeftOut++
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	event.Sort(t.Events)
	return t, nil
}
