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
)

// timeFormat shows the date, because a bundle can cover more than one day.
// It stops at milliseconds to keep the line short. JSON has the full time.
const timeFormat = "2006-01-02T15:04:05.000Z"

// outOfOrderNote explains the * that Text puts after a time.
const outOfOrderNote = "* The time is earlier than a previous event from the same log file."

// Text prints one line for each event, in the order given:
//
//	TIME                      NODE    SOURCE   KIND     OBJECT       CHANGE
//	2026-11-25T07:25:11.287Z  node-2  manager  replica  vol-1-r-aaa  state: stopped -> running
//
// A * after the time marks an event that has OutOfOrder set.
//
// Text leaves out the file, line number, and raw log line. JSON has them.
func Text(w io.Writer, events []event.Event) error {
	// The table buffers the rows to find the width of each column.
	// A write error shows up in Flush.
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "TIME\tNODE\tSOURCE\tKIND\tOBJECT\tCHANGE")

	hasOutOfOrder := false
	for _, e := range events {
		timeText := e.Time.UTC().Format(timeFormat)
		if e.OutOfOrder {
			timeText += "*"
			hasOutOfOrder = true
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", timeText, e.Node, e.Source, e.Kind, e.Object, change(e))
	}
	if err := table.Flush(); err != nil {
		return err
	}

	if hasOutOfOrder {
		_, err := fmt.Fprintf(w, "\n%s\n", outOfOrderNote)
		return err
	}
	return nil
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

// JSON prints the events with all of their fields:
//
//	{
//	  "events": [
//	    {"time": "2026-11-25T07:25:11.287315024Z", "node": "node-2", ...}
//	  ]
//	}
//
// The events are inside an object so that more keys can be added later
// without a change to "events".
func JSON(w io.Writer, events []event.Event) error {
	// A nil list would print as null. Print an empty list instead.
	if events == nil {
		events = []event.Event{}
	}

	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	// Keep characters such as & and < as written, so that a raw log line
	// reads the same as in the log file.
	encoder.SetEscapeHTML(false)
	return encoder.Encode(struct {
		Events []event.Event `json:"events"`
	}{events})
}
