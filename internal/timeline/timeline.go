// Package timeline builds the timeline of one volume from a support bundle.
package timeline

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
	"github.com/c3y1huang/longhorn-timeline/internal/source/instancemanager"
	"github.com/c3y1huang/longhorn-timeline/internal/source/kernel"
	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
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

	// LogSources has one entry for each kind of log, in the order of
	// Sources: the longhorn-manager logs, the kernel logs, and the
	// instance-manager logs. An entry says which
	// files the bundle has and what the tool found in them.
	LogSources []LogSource `json:"logSources"`

	// ShownSources lists the log sources whose events are in Events. It
	// is all of Sources unless ShowOnly removed the events of some.
	ShownSources []event.Source `json:"shownSources"`

	// NodesWithoutKernelLog lists the nodes whose kernel log the tool did
	// not read. The timeline has no kernel events from these nodes,
	// whatever happened on them.
	NodesWithoutKernelLog []NodeWithoutLog `json:"nodesWithoutKernelLog"`

	// KernelDropped lists the times when the kernel said that it did not
	// write some lines about failed I/O or about a filesystem. The events
	// of those lines are not in the timeline, so the timeline shows fewer
	// events than there were.
	//
	// The list is in the order of the nodes, and for each node in the
	// order of the lines in its system log. ShowOnly does not change it.
	KernelDropped []KernelDropped `json:"kernelDropped"`

	Events []event.Event `json:"events"`
}

// KernelDropped is one line of a system log where the kernel says that it
// did not write some lines about failed I/O or about a filesystem.
//
// The kernel does not say which devices the lines were about. The count is
// for the whole node, so the lines can be about another volume, or about a
// disk or a filesystem that Longhorn does not use. See kernel.ParseDropped
// for the other limits of the count.
type KernelDropped struct {
	// Time is when the kernel wrote the line, in UTC. The kernel dropped
	// the lines before this time.
	Time time.Time `json:"time"`
	Node string    `json:"node"` // node that wrote the line

	// Name is the text before "callbacks suppressed" in the line. For
	// the lines about failed I/O it is the name of the kernel function
	// that writes them, for example blk_print_req_error. For the lines
	// of a filesystem it is a fixed text, for example "EXT4-fs error".
	Name  string `json:"name"`
	Lines string `json:"lines"` // which lines they are, in the words of the events, for example "I/O error"
	Count int    `json:"count"` // number of lines that the kernel did not write; the real number can be higher

	File string `json:"file"` // path of the log file in the bundle
	Line int    `json:"line"` // line number in File
	Raw  string `json:"raw"`  // the log line as written
}

// LogSource is one kind of log: its files in the bundle, and what the tool
// found in the files that it read.
type LogSource struct {
	source.Logs

	// Events is the number of events in the timeline that come from this
	// kind of log.
	Events int `json:"events"`

	// LinesLeftOut is the number of log lines that are about the volume
	// but are not events. A high number means that the logs say more about
	// the volume than the timeline shows.
	//
	// "About the volume" depends on the kind of log:
	//   - manager: the line has the name of the volume or of one of its
	//     objects.
	//   - im: the same as for manager. No line of an instance-manager log
	//     is an event yet, so this is every line that has such a name.
	//   - kernel: the line is about an NVMe device of the volume. The
	//     lines of other programs in the system log are not part of this
	//     number. See LinesFromOtherPrograms.
	LinesLeftOut int `json:"linesLeftOut"`

	// LinesNotLinked is the number of kernel lines that the timeline can
	// show, where the tool does not know which volume the line is about.
	// Such a line may or may not be about the volume. It is one of these:
	//   - A line that reports a problem with a device.
	//   - A line about a device-mapper device, such as dm-0, at a time
	//     when the instance-manager logs do not say which volume the
	//     device belongs to. The kernel log never says it.
	//
	// It is nil for the other logs, which have no such lines.
	LinesNotLinked *int `json:"linesNotLinked,omitempty"`

	// LinesFromOtherPrograms is the number of lines in the system logs
	// that mention the volume and that a program other than the kernel
	// wrote. The tool reads only the kernel lines of a system log, so it
	// does not know what these lines say.
	//
	// A high number does not mean that the timeline misses much. Often
	// most of these lines are from etcd and the kubelet, which mention the
	// volume in messages about their own work.
	//
	// It is nil for the other logs, which have no such lines.
	LinesFromOtherPrograms *int `json:"linesFromOtherPrograms,omitempty"`

	// LinesNotParsed is the number of lines in the system logs that the
	// tool cannot read. See kernel.LineNotParsed.
	LinesNotParsed int `json:"linesNotParsed,omitempty"`

	// LinesRepeated is the number of kernel lines that replace several
	// lines that were all the same. The tool does not read the message
	// in them. See kernel.LineRepeated.
	LinesRepeated int `json:"linesRepeated,omitempty"`
}

// NodeWithoutLog is a node whose kernel log the tool did not read.
type NodeWithoutLog struct {
	Node string `json:"node"`

	// Reason is one of these:
	//   - "no system log": the bundle has no system log file of the node.
	//   - "system log not read: " and the reasons why the tool skips the
	//     files, for example "system log not read: compressed".
	Reason string `json:"reason"`
}

const (
	noSystemLog      = "no system log"
	systemLogNotRead = "system log not read: "
)

// Sources lists the log sources that Build reads, in the order of
// Timeline.LogSources.
//
// The instance-manager logs have no events yet. Build reads them to find
// out which volume a device-mapper device in the kernel log belongs to.
var Sources = []event.Source{event.SourceManager, event.SourceKernel, event.SourceIM}

// Build reads the bundle and returns the timeline of one volume.
//
// It does these steps:
//  1. Find the volume and its objects.
//  2. Read every line of every longhorn-manager log.
//  3. Read every line of every instance-manager log, to find the
//     device-mapper devices of each node.
//  4. Read every line of the system log of every node.
//  5. Turn each line that reports a change to the volume into an event.
//  6. Put the events in order.
//
// Build returns an error if the volume is not in the bundle.
//
// The lists in the result are never nil, so that they print as an empty
// list in JSON.
func Build(b *bundle.Bundle, volumeName string) (*Timeline, error) {
	v, err := resolve.Resolve(b, volumeName)
	if err != nil {
		return nil, err
	}
	managerLogs, managerEvents, err := readManagerLogs(b, v)
	if err != nil {
		return nil, err
	}
	instanceManagerLogs, deviceMapperDevices, err := readInstanceManagerLogs(b, v)
	if err != nil {
		return nil, err
	}
	kernelLogs, kernelEvents, kernelDropped, err := readKernelLogs(b, v, deviceMapperDevices)
	if err != nil {
		return nil, err
	}
	withoutKernelLog, err := nodesWithoutKernelLog(b, kernelLogs.Files)
	if err != nil {
		return nil, err
	}

	events := make([]event.Event, 0, len(managerEvents)+len(kernelEvents))
	events = append(append(events, managerEvents...), kernelEvents...)
	event.Sort(events)

	return &Timeline{
		Volume:                v.Name,
		DataEngine:            v.DataEngine,
		Objects:               v.Objects,
		LogSources:            []LogSource{managerLogs, kernelLogs, instanceManagerLogs},
		ShownSources:          slices.Clone(Sources),
		NodesWithoutKernelLog: withoutKernelLog,
		KernelDropped:         kernelDropped,
		Events:                events,
	}, nil
}

// ShowOnly removes the events that do not come from the given log sources.
//
// It sets ShownSources to the given sources, in the order of Sources and
// without duplicates. LogSources, NodesWithoutKernelLog, and KernelDropped
// do not change: they still say what the tool read, including the number
// of events that are now hidden.
func (t *Timeline) ShowOnly(sources []event.Source) {
	t.ShownSources = []event.Source{}
	for _, s := range Sources {
		if slices.Contains(sources, s) {
			t.ShownSources = append(t.ShownSources, s)
		}
	}
	t.Events = slices.DeleteFunc(t.Events, func(e event.Event) bool {
		return !slices.Contains(t.ShownSources, e.Source)
	})
}

// readManagerLogs reads the longhorn-manager logs and returns the events of
// the volume, in the order of the files and lines.
func readManagerLogs(b *bundle.Bundle, v *resolve.Volume) (LogSource, []event.Event, error) {
	logs := LogSource{Logs: source.Logs{Source: event.SourceManager, Files: []source.LogFile{}}}
	files, err := manager.LogFiles(b)
	if err != nil {
		return logs, nil, err
	}

	var events []event.Event
	for _, file := range files {
		logs.Files = append(logs.Files, source.LogFile{Path: file.Path, Node: file.Node})

		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			entry, parsed := logline.Parse(line.Text)
			if parsed {
				if e, ok := manager.Match(entry, v); ok {
					// Match does not know where the line came from.
					e.Node, e.File, e.Line, e.Raw = file.Node, line.File, line.Number, line.Text
					events = append(events, e)
					return nil
				}
			} else {
				// The line is not in the longhorn-manager log format, for
				// example a line from a Kubernetes library. It cannot be an
				// event, but it can still mention the volume. Look for the
				// volume in the whole line.
				entry = logline.Entry{Message: line.Text}
			}

			if manager.Mentions(entry, v) {
				logs.LinesLeftOut++
			}
			return nil
		})
		if err != nil {
			return logs, nil, err
		}
	}
	logs.Events = len(events)
	return logs, events, nil
}

// readInstanceManagerLogs reads the instance-manager logs. It returns the
// device-mapper devices that the instance-managers created, by node, and
// for each node in the order of the files and lines.
//
// No line of an instance-manager log is an event yet. So every line that
// mentions the volume is a line left out.
//
// A pod log whose node is not known gives no device-mapper devices,
// because the device names of a node mean nothing on another node. Its
// lines still count as lines left out.
func readInstanceManagerLogs(b *bundle.Bundle, v *resolve.Volume) (LogSource, map[string][]kernel.DeviceMapperDevice, error) {
	logs := LogSource{Logs: source.Logs{Source: event.SourceIM, Files: []source.LogFile{}}}
	files, err := instancemanager.LogFiles(b)
	if err != nil {
		return logs, nil, err
	}

	devices := map[string][]kernel.DeviceMapperDevice{}
	var tracker *instancemanager.DMTracker
	var tracked instancemanager.LogFile // a file of the instance-manager that tracker follows
	collect := func() {
		if tracker == nil {
			return
		}
		for _, d := range tracker.Devices() {
			devices[d.Node] = append(devices[d.Node], kernel.DeviceMapperDevice{
				Device: d.Device, Name: d.Name, From: d.Start.Time, To: d.End.Time,
			})
		}
	}

	for _, file := range files {
		logs.Files = append(logs.Files, source.LogFile{Path: file.Path, Node: file.Node, Skip: file.Skip})
		if file.Skip != "" {
			continue
		}

		// The tracker follows the devices of one instance-manager. A node
		// has one instance-manager for each data engine. Start a new
		// tracker when the file is the first one of an instance-manager.
		if tracker == nil || file.Node != tracked.Node || file.DataEngine != tracked.DataEngine {
			collect()
			tracker = nil
			if file.Node != "" {
				tracker, tracked = instancemanager.NewDMTracker(file.Node), file
			}
		}

		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			if tracker != nil {
				if entry, parsed := instancemanager.Parse(line.Text); parsed {
					tracker.Add(entry, line.File, line.Number)
				}
			}
			if v.MentionedIn(line.Text) {
				logs.LinesLeftOut++
			}
			return nil
		})
		if err != nil {
			return logs, nil, err
		}
	}
	collect()
	return logs, devices, nil
}

// readKernelLogs reads the system log of each node and returns the events
// of the volume, in the order of the files and lines.
//
// deviceMapperDevices has the device-mapper devices of each node. With
// them, a kernel line about such a device can be an event of the volume.
//
// It also returns the lines where the kernel says that it did not write
// some lines about failed I/O or about a filesystem, in the same order.
// These lines are about the node, and not about the volume.
func readKernelLogs(b *bundle.Bundle, v *resolve.Volume, deviceMapperDevices map[string][]kernel.DeviceMapperDevice) (LogSource, []event.Event, []KernelDropped, error) {
	notLinked, fromOtherPrograms := 0, 0
	logs := LogSource{
		Logs:                   source.Logs{Source: event.SourceKernel, Files: []source.LogFile{}},
		LinesNotLinked:         &notLinked,
		LinesFromOtherPrograms: &fromOtherPrograms,
	}
	files, err := kernel.LogFiles(b)
	if err != nil {
		return logs, nil, nil, err
	}

	var events []event.Event
	dropped := []KernelDropped{}
	var tracker *kernel.Tracker
	node := ""
	for _, file := range files {
		logs.Files = append(logs.Files, source.LogFile{Path: file.Path, Node: file.Node, Skip: string(file.Skip)})

		// The tracker follows the devices of one node. Start a new one in
		// two cases:
		//   - The file is the first one of a node.
		//   - The tool skips the file. It then does not know what happened
		//     to the devices in that file, so what the tracker knows from
		//     the files before it can be out of date.
		if file.Node != node || file.Skip != "" {
			node, tracker = file.Node, kernel.NewTracker(v)
			tracker.SetDeviceMapperDevices(deviceMapperDevices[file.Node])
		}
		if file.Skip != "" {
			continue
		}

		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			kernelLine, kind := kernel.ParseLine(line.Text)
			switch kind {
			case kernel.LineNotParsed:
				logs.LinesNotParsed++
			case kernel.LineRepeated:
				logs.LinesRepeated++
			case kernel.LineOtherProgram:
				if v.MentionedIn(line.Text) {
					fromOtherPrograms++
				}
			case kernel.LineKernel:
				if d, ok := kernel.ParseDropped(kernelLine.Message); ok {
					dropped = append(dropped, KernelDropped{
						Time: kernelLine.Time, Node: file.Node,
						Name: d.Name, Lines: d.Lines, Count: d.Count,
						File: line.File, Line: line.Number, Raw: line.Text,
					})
					return nil
				}
				e, result := tracker.Match(kernelLine)
				switch result {
				case kernel.ResultEvent:
					// Match does not know where the line came from.
					e.Node, e.File, e.Line, e.Raw = file.Node, line.File, line.Number, line.Text
					events = append(events, e)
				case kernel.ResultLeftOut:
					logs.LinesLeftOut++
				case kernel.ResultNotLinked:
					notLinked++
				}
			}
			return nil
		})
		if err != nil {
			return logs, nil, nil, err
		}
	}
	logs.Events = len(events)
	return logs, events, dropped, nil
}

// nodesWithoutKernelLog returns the nodes whose kernel log the tool did not
// read, in the order of their names. kernelFiles are the system log files
// in the bundle.
//
// The nodes of the cluster are the nodes that the pods in pods.yaml ran on.
func nodesWithoutKernelLog(b *bundle.Bundle, kernelFiles []source.LogFile) ([]NodeWithoutLog, error) {
	podNodes, err := resolve.PodNodes(b)
	if err != nil {
		return nil, err
	}

	// skips has the reasons why the tool skips the files of a node. A node
	// with a file that the tool reads is in hasLog.
	hasLog := map[string]bool{}
	skips := map[string][]string{}
	for _, file := range kernelFiles {
		if file.Skip == "" {
			hasLog[file.Node] = true
		} else if !slices.Contains(skips[file.Node], file.Skip) {
			skips[file.Node] = append(skips[file.Node], file.Skip)
		}
	}

	nodes := map[string]bool{}
	for _, node := range podNodes {
		if node != "" {
			nodes[node] = true
		}
	}
	for node := range skips {
		nodes[node] = true
	}

	without := []NodeWithoutLog{}
	for _, node := range slices.Sorted(maps.Keys(nodes)) {
		switch {
		case hasLog[node]:
			// The tool read a system log of this node.
		case len(skips[node]) > 0:
			slices.Sort(skips[node])
			without = append(without, NodeWithoutLog{Node: node, Reason: systemLogNotRead + strings.Join(skips[node], ", ")})
		default:
			without = append(without, NodeWithoutLog{Node: node, Reason: noSystemLog})
		}
	}
	return without, nil
}
