// Package render prints a timeline as text or as JSON.
package render

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

// timeFormat shows the date, because a bundle can cover more than one day.
// It stops at milliseconds to keep the line short. JSON has the full time.
const timeFormat = "2006-01-02T15:04:05.000Z"

// outOfOrderNote explains the * that Text puts after a time.
const outOfOrderNote = "* The time is earlier than a previous event from the same log file."

// Text prints a summary, then one line for each event, in the order given:
//
//	Volume:     vol-1 (data engine v2)
//	Objects:    engines: 1, engine frontends: 1, replicas: 3
//	Log files:  3 (longhorn-manager)
//	Events:     21
//	Left out:   60 (log lines that mention the volume but are not events)
//
//	TIME                      NODE    SOURCE   KIND     OBJECT       CHANGE
//	2026-11-25T07:25:11.287Z  node-2  manager  replica  vol-1-r-aaa  state: stopped -> running
//
// A * after the time marks an event that has OutOfOrder set.
//
// Text leaves out the file, line number, and raw log line. JSON has them.
func Text(w io.Writer, t *timeline.Timeline) error {
	outOfOrder := 0
	for _, e := range t.Events {
		if e.OutOfOrder {
			outOfOrder++
		}
	}

	volume := t.Volume
	if t.DataEngine != "" {
		volume += " (data engine " + t.DataEngine + ")"
	}
	events := strconv.Itoa(len(t.Events))
	if outOfOrder > 0 {
		events += fmt.Sprintf(" (%d out of order, marked with *)", outOfOrder)
	}
	if _, err := fmt.Fprintf(w, "Volume:     %s\n"+
		"Objects:    %s\n"+
		"Log files:  %d (longhorn-manager)\n"+
		"Events:     %s\n"+
		"Left out:   %d (log lines that mention the volume but are not events)\n\n",
		volume, objectCounts(t.Objects), len(t.LogFiles), events, t.LinesLeftOut); err != nil {
		return err
	}

	// The table buffers the rows to find the width of each column.
	// A write error shows up in Flush.
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "TIME\tNODE\tSOURCE\tKIND\tOBJECT\tCHANGE")
	for _, e := range t.Events {
		timeText := e.Time.UTC().Format(timeFormat)
		if e.OutOfOrder {
			timeText += "*"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", timeText, e.Node, e.Source, e.Kind, e.Object, change(e))
	}
	if err := table.Flush(); err != nil {
		return err
	}

	if outOfOrder > 0 {
		_, err := fmt.Fprintf(w, "\n%s\n", outOfOrderNote)
		return err
	}
	return nil
}

// objectCounts says how many engines, engine frontends, and replicas the
// volume has. For example: "engines: 1, engine frontends: 1, replicas: 3".
func objectCounts(objects []resolve.Object) string {
	count := map[event.Kind]int{}
	for _, o := range objects {
		count[o.Kind]++
	}
	return fmt.Sprintf("engines: %d, engine frontends: %d, replicas: %d",
		count[event.KindEngine], count[event.KindEngineFrontend], count[event.KindReplica])
}

// change describes what an event changed, for the CHANGE column.
//
// It has these parts, in this order:
//   - The event type, for example "state".
//   - The new value. If the event has the old value, it is "old -> new".
//   - The other fields as key=value, in alphabetical order. A field in
//     InferredFields has "(inferred)" after it.
//
// For example: "state: attached, node=node-1".
func change(e event.Event) string {
	var parts []string

	to, hasTo := e.Fields["to"]
	from, hasFrom := e.Fields["from"]
	switch {
	case hasTo && hasFrom:
		parts = append(parts, from+" -> "+to)
	case hasTo:
		parts = append(parts, to)
	}

	for _, key := range slices.Sorted(maps.Keys(e.Fields)) {
		if key == "to" || (key == "from" && hasTo) {
			continue
		}
		part := key + "=" + quoteIfNeeded(e.Fields[key])
		if slices.Contains(e.InferredFields, key) {
			part += " (inferred)"
		}
		parts = append(parts, part)
	}

	return string(e.Type) + ": " + strings.Join(parts, ", ")
}

// quoteIfNeeded puts quotes around a value that has a space, a comma, or a
// quote in it, so that the reader can see where the value ends.
func quoteIfNeeded(value string) string {
	if strings.ContainsAny(value, " \t\n\",") {
		return strconv.Quote(value)
	}
	return value
}

// JSON prints the timeline with all of its fields:
//
//	{
//	  "volume": "vol-1",
//	  "dataEngine": "v2",
//	  "objects": [{"kind": "volume", "name": "vol-1", "node": "node-1"}, ...],
//	  "logFiles": ["logs/longhorn-system/longhorn-manager-abcde/longhorn-manager.log", ...],
//	  "linesLeftOut": 60,
//	  "events": [
//	    {"time": "2026-11-25T07:25:11.287315024Z", "node": "node-2", ...}
//	  ]
//	}
func JSON(w io.Writer, t *timeline.Timeline) error {
	return writeJSON(w, t)
}

// writeJSON prints a value as indented JSON.
func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	// Keep characters such as & and < as written, so that a raw log line
	// reads the same as in the log file.
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
