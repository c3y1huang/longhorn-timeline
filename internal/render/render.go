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
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

// timeFormat shows the date, because a bundle can cover more than one day.
// It stops at milliseconds to keep the line short. JSON has the full time.
const timeFormat = "2006-01-02T15:04:05.000Z"

// outOfOrderNote explains the * that Text puts after a time.
const outOfOrderNote = "* The time is earlier than a previous event from the same log file."

// inYAMLNote follows an event of the source yaml. Such an event is not a
// change at its time. See timeline.Timeline.LogSources.
const inYAMLNote = " (in the YAML, read at or shortly after this time)"

const (
	// notInYAML stands for the data engine and for the object counts of
	// a volume that is not in the YAML of the bundle.
	notInYAML = "unknown, volume not in YAML"

	// notInYAMLWarning is the first lines of the text for such a volume.
	notInYAMLWarning = `Warning:  the volume is not in the YAML of the bundle. Its objects are found by their names.
          Run "longhorn-timeline list" for the volumes that the YAML has.
`
)

const (
	// longValue is the length from which Text shortens a field value,
	// in characters. An error that wraps other errors can have a
	// thousand characters.
	longValue = 200

	// keptOfLongValue is the number of characters that a shortened value
	// keeps at its start, and again at its end.
	keptOfLongValue = 80
)

// logSourceNotes explains four columns of the log source table.
const logSourceNotes = `LEFT OUT        manager, im, spdk: log lines that mention the volume but are not events
                kernel: lines about a device of the volume that are not events
NOT LINKED      kernel lines about a device problem or a filesystem; the tool does not
                know the volume
OTHER PROGRAMS  system log lines from other programs that mention the volume; the
                tool reads only kernel lines. Often etcd and kubelet messages.
LOGS END        time of the last line that the tool read, from the node whose log
                ends first to the node whose log ends last. After that time a log
                says nothing: the program wrote no line, or the log was cut off.
`

// kernelDroppedNote explains the "Kernel dropped" lines.
const kernelDroppedNote = `                 The kernel limits how many lines of one kind it writes in a short time,
                 and drops the rest. The number is for the whole node: the dropped lines
                 can be about another volume, or about a disk or a filesystem that
                 Longhorn does not use. The kernel dropped the lines before the reported
                 time. The real number can be higher.

                 "I/O requeued or failed" stands for the events "I/O requeued" and
                 "I/O failed". "ext4 message" lines are all ext4 lines that are not
                 errors or warnings; the events "mounted", "unmounting", "re-mounted",
                 and "read-only" are among them. The kernel can report a dropped ext4
                 mount or unmount line as "ext4 mount or unmount" or as "ext4 message".
`

// subsystemWarning is the text for a device-mapper device where the check
// of the subsystem differs. Its values are the controller, the node, the
// subsystem that the tool inferred, and the block device.
const subsystemWarning = `Warning:  the kernel log and the instance-manager log disagree about %s on %s: the tool
          inferred the subsystem %s, and the instance-manager log names %s. Block device
          events of this volume may be linked to the wrong volume, or not linked.
`

// deviceLines returns the "Devices" lines of Text, and the "Warning" lines
// that follow them. It returns an empty text if there are no devices.
func deviceLines(devices []timeline.DeviceMapperDevice) string {
	lines, warnings := "", ""
	for i, d := range devices {
		label := "Devices:  "
		if i > 0 {
			label = "          "
		}
		lines += fmt.Sprintf("%s%s on %s, from %s", label, d.Device, d.Node, d.Start.Time.UTC().Format(timeFormat))
		if d.End != nil {
			lines += " to " + d.End.Time.UTC().Format(timeFormat)
			switch d.End.Reason {
			case "":
			case timeline.EndBoot:
				lines += " (node booted)"
			default:
				lines += " (" + d.End.Reason + ")"
			}
		}
		if check := d.Start.SubsystemCheck; check != nil {
			switch check.Result {
			case timeline.SubsystemNotChecked:
				lines += " (subsystem not checked: " + check.Reason + ")"
			case timeline.SubsystemDiffers:
				warnings += fmt.Sprintf(subsystemWarning, d.Start.Controller, d.Node, check.KernelSubsystem, d.Start.Namespace)
			}
		}
		lines += "\n"
	}
	return lines + warnings
}

// Text prints a summary, then one line for each event, in the order given:
//
//	Volume:   vol-1 (data engine v2)
//	Objects:  engines: 1, engine frontends: 1, replicas: 3
//	Devices:  dm-1 on node-1, from 2026-11-25T07:25:17.562Z to 2026-11-25T07:33:57.891Z (removing)
//	          dm-1 on node-1, from 2026-11-25T07:34:03.559Z
//	Events:   29
//
//	LOG SOURCE  FILES  SKIPPED  EVENTS  LEFT OUT  NOT LINKED  OTHER PROGRAMS  LOGS END
//	manager     5      0        21      60        -           -               2026-11-25T07:33:45.765Z to 2026-11-25T07:33:59.737Z
//	kernel      3      1        8       0         0           6               2026-11-25T07:34:08.549Z to 2026-11-25T07:34:09.120Z
//	im          9      3        0       126       -           -               2026-11-25T07:34:07.901Z to 2026-11-25T07:34:08.377Z
//	spdk        3      0        0       31        -           -               2026-11-25T07:20:06.010Z
//
//	LEFT OUT        manager, im, spdk: log lines that mention the volume but are not events
//	                kernel: lines about a device of the volume that are not events
//	NOT LINKED      kernel lines about a device problem or a filesystem; the tool does not
//	                know the volume
//	OTHER PROGRAMS  system log lines from other programs that mention the volume; the
//	                tool reads only kernel lines. Often etcd and kubelet messages.
//	LOGS END        time of the last line that the tool read, from the node whose log
//	                ends first to the node whose log ends last. After that time a log
//	                says nothing: the program wrote no line, or the log was cut off.
//
//	No log:   node-2 (kernel: compressed)
//	          node-3 (manager, kernel, im v2, spdk)
//
//	TIME                      NODE    SOURCE   KIND     OBJECT       CHANGE
//	2026-11-25T07:25:11.287Z  node-2  manager  replica  vol-1-r-aaa  state: stopped -> running
//
// It applies these rules:
//   - A volume that is not in the YAML of the bundle has a "Warning"
//     before the first line. Its data engine and its object counts are
//     "unknown, volume not in YAML". See timeline.Timeline.
//   - The "Devices" lines have the device-mapper devices of the volume,
//     one on each line. A device with no "to" has no end in the logs.
//     After the end is why the device ended: "(removing)", "(replaced)",
//     or "(node booted)". See timeline.DeviceMapperDevice. The lines are
//     left out if the volume has no such device.
//   - A device line says nothing about the check of the subsystem when the
//     check agrees. See timeline.SubsystemCheck. It ends with the reason
//     when the tool could not check, for example "(subsystem not checked:
//     no kernel log of the node)". A "Warning" follows the "Devices"
//     lines for each device where the check differs.
//   - A "Hidden" line follows the "Events" line for each log source that
//     is not in ShownSources, for example "Hidden:   8 kernel events".
//     The events table does not have these events.
//   - The log source table has the same first three columns as the table
//     that ContentsText prints. FILES includes the files that the tool
//     does not read, and SKIPPED is the number of those files.
//   - A dash stands for a number that a log source does not have.
//   - The row "yaml" is the YAML of the bundle, which is not a log. Its
//     events are the state and the robustness of the volume when the
//     bundle was collected. In the events table they end with "(in the
//     YAML, read at or shortly after this time)": they are not changes
//     at that time. See event.SourceYAML.
//   - LOGS END has one time if the logs of all nodes end at the same
//     time, and a dash if the tool read no line with a time. See logsEnd.
//   - The "No log" lines have the nodes where the tool did not read the
//     log of a log source, and the names of those sources. "im" has the
//     data engine of the instance-manager. A source whose files the tool
//     skips has the reasons, for example "kernel: compressed". See
//     timeline.MissingLog. The lines are left out if the tool read every
//     log of every node.
//   - The "Late log" lines come after the "No log" lines. They have the
//     logs that start after the first event of the volume. They are left
//     out if there is no such log. See lateLogs.
//   - The "Kernel dropped" lines come after the "Late log" lines.
//     They are left out if the kernel did not say that it dropped lines
//     about failed I/O or about a filesystem. See kernelDropped.
//   - The events of the kind "node" are a boot of a node, and a start of
//     an instance-manager or of an spdk_tgt on it. They are about the
//     node, and not about the volume. See timeline.Timeline.Events.
//   - A * after the time marks an event that has OutOfOrder set.
//   - An event that stands for a run of equal events ends with the number
//     of log lines and the time of the last one, for example
//     "(7 times until 2026-11-25T07:35:05.555Z)". It is "(7 times)" if
//     the last time is the same as the first one in this form. See
//     event.Collapse. The
//     "Events" line then also has the number of log lines, for example
//     "Events:   28 (from 35 log lines)". The EVENTS column of the log
//     source table always counts log lines.
//   - A long field value is shortened. See shorten.
//
// Text leaves out the file, line number, and raw log line. JSON has them,
// and the full field values.
func Text(w io.Writer, t *timeline.Timeline) error {
	outOfOrder, logLines := 0, 0
	for _, e := range t.Events {
		if e.OutOfOrder {
			outOfOrder++
		}
		logLines += max(e.Count, 1)
	}

	volume, objects, warning := t.Volume, objectCounts(t.Objects), ""
	switch {
	case t.VolumeNotInYAML:
		// A count of 0 would be a claim. The YAML is what has the
		// objects and the data engine of a volume.
		volume += " (data engine " + notInYAML + ")"
		objects = notInYAML
		warning = notInYAMLWarning
	case t.DataEngine != "":
		volume += " (data engine " + t.DataEngine + ")"
	}
	events := strconv.Itoa(len(t.Events))
	if logLines != len(t.Events) {
		events += fmt.Sprintf(" (from %d log lines)", logLines)
	}
	if outOfOrder > 0 {
		events += fmt.Sprintf(" (%d out of order, marked with *)", outOfOrder)
	}
	devices := deviceLines(t.DeviceMapperDevices)
	hidden := ""
	for _, logs := range t.LogSources {
		if !slices.Contains(t.ShownSources, logs.Source) {
			hidden += fmt.Sprintf("Hidden:   %d %s events\n", logs.Events, logs.Source)
		}
	}
	if _, err := fmt.Fprintf(w, "%sVolume:   %s\nObjects:  %s\n%sEvents:   %s\n%s\n",
		warning, volume, objects, devices, events, hidden); err != nil {
		return err
	}

	// Each table buffers its rows to find the width of each column.
	// A write error shows up in Flush.
	sources := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(sources, "LOG SOURCE\tFILES\tSKIPPED\tEVENTS\tLEFT OUT\tNOT LINKED\tOTHER PROGRAMS\tLOGS END")
	for _, logs := range t.LogSources {
		// The YAML has no lines, so it has no lines left out.
		leftOut := strconv.Itoa(logs.LinesLeftOut)
		if logs.Source == event.SourceYAML {
			leftOut = "-"
		}
		fmt.Fprintf(sources, "%s\t%d\t%d\t%d\t%s\t%s\t%s\t%s\n",
			logs.Source, len(logs.Files), logs.Skipped(), logs.Events, leftOut,
			numberOrDash(logs.LinesNotLinked), numberOrDash(logs.LinesFromOtherPrograms), logsEnd(logs.Files))
	}
	if err := sources.Flush(); err != nil {
		return err
	}

	notes := "\n" + logSourceNotes
	for i, node := range t.NodesWithoutLog {
		label := "\nNo log: "
		if i > 0 {
			label = "        "
		}
		notes += fmt.Sprintf("%s  %s (%s)\n", label, node.Node, missingLogs(node.Missing))
	}
	notes += lateLogs(t.LateLogs)
	notes += kernelDropped(t.KernelDropped)
	if _, err := io.WriteString(w, notes+"\n"); err != nil {
		return err
	}

	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "TIME\tNODE\tSOURCE\tKIND\tOBJECT\tCHANGE")
	for _, e := range t.Events {
		timeText := e.Time.UTC().Format(timeFormat)
		changed := change(e)
		if e.Source == event.SourceYAML {
			changed += inYAMLNote
		}
		if e.Count > 1 {
			changed += " (" + times(e, timeText) + ")"
		}
		if e.OutOfOrder {
			timeText += "*"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", timeText, e.Node, e.Source, e.Kind, e.Object, changed)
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

// times says how many log lines a collapsed event stands for, and when the
// last one was: "7 times until 2026-11-25T07:35:05.555Z".
//
// It is "7 times" only if the last time is the same as the first one in
// the form that the text shows. firstTime is the time of the event as
// Text prints it, without the mark for an event that is out of order.
func times(e event.Event, firstTime string) string {
	lastTime := e.LastTime.UTC().Format(timeFormat)
	if lastTime == firstTime {
		return fmt.Sprintf("%d times", e.Count)
	}
	return fmt.Sprintf("%d times until %s", e.Count, lastTime)
}

// logsEnd says when the logs of a log source end, for the LOGS END column.
// The log of a node ends with the last line of its newest file. The text
// has the end of the node whose log ends first, and of the node whose log
// ends last:
//
//	2026-11-25T07:33:45.765Z to 2026-11-25T07:33:59.737Z
//
// It is one time if both are the same, and a dash if no file has a time.
// See source.LogFile.
//
// A file with no known node counts as a node of its own.
//
// The time does not say why a log ends there. A pod log ends when the
// bundle is collected. A program that had nothing to write also has an
// early last line.
func logsEnd(files []source.LogFile) string {
	endOfNode := map[string]time.Time{}
	for _, f := range files {
		if f.LastTime.IsZero() {
			continue
		}
		node := f.Node
		if node == "" {
			// A node name has no slash, so the path cannot be one.
			node = f.Path
		}
		if f.LastTime.After(endOfNode[node]) {
			endOfNode[node] = f.LastTime
		}
	}

	var first, last time.Time
	for _, end := range endOfNode {
		if first.IsZero() || end.Before(first) {
			first = end
		}
		if end.After(last) {
			last = end
		}
	}
	switch {
	case first.IsZero():
		return "-"
	case first.Equal(last):
		return first.UTC().Format(timeFormat)
	default:
		return first.UTC().Format(timeFormat) + " to " + last.UTC().Format(timeFormat)
	}
}

// numberOrDash returns the number as text, or a dash if the log source does
// not have this number.
func numberOrDash(number *int) string {
	if number == nil {
		return "-"
	}
	return strconv.Itoa(*number)
}

// kernelDropped returns the "Kernel dropped" lines and the note that
// explains them. It returns nothing if the list is empty.
//
// A long failure has many records, so the text has one line for each node
// and each kind of line:
//
//	Kernel dropped:  node-2  I/O error lines         240  reported 2026-11-25T07:40:05.000Z to 2026-11-25T07:49:55.000Z
//	                 node-2  command failed lines    96   reported 2026-11-25T07:40:05.000Z
//
// A line has the sum of the counts, and the times of the first and the
// last record. The lines are in the order in which a node and a kind of
// line first come in the list.
//
// Two records are of the same kind if they have the same Lines. Their
// Name can be different: "EXT4-fs mount" and "EXT4-fs unmount" are one
// kind of line.
func kernelDropped(records []timeline.KernelDropped) string {
	if len(records) == 0 {
		return ""
	}

	type total struct {
		node, lines string
		count       int
		first, last time.Time
	}
	var totals []*total
	byNodeAndLines := map[[2]string]*total{}
	for _, r := range records {
		key := [2]string{r.Node, r.Lines}
		sum := byNodeAndLines[key]
		if sum == nil {
			sum = &total{node: r.Node, lines: r.Lines, first: r.Time, last: r.Time}
			byNodeAndLines[key] = sum
			totals = append(totals, sum)
		}
		sum.count += r.Count
		if r.Time.Before(sum.first) {
			sum.first = r.Time
		}
		if r.Time.After(sum.last) {
			sum.last = r.Time
		}
	}

	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	for i, sum := range totals {
		label := "Kernel dropped:"
		if i > 0 {
			label = ""
		}
		reported := sum.first.UTC().Format(timeFormat)
		if !sum.last.Equal(sum.first) {
			reported += " to " + sum.last.UTC().Format(timeFormat)
		}
		fmt.Fprintf(table, "%s\t%s\t%s lines\t%d\treported %s\n", label, sum.node, sum.lines, sum.count, reported)
	}
	// A strings.Builder does not return write errors.
	_ = table.Flush()
	return "\n" + text.String() + "\n" + kernelDroppedNote
}

// lateLogsNote explains the "Late log" lines.
const lateLogsNote = `           The log starts after the first event of the volume. The timeline has
           no events of this log from before that time, whatever happened then.
`

// lateLogs returns the "Late log" lines, and the note that explains
// them. It returns nothing if the list is empty.
//
// A line has the node, the log source, and the time of the first line of
// the log:
//
//	Late log:  node-2  manager  from 2026-11-25T07:30:00.000Z
//	           node-2  im v2    from 2026-11-25T07:31:00.000Z
//
// "im" has the data engine of the instance-manager if it is known. See
// timeline.LateLog.
func lateLogs(late []timeline.LateLog) string {
	if len(late) == 0 {
		return ""
	}
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	for i, l := range late {
		label := "Late log:"
		if i > 0 {
			label = ""
		}
		what := string(l.Source)
		if l.DataEngine != "" {
			what += " " + l.DataEngine
		}
		fmt.Fprintf(table, "%s\t%s\t%s\tfrom %s\n", label, l.Node, what, l.FirstTime.UTC().Format(timeFormat))
	}
	// A strings.Builder does not return write errors.
	_ = table.Flush()
	return "\n" + text.String() + "\n" + lateLogsNote
}

// missingLogs returns the logs that the tool did not read for a node, as
// one text, for example "manager, kernel: compressed, im v2, spdk".
//
// Two reasons of one source have "and" between them, because a comma is
// between two sources.
func missingLogs(missing []timeline.MissingLog) string {
	names := make([]string, len(missing))
	for i, m := range missing {
		names[i] = string(m.Source)
		if m.DataEngine != "" {
			names[i] += " " + m.DataEngine
		}
		if len(m.Reasons) > 0 {
			names[i] += ": " + strings.Join(m.Reasons, " and ")
		}
	}
	return strings.Join(names, ", ")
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
//     InferredFields has "(inferred)" after it. A long value is
//     shortened. See shorten.
//   - A counter field of a run of events has the first and the last
//     value: "attempt=1/15 to 15/15". See event.Collapse.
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
		part := key + "=" + quoteIfNeeded(shorten(e.Fields[key]))
		if last, ok := e.LastFields[key]; ok {
			part += " to " + quoteIfNeeded(shorten(last))
		}
		if slices.Contains(e.InferredFields, key) {
			part += " (inferred)"
		}
		parts = append(parts, part)
	}

	return string(e.Type) + ": " + strings.Join(parts, ", ")
}

// shorten cuts the middle out of a long value. It keeps the start and the
// end, and says how many characters it left out:
//
//	failed to decompress and verify block ... [760 characters left out] ....blk: no such file or directory
//
// It keeps both ends because of the errors of the Longhorn programs. Such
// an error starts with what the program was doing, and ends with the
// cause.
//
// shorten returns a value with fewer than longValue characters as it is.
func shorten(value string) string {
	characters := []rune(value)
	if len(characters) < longValue {
		return value
	}
	leftOut := len(characters) - 2*keptOfLongValue
	return fmt.Sprintf("%s [%d characters left out] %s",
		string(characters[:keptOfLongValue]), leftOut, string(characters[len(characters)-keptOfLongValue:]))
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
//	  "deviceMapperDevices": [
//	    {"node": "node-1", "device": "dm-1", "name": "vol-1",
//	     "start": {"time": "2026-11-25T07:25:17.562909383Z", "file": "...", "line": 209, "controller": "nvme1", "namespace": "nvme1n1",
//	               "subsystemCheck": {"result": "agrees", "kernelSubsystem": "nvme1"}},
//	     "end": {"time": "2026-11-25T07:33:57.89181728Z", "file": "...", "line": 292, "reason": "removing"}}
//	  ],
//	  "logSources": [
//	    {"source": "manager", "files": [{"path": "...", "node": "node-1"}], "events": 21, "linesLeftOut": 60},
//	    {"source": "kernel", "files": [...], "events": 8, "linesLeftOut": 0, "linesNotLinked": 0, "linesFromOtherPrograms": 6},
//	    {"source": "im", "files": [...], "events": 0, "linesLeftOut": 126},
//	    {"source": "spdk", "files": [...], "events": 0, "linesLeftOut": 31}
//	  ],
//	  "shownSources": ["manager", "kernel", "im", "spdk"],
//	  "nodesWithoutLog": [{"node": "node-3", "missing": [{"source": "kernel"}, {"source": "im", "dataEngine": "v2"}]}],
//	  "kernelDropped": [
//	    {"time": "2026-11-25T07:40:05Z", "node": "node-2", "name": "blk_print_req_error", "lines": "I/O error", "count": 12, ...}
//	  ],
//	  "events": [
//	    {"time": "2026-11-25T07:25:11.287315024Z", "node": "node-2", ...}
//	  ]
//	}
//
// A device-mapper device with no end in the logs has no "end".
//
// An event that stands for a run of equal events also has "count" and
// "lastTime". See event.Collapse.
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
