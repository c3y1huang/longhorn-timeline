// Package timeline builds the timeline of one volume from a support bundle.
package timeline

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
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
	"github.com/c3y1huang/longhorn-timeline/internal/source/spdk"
)

// Timeline is the events of one volume in order, together with what they
// were built from.
type Timeline struct {
	Volume string `json:"volume"` // volume name

	// DataEngine is the data engine of the volume, v1 or v2. It is left
	// out if the bundle does not say it.
	DataEngine string `json:"dataEngine,omitempty"`

	// VolumeNotInYAML says that the YAML of the bundle does not have the
	// volume, for example because it was deleted before the bundle was
	// collected. The timeline is then built from the logs alone:
	//   - DataEngine is not known.
	//   - Objects has only the volume. It does not say how many engines,
	//     engine frontends, and replicas the volume had. The events name
	//     the ones that the logs have.
	//   - The engines, engine frontends, and replicas are found by the
	//     form of their names. See resolve.Find.
	VolumeNotInYAML bool `json:"volumeNotInYAML,omitempty"`

	// Objects lists the volume and its engines, engine frontends, and
	// replicas, as they were when the bundle was collected.
	Objects []resolve.Object `json:"objects"`

	// DeviceMapperDevices lists the device-mapper devices of the volume,
	// such as dm-0, as the instance-manager logs say. A kernel line that
	// names such a device is an event of the volume because of this list.
	//
	// The list is in the order of the instance-manager log files, and for
	// each instance-manager in the order of the lines. ShowOnly does not
	// change it.
	DeviceMapperDevices []DeviceMapperDevice `json:"deviceMapperDevices"`

	// LogSources has one entry for each source of events, in the order
	// of Sources: the longhorn-manager logs, the kernel logs, the
	// instance-manager logs, the spdk_tgt logs, and the YAML. An entry
	// says which files the bundle has and what the tool found in them.
	// Each log file that the tool read has the time of its last line:
	// the timeline cannot show what happened after the logs end.
	//
	// The entry of the YAML has the file of the volumes, and no file if
	// the YAML does not have the volume. It has no lines, so its
	// LinesLeftOut is always 0. See yamlEvents.
	LogSources []LogSource `json:"logSources"`

	// ShownSources lists the sources whose events are in Events. It
	// is all of Sources unless ShowOnly removed the events of some.
	ShownSources []event.Source `json:"shownSources"`

	// NodesWithoutLog lists the nodes where the tool did not read the
	// log of one or more log sources, and says which ones. The timeline
	// has no events of those sources from these nodes, whatever happened
	// on them.
	NodesWithoutLog []NodeWithoutLog `json:"nodesWithoutLog"`

	// LateLogs lists the logs of a node that start after the first event
	// of the volume. The timeline has no events of such a log from the
	// time before it starts, whatever happened then. See lateLogs.
	LateLogs []LateLog `json:"lateLogs"`

	// KernelDropped lists the times when the kernel said that it did not
	// write some lines about failed I/O or about a filesystem. The events
	// of those lines are not in the timeline, so the timeline shows fewer
	// events than there were.
	//
	// The list is in the order of the nodes, and for each node in the
	// order of the lines in its system log. ShowOnly does not change it.
	KernelDropped []KernelDropped `json:"kernelDropped"`

	// Events are the events of the volume, in order. A run of events
	// that say the same thing about one object is one event here, with
	// the number of log lines in Count. See event.Collapse and
	// CollapseGap. So Events can have fewer entries than the log lines
	// that LogSources counts as events.
	//
	// The events of the kind "node" are not about the volume. They are
	// the boots of the nodes and the starts of the instance-manager and
	// spdk_tgt processes, of every node and at any time. They are here
	// because they explain events of the volume. See nodeEvent.
	Events []event.Event `json:"events"`
}

// CollapseGap is the longest time between two events of one run. See
// event.Collapse. A program that tries again after a failure waits
// seconds, or a few minutes at most, so a longer time between two equal
// events means that the second one is a new failure.
const CollapseGap = 5 * time.Minute

// The values of the field "to" of a node event. See nodeEvent.
const (
	NodeBooted                 = "booted"
	NodeInstanceManagerStarted = "instance-manager started"
	NodeSPDKStarted            = "spdk_tgt started"
)

// nodeEvent returns the event for a line that says that something on a
// node started. The object of the event is the node. what is one of
// these:
//   - "booted", from the kernel log: the line is the first line that
//     the kernel writes after a boot. A boot removes every device of
//     the node.
//   - "instance-manager started", from an instance-manager log: the line
//     is the first line that the process writes. See
//     instancemanager.IsStart. An instance-manager that starts has lost
//     its engines, engine frontends, and replicas. The event has the
//     field "dataEngine" if the data engine of the instance-manager is
//     known.
//   - "spdk_tgt started", from an spdk_tgt log: the line is the first
//     line that the process writes. See spdk.IsStart. An spdk_tgt that
//     starts has lost every target and every connection.
//
// The timeline has the instance-managers of the data engine of the
// volume, and the ones whose data engine is not known. A node has one
// instance-manager for each data engine. It has the spdk_tgt processes
// only for a volume of the v2 data engine: the other volumes do not use
// spdk_tgt.
//
// If the data engine of the volume is not known, the timeline has the
// instance-managers of every data engine, and the spdk_tgt processes. A
// start that is hidden is worse than a start that the volume did not
// see.
//
// Some things to know about these events:
//   - They do not say why a process started.
//   - The timeline has every start that the logs have, on every node,
//     also the first one after Longhorn was installed. So the node
//     events before the first event of the volume are the start of the
//     cluster.
//   - A node file has the starts of the processes before the last one,
//     but a pod log starts with its container. So an instance-manager
//     that has only a pod log shows its last start only.
//   - The node is empty for a pod log whose node is not known.
//   - They do not count as lines about the volume: a volume name that
//     is in no log and not in the YAML is still an error. See Build.
func nodeEvent(source event.Source, node, what string, at time.Time, line bundle.Line) event.Event {
	return event.Event{
		Time: at, Node: node, Source: source,
		Kind: event.KindNode, Object: node, Type: event.TypeState,
		Fields: map[string]string{"to": what},
		File:   line.File, Line: line.Number, Raw: line.Text,
	}
}

// DeviceMapperDevice says that a device-mapper device of a node was the
// device of the volume for some time. See instancemanager.DMDevice.
//
// It is here so that a reader can check a kernel event on such a device,
// and a kernel line that is not linked: Start and End are the lines of the
// instance-manager log that the link is from.
type DeviceMapperDevice struct {
	Node   string `json:"node"`
	Device string `json:"device"` // name of the device in the kernel, for example dm-0
	Name   string `json:"name"`   // name that the instance-manager gave the device: the volume name

	// Start is the line where the instance-manager began to create the
	// device.
	Start LogPosition `json:"start"`

	// End is the line that ended the time of the device. End.Reason says
	// which line it is:
	//   - "removing": the line where the instance-manager began to remove
	//     the device. No line says that the removal worked: see the
	//     "still busy" event of instancemanager.DMTracker.
	//   - "replaced": the Start of the device that took its place. The
	//     instance-manager log has no line that removes this device.
	//   - "boot": the first line that the kernel wrote after a boot of
	//     the node. A boot removes every device-mapper device, and the
	//     instance-manager log has no line for it. The device was gone a
	//     short time before this line.
	//
	// A boot ends a device only if the tool read the system log of the
	// node. Without that log, a device that went away in a boot has a
	// later end, or no end.
	//
	// End is nil if the logs have no end of the device. That does not
	// mean that the device was still there when the bundle was collected.
	End *LogPosition `json:"end,omitempty"`
}

// The values of LogPosition.Reason for the end of a device-mapper device.
const (
	EndRemoving = instancemanager.EndRemoving
	EndReplaced = instancemanager.EndReplaced
	EndBoot     = "boot"
)

// LogPosition is a line of a log about a device-mapper device. It is a
// line of an instance-manager log, or the line of a boot in a system log.
type LogPosition struct {
	Time time.Time `json:"time"` // time on the line, in UTC
	File string    `json:"file"` // path of the log file in the bundle
	Line int       `json:"line"` // line number in File

	// Reason says why the device ended. Only the end of a device has it.
	// See DeviceMapperDevice.End.
	Reason string `json:"reason,omitempty"`

	// Controller and Namespace are the NVMe controller and the NVMe block
	// device that the line names, for example nvme0 and nvme0n1. Only
	// the line that creates a device has them: they are what was under
	// the device-mapper device at that time. The instance-manager can
	// put another block device under the device later, with no new line
	// that creates a device.
	Controller string `json:"controller,omitempty"`
	Namespace  string `json:"namespace,omitempty"`

	// SubsystemCheck says whether Controller and Namespace agree with
	// what the tool inferred from the kernel log. Only the line that
	// creates a device has it. It is nil for a device on a ublk device,
	// which has no NVMe controller.
	SubsystemCheck *SubsystemCheck `json:"subsystemCheck,omitempty"`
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

	// Events is the number of log lines of this kind of log that are
	// events in the timeline. Timeline.Events can have fewer entries from
	// this log: a run of equal events is one entry there.
	Events int `json:"events"`

	// LinesLeftOut is the number of log lines that are about the volume
	// but are not events. A high number means that the logs say more about
	// the volume than the timeline shows.
	//
	// "About the volume" depends on the kind of log:
	//   - manager: the line has the name of the volume or of one of its
	//     objects.
	//   - im: the same as for manager. Only a few kinds of lines are
	//     events so far, so this number is high.
	//   - spdk: the line has the NQN of a target of the volume, or the
	//     name of a bdev of the volume. See spdk.Mentions. Only a few
	//     kinds of lines are events so far.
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

// NodeWithoutLog is a node where the tool did not read the log of one or
// more log sources.
type NodeWithoutLog struct {
	Node string `json:"node"`

	// Missing has the logs that the tool did not read, in the order of
	// Sources. It has one entry or more.
	Missing []MissingLog `json:"missing"`
}

// MissingLog is the log of one log source that the tool did not read for
// a node.
//
// The tool looks for these logs on each node:
//   - manager: the log of a longhorn-manager pod.
//   - kernel: a system log.
//   - im: the log of the instance-manager of the data engine of the
//     volume. A node has one instance-manager for each data engine.
//   - spdk: the spdk_tgt log, only for a volume of the v2 data engine.
//
// If the data engine of the volume is not known, the tool looks for the
// instance-manager of each data engine, and for the spdk_tgt log. So an
// entry can be about a log that the cluster never had: a cluster that
// uses only one data engine has no instance-manager of the other one.
//
// A pod log whose node is not known counts for no node. So a node can be
// in the list when the bundle has its log.
type MissingLog struct {
	Source event.Source `json:"source"`

	// DataEngine is the data engine of the instance-manager, v1 or v2.
	// Only an entry of the source im has it.
	DataEngine string `json:"dataEngine,omitempty"`

	// Reasons says why the tool skips the files, for example
	// "compressed". It is empty if the bundle has no file of this log
	// for the node.
	Reasons []string `json:"reasons,omitempty"`
}

// dataEngines are the data engines of Longhorn.
var dataEngines = []string{"v1", spdk.DataEngine}

// LateLog is the log of one log source on one node that starts after the
// first event of the volume.
type LateLog struct {
	Node   string       `json:"node"`
	Source event.Source `json:"source"`

	// DataEngine is the data engine of the instance-manager, v1 or v2.
	// Only an entry of the source im can have it. It is empty if the
	// data engine of the instance-manager is not known.
	DataEngine string `json:"dataEngine,omitempty"`

	// FirstTime is the earliest time on a line of the log, in UTC.
	FirstTime time.Time `json:"firstTime"`
}

// lateLogs returns the logs that start after the first event of the
// volume, in the order of the nodes, and for each node in the order of
// Sources.
//
// The log of a log source on a node is all the files of that source and
// node that the tool read. It starts with the earliest time on a line of
// one of these files. A log starts late for reasons like these:
//   - A pod log starts with its container. The lines of the container
//     before it are gone, unless the bundle has them in a file of their
//     own.
//   - A log file that became too large was replaced, and the old file
//     is not in the bundle.
//
// The first event of the volume is the first event that is not about a
// node and not from the YAML. An event of the volume from before a log
// starts shows that the volume was there, so the log would have had
// lines about that time.
//
// It applies these rules:
//   - The instance-manager logs are those of the data engine of the
//     volume, and those whose data engine is not known. If the data
//     engine of the volume is not known, they are the logs of every
//     data engine. Each instance-manager has its own entry.
//   - The spdk_tgt logs count only if the volume can use spdk_tgt.
//   - A file whose node is not known is left out: the tool cannot say
//     which log it is a part of.
//   - A node with no log of a source is not here. It is in
//     NodesWithoutLog.
//
// events are the events of the timeline, in order. instanceManagers has
// the earliest time of the log of each instance-manager.
func lateLogs(events []event.Event, dataEngine string, managerFiles, kernelFiles []source.LogFile, instanceManagers map[instanceManagerOfNode]time.Time, spdkFiles []source.LogFile) []LateLog {
	late := []LateLog{}
	firstOfVolume := slices.IndexFunc(events, func(e event.Event) bool {
		return e.Kind != event.KindNode && e.Source != event.SourceYAML
	})
	if firstOfVolume < 0 {
		return late
	}
	firstEvent := events[firstOfVolume].Time

	add := func(node string, logSource event.Source, dataEngine string, start time.Time) {
		if start.After(firstEvent) {
			late = append(late, LateLog{Node: node, Source: logSource, DataEngine: dataEngine, FirstTime: start})
		}
	}
	for node, start := range logStarts(managerFiles) {
		add(node, event.SourceManager, "", start)
	}
	for node, start := range logStarts(kernelFiles) {
		add(node, event.SourceKernel, "", start)
	}
	for im, start := range instanceManagers {
		if dataEngine == "" || im.dataEngine == "" || im.dataEngine == dataEngine {
			add(im.node, event.SourceIM, im.dataEngine, start)
		}
	}
	if dataEngine == "" || dataEngine == spdk.DataEngine {
		for node, start := range logStarts(spdkFiles) {
			add(node, event.SourceSPDK, "", start)
		}
	}

	slices.SortFunc(late, func(x, y LateLog) int {
		return cmp.Or(
			cmp.Compare(x.Node, y.Node),
			cmp.Compare(slices.Index(Sources, x.Source), slices.Index(Sources, y.Source)),
			cmp.Compare(x.DataEngine, y.DataEngine),
		)
	})
	return late
}

// logStarts returns the earliest time of the files of each node. files
// are the log files of one log source. A file with no known node, and a
// file with no time, do not count.
func logStarts(files []source.LogFile) map[string]time.Time {
	starts := map[string]time.Time{}
	for _, f := range files {
		if f.Node != "" {
			starts[f.Node] = earlier(starts[f.Node], f.FirstTime)
		}
	}
	// A node whose files have no time has no start.
	maps.DeleteFunc(starts, func(_ string, start time.Time) bool { return start.IsZero() })
	return starts
}

// Sources lists the sources of events, in the order of
// Timeline.LogSources: the logs that Build reads, and the YAML of the
// bundle.
//
// Build also reads the instance-manager logs to find out which volume a
// device-mapper device in the kernel log belongs to.
var Sources = []event.Source{event.SourceManager, event.SourceKernel, event.SourceIM, event.SourceSPDK, event.SourceYAML}

// Build reads the bundle and returns the timeline of one volume.
//
// It does these steps:
//  1. Find the volume and its objects.
//  2. Read every line of every longhorn-manager log.
//  3. Read every line of every instance-manager log, to find the
//     device-mapper devices of each node.
//  4. Read every line of the system log of every node.
//  5. Read every line of every spdk_tgt log.
//  6. Turn each line that reports a change to the volume into an event.
//  7. Add the state and the robustness that the YAML has for the volume.
//     See yamlEvents.
//  8. Check the device-mapper devices of the volume against the kernel
//     events. See SubsystemCheck.
//  9. Put the events in order.
//  10. Say how long each restore, rebuild, recovery, and expansion took.
//     See addDurations.
//  11. Make one event of each run of equal events. See event.Collapse.
//
// Build returns an error if the volume is not in the bundle: the YAML does
// not have it, and no log line mentions it. A volume that only the logs
// have gets a timeline with VolumeNotInYAML set. The node events do not
// mention the volume: every bundle has them, for any name.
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
	instanceManager, err := readInstanceManagerLogs(b, v)
	if err != nil {
		return nil, err
	}
	kernelLogs, kernelEvents, kernelDropped, boots, err := readKernelLogs(b, v, instanceManager.devicesByNode)
	if err != nil {
		return nil, err
	}
	spdkLogs, spdkEvents, spdkStarts, err := readSPDKLogs(b, v)
	if err != nil {
		return nil, err
	}
	logSources := []LogSource{managerLogs, kernelLogs, instanceManager.logs, spdkLogs}
	// The counts do not have the node events yet, so they say whether a
	// line is about the volume.
	if v.NotInYAML && !mentioned(logSources) {
		return nil, notInBundle(b, volumeName)
	}
	logSources[1].Events += len(boots)
	logSources[2].Events += len(instanceManager.starts)
	logSources[3].Events += len(spdkStarts)
	yamlSource, fromYAML, err := yamlEvents(b, v)
	if err != nil {
		return nil, err
	}
	logSources = append(logSources, yamlSource)
	// The nodes of the cluster are the nodes that the pods in pods.yaml
	// ran on.
	podNodes, err := resolve.PodNodes(b)
	if err != nil {
		return nil, err
	}
	withoutLog := nodesWithoutLog(slices.Collect(maps.Values(podNodes)), v.DataEngine,
		managerLogs.Files, kernelLogs.Files, instanceManager.read, spdkLogs.Files)

	// The check needs the kernel events in the order of the files and
	// lines, so it comes before the sort.
	devices := []DeviceMapperDevice{}
	for _, d := range instanceManager.volumeDevices {
		check := checkSubsystem(d, v.Name, kernelEvents, hasLog(kernelLogs.Files, d.Node))
		devices = append(devices, endAtBoot(volumeDevice(d, check), boots))
	}

	events := slices.Concat(managerEvents, kernelEvents, instanceManager.events, spdkEvents, fromYAML,
		boots, instanceManager.starts, spdkStarts)
	event.Sort(events)
	addDurations(events)
	events = event.Collapse(events, CollapseGap)
	late := lateLogs(events, v.DataEngine, managerLogs.Files, kernelLogs.Files, instanceManager.firstTimes, spdkLogs.Files)

	return &Timeline{
		Volume:              v.Name,
		DataEngine:          v.DataEngine,
		VolumeNotInYAML:     v.NotInYAML,
		Objects:             v.Objects,
		DeviceMapperDevices: devices,
		LogSources:          logSources,
		ShownSources:        slices.Clone(Sources),
		NodesWithoutLog:     withoutLog,
		LateLogs:            late,
		KernelDropped:       kernelDropped,
		Events:              events,
	}, nil
}

// metadataFile is the file at the bundle root that describes the bundle.
// Package contents reads the same file for the list command.
const metadataFile = "metadata.yaml"

// yamlEvents returns the state and the robustness of the volume as the
// YAML of the bundle has them: one event for each. They are the only
// statement of what the volume was like at the end. The last event of a
// log is the last change that a program wrote, and a volume can change
// with no log line.
//
// Some things to know about these events:
//   - Their time is the time in metadata.yaml, which is when the
//     collection of the bundle began. The YAML was read at that time or
//     shortly after it. So an event of a log with a later time can be
//     from before the YAML was read.
//   - They are not changes. The volume can have been in this state for
//     a long time.
//   - They have no node, no line number, and no raw line. Their file is
//     the YAML file of the volumes.
//
// The result has no events in these cases:
//   - The YAML does not have the volume.
//   - The bundle has no metadata.yaml, or the file has no time that the
//     tool can read. The events then have no place in the timeline.
//
// A value that the YAML does not have gives no event.
func yamlEvents(b *bundle.Bundle, v *resolve.Volume) (LogSource, []event.Event, error) {
	logs := LogSource{Logs: source.Logs{Source: event.SourceYAML, Files: []source.LogFile{}}}
	if v.NotInYAML {
		return logs, nil, nil
	}
	logs.Files = append(logs.Files, source.LogFile{Path: resolve.VolumesFile})

	var metadata struct {
		CreatedAt string `yaml:"bundlecreatedat"`
	}
	if err := b.ReadYAML(metadataFile, &metadata); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return logs, nil, err
	}
	collectedAt, err := time.Parse(time.RFC3339, metadata.CreatedAt)
	if err != nil {
		return logs, nil, nil
	}

	var events []event.Event
	for _, status := range []struct {
		eventType event.Type
		value     string
	}{
		{event.TypeState, v.State},
		{event.TypeRobustness, v.Robustness},
	} {
		if status.value == "" {
			continue
		}
		events = append(events, event.Event{
			Time: collectedAt.UTC(), Source: event.SourceYAML,
			Kind: event.KindVolume, Object: v.Name, Type: status.eventType,
			Fields: map[string]string{"to": status.value},
			File:   resolve.VolumesFile,
		})
	}
	logs.Events = len(events)
	return logs, events, nil
}

// mentioned reports whether a line of any log is about the volume: an
// event, a line left out, or a line of another program in a system log.
func mentioned(logSources []LogSource) bool {
	for _, logs := range logSources {
		if logs.Events > 0 || logs.LinesLeftOut > 0 {
			return true
		}
		if logs.LinesFromOtherPrograms != nil && *logs.LinesFromOtherPrograms > 0 {
			return true
		}
	}
	return false
}

// notInBundle returns the error for a volume that the YAML does not have
// and that no log line mentions. That is most likely a typing mistake, so
// the error lists the volumes that the YAML has.
func notInBundle(b *bundle.Bundle, volumeName string) error {
	volumes, err := resolve.Volumes(b)
	if err != nil {
		return err
	}
	inYAML := "none"
	if len(volumes) > 0 {
		names := make([]string, len(volumes))
		for i, volume := range volumes {
			names[i] = volume.Name
		}
		inYAML = strings.Join(names, ", ")
	}
	return fmt.Errorf("volume %q is not in the bundle: the YAML does not have it, and no log line mentions it; volumes in the YAML: %s", volumeName, inYAML)
}

// ShowOnly removes the events that do not come from the given log sources.
//
// It sets ShownSources to the given sources, in the order of Sources and
// without duplicates. LogSources, DeviceMapperDevices,
// NodesWithoutLog, LateLogs, and KernelDropped do not change: they
// still say what the tool read, including the number of events that are
// now hidden.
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

		var first, last time.Time
		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			entry, parsed := logline.Parse(line.Text)
			if parsed {
				first, last = earlier(first, entry.Time), later(last, entry.Time)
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
		logs.Files[len(logs.Files)-1].FirstTime = first
		logs.Files[len(logs.Files)-1].LastTime = last
	}
	logs.Events = len(events)
	return logs, events, nil
}

// later returns the later one of two times.
func later(x, y time.Time) time.Time {
	if y.After(x) {
		return y
	}
	return x
}

// earlier returns the earlier one of two times. A zero time is no time:
// earlier returns the other one.
func earlier(x, y time.Time) time.Time {
	if y.IsZero() || (!x.IsZero() && !y.Before(x)) {
		return x
	}
	return y
}

// instanceManagerLogs is what readInstanceManagerLogs found.
type instanceManagerLogs struct {
	logs LogSource

	// events are the events of the volume, in the order of the files and
	// lines.
	events []event.Event

	// volumeDevices are the device-mapper devices of the volume, in the
	// order of the files and lines. See volumeDevice.
	volumeDevices []instancemanager.DMDevice

	// devicesByNode has the device-mapper devices of all volumes, for the
	// kernel.Tracker of each node.
	devicesByNode map[string][]kernel.DeviceMapperDevice

	// starts are the starts of the instance-managers, in the order of
	// the files and lines. See nodeEvent.
	starts []event.Event

	// read has the instance-managers whose log the tool read. An
	// instance-manager whose node is not known is not in it.
	read map[instanceManagerOfNode]bool

	// firstTimes has the earliest time on a line of the log of each
	// instance-manager in read. An instance-manager whose log has no
	// line with a time is not in it.
	firstTimes map[instanceManagerOfNode]time.Time
}

// instanceManagerOfNode names one instance-manager. A node has one for
// each data engine. dataEngine is empty if it is not known.
type instanceManagerOfNode struct{ node, dataEngine string }

// readInstanceManagerLogs reads the instance-manager logs. It returns the
// events of the volume, the device-mapper devices that the
// instance-managers created, and the starts of the instance-managers.
//
// The events are from two places. The lines about a device-mapper device
// of the volume are read in order. See instancemanager.DMTracker. The
// other events are the lines in the patterns of instancemanager.Match.
// Every other line that mentions the volume is a line left out.
//
// A pod log whose node is not known gives no device-mapper devices and no
// events about them, because the device names of a node mean nothing on
// another node. Its other events have no node.
//
// The tool reads the logs of the instance-managers of every data engine.
// A start is in the result only if the instance-manager can have the
// volume: its data engine is the data engine of the volume, or one of
// the two is not known.
func readInstanceManagerLogs(b *bundle.Bundle, v *resolve.Volume) (instanceManagerLogs, error) {
	result := instanceManagerLogs{
		logs:          LogSource{Logs: source.Logs{Source: event.SourceIM, Files: []source.LogFile{}}},
		devicesByNode: map[string][]kernel.DeviceMapperDevice{},
		read:          map[instanceManagerOfNode]bool{},
		firstTimes:    map[instanceManagerOfNode]time.Time{},
	}
	logs := &result.logs
	files, err := instancemanager.LogFiles(b)
	if err != nil {
		return result, err
	}

	var tracker *instancemanager.DMTracker
	var tracked instancemanager.LogFile // a file of the instance-manager that tracker follows
	collect := func() {
		if tracker == nil {
			return
		}
		for _, d := range tracker.Devices() {
			result.devicesByNode[d.Node] = append(result.devicesByNode[d.Node], kernel.DeviceMapperDevice{
				Device: d.Device, Name: d.Name, From: d.Start.Time, To: d.End.Time,
			})
			if d.Name == v.Name {
				result.volumeDevices = append(result.volumeDevices, d)
			}
		}
	}

	for _, file := range files {
		logs.Files = append(logs.Files, source.LogFile{Path: file.Path, Node: file.Node, Skip: file.Skip})
		if file.Skip != "" {
			continue
		}
		if file.Node != "" {
			result.read[instanceManagerOfNode{file.Node, file.DataEngine}] = true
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

		var first, last time.Time
		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			if entry, parsed := instancemanager.Parse(line.Text); parsed {
				first, last = earlier(first, entry.Time), later(last, entry.Time)
				if instancemanager.IsStart(entry) {
					if file.DataEngine == "" || v.DataEngine == "" || file.DataEngine == v.DataEngine {
						start := nodeEvent(event.SourceIM, file.Node, NodeInstanceManagerStarted, entry.Time, line)
						if file.DataEngine != "" {
							start.Fields["dataEngine"] = file.DataEngine
						}
						result.starts = append(result.starts, start)
					}
					return nil
				}
				e, ok := event.Event{}, false
				if tracker != nil {
					// The tracker must see the lines of all volumes. It
					// returns an event for a device of any volume.
					e, ok = tracker.Add(entry, line.File, line.Number)
					ok = ok && e.Fields["target"] == v.Name
				}
				if !ok {
					e, ok = instancemanager.Match(entry, v)
				}
				if ok {
					// Add and Match do not know where the line came from.
					e.Node, e.File, e.Line, e.Raw = file.Node, line.File, line.Number, line.Text
					result.events = append(result.events, e)
					return nil
				}
			}
			if v.MentionedIn(line.Text) {
				logs.LinesLeftOut++
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		logs.Files[len(logs.Files)-1].FirstTime = first
		logs.Files[len(logs.Files)-1].LastTime = last
		if im := (instanceManagerOfNode{file.Node, file.DataEngine}); file.Node != "" && !first.IsZero() {
			result.firstTimes[im] = earlier(result.firstTimes[im], first)
		}
	}
	collect()
	logs.Events = len(result.events)
	return result, nil
}

// volumeDevice returns a device-mapper device of the volume in the form of
// Timeline.DeviceMapperDevices, with the result of checkSubsystem.
func volumeDevice(d instancemanager.DMDevice, check *SubsystemCheck) DeviceMapperDevice {
	device := DeviceMapperDevice{
		Node: d.Node, Device: d.Device, Name: d.Name,
		Start: LogPosition{
			Time: d.Start.Time, File: d.Start.File, Line: d.Start.Line,
			Controller: d.ControllerAtStart, Namespace: d.NamespaceAtStart,
			SubsystemCheck: check,
		},
	}
	if !d.End.Time.IsZero() {
		device.End = &LogPosition{Time: d.End.Time, File: d.End.File, Line: d.End.Line, Reason: d.EndReason}
	}
	return device
}

// endAtBoot ends the device at the first boot of its node that came while
// the device was there. A boot removes every device-mapper device, and the
// instance-manager log has no line for it.
//
// boots are the boots of all nodes, for each node in the order of time.
// See nodeEvent. The device does not change if its node has no boot
// between its start and its end.
func endAtBoot(device DeviceMapperDevice, boots []event.Event) DeviceMapperDevice {
	for _, boot := range boots {
		if boot.Node != device.Node || !boot.Time.After(device.Start.Time) {
			continue
		}
		if device.End == nil || boot.Time.Before(device.End.Time) {
			device.End = &LogPosition{Time: boot.Time, File: boot.File, Line: boot.Line, Reason: EndBoot}
		}
		break
	}
	return device
}

// readKernelLogs reads the system log of each node and returns the events
// of the volume, in the order of the files and lines.
//
// deviceMapperDevices has the device-mapper devices of each node. With
// them, a kernel line about such a device can be an event of the volume.
//
// It also returns the lines where the kernel says that it did not write
// some lines about failed I/O or about a filesystem, in the same order.
// These lines are about the node, and not about the volume. The boots of
// the nodes are the last result, in the same order.
func readKernelLogs(b *bundle.Bundle, v *resolve.Volume, deviceMapperDevices map[string][]kernel.DeviceMapperDevice) (LogSource, []event.Event, []KernelDropped, []event.Event, error) {
	notLinked, fromOtherPrograms := 0, 0
	logs := LogSource{
		Logs:                   source.Logs{Source: event.SourceKernel, Files: []source.LogFile{}},
		LinesNotLinked:         &notLinked,
		LinesFromOtherPrograms: &fromOtherPrograms,
	}
	files, err := kernel.LogFiles(b)
	if err != nil {
		return logs, nil, nil, nil, err
	}

	var events []event.Event
	var boots []event.Event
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

		var first, last time.Time
		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			kernelLine, kind := kernel.ParseLine(line.Text)
			// The file ends with its last line, whatever program wrote
			// that line. A line that the tool cannot read has no time.
			first, last = earlier(first, kernelLine.Time), later(last, kernelLine.Time)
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
				// The tracker must see the boot too: a boot removes
				// every device.
				if kernel.IsBoot(kernelLine.Message) {
					boots = append(boots, nodeEvent(event.SourceKernel, file.Node, NodeBooted, kernelLine.Time, line))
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
			return logs, nil, nil, nil, err
		}
		logs.Files[len(logs.Files)-1].FirstTime = first
		logs.Files[len(logs.Files)-1].LastTime = last
	}
	logs.Events = len(events)
	return logs, events, dropped, boots, nil
}

// readSPDKLogs reads the spdk_tgt log of each node and returns the events
// of the volume, in the order of the files and lines. Every other line
// that mentions the volume is a line left out.
//
// The starts of the spdk_tgt processes are the last result, in the same
// order. They are there only if the volume can use spdk_tgt. See
// nodeEvent.
func readSPDKLogs(b *bundle.Bundle, v *resolve.Volume) (LogSource, []event.Event, []event.Event, error) {
	logs := LogSource{Logs: source.Logs{Source: event.SourceSPDK, Files: []source.LogFile{}}}
	files, err := spdk.LogFiles(b)
	if err != nil {
		return logs, nil, nil, err
	}

	var events []event.Event
	var starts []event.Event
	for _, file := range files {
		logs.Files = append(logs.Files, source.LogFile{Path: file.Path, Node: file.Node})

		var first, last time.Time
		err := b.ReadLines(file.Path, func(line bundle.Line) error {
			// A line without a time is an empty line or the JSON text
			// of an answer. See spdk.ParseLine.
			spdkLine, parsed := spdk.ParseLine(line.Text)
			if !parsed {
				return nil
			}
			first, last = earlier(first, spdkLine.Time), later(last, spdkLine.Time)
			if spdk.IsStart(spdkLine) {
				if v.DataEngine == "" || v.DataEngine == spdk.DataEngine {
					starts = append(starts, nodeEvent(event.SourceSPDK, file.Node, NodeSPDKStarted, spdkLine.Time, line))
				}
				return nil
			}
			if e, ok := spdk.Match(spdkLine, v); ok {
				// Match does not know where the line came from.
				e.Node, e.File, e.Line, e.Raw = file.Node, line.File, line.Number, line.Text
				events = append(events, e)
			} else if spdk.Mentions(spdkLine.Message, v) {
				logs.LinesLeftOut++
			}
			return nil
		})
		if err != nil {
			return logs, nil, nil, err
		}
		logs.Files[len(logs.Files)-1].FirstTime = first
		logs.Files[len(logs.Files)-1].LastTime = last
	}
	logs.Events = len(events)
	return logs, events, starts, nil
}

// hasLog reports whether the tool read a log file of the node. files are
// the log files of one log source in the bundle.
func hasLog(files []source.LogFile, node string) bool {
	for _, f := range files {
		if f.Node == node && f.Skip == "" {
			return true
		}
	}
	return false
}

// nodesWithoutLog returns the nodes where the tool did not read the log of
// one or more log sources, in the order of their names. See MissingLog
// for the logs that it looks for.
//
// clusterNodes are the nodes of the cluster, in any order and with
// duplicates. A node that only a log file names is a node too.
// dataEngine is the data engine of the volume, or empty if it is not
// known. The files are the log files in the bundle, and instanceManagers
// has the instance-managers whose log the tool read.
func nodesWithoutLog(clusterNodes []string, dataEngine string, managerFiles, kernelFiles []source.LogFile, instanceManagers map[instanceManagerOfNode]bool, spdkFiles []source.LogFile) []NodeWithoutLog {
	nodes := map[string]bool{}
	for _, node := range clusterNodes {
		nodes[node] = true
	}
	for _, files := range [][]source.LogFile{managerFiles, kernelFiles, spdkFiles} {
		for _, file := range files {
			nodes[file.Node] = true
		}
	}
	for im := range instanceManagers {
		nodes[im.node] = true
	}
	delete(nodes, "") // a pod that ran on no node, or a pod log whose node is not known

	// kernelSkips has the reasons why the tool skips the system log files
	// of a node.
	kernelSkips := map[string][]string{}
	for _, file := range kernelFiles {
		if file.Skip != "" && !slices.Contains(kernelSkips[file.Node], file.Skip) {
			kernelSkips[file.Node] = append(kernelSkips[file.Node], file.Skip)
		}
	}

	// A volume whose data engine is not known can be on the
	// instance-manager of any data engine, and can use spdk_tgt. A log
	// that is missing and not named is worse than a name too many.
	instanceManagerEngines := []string{dataEngine}
	if dataEngine == "" {
		instanceManagerEngines = dataEngines
	}
	usesSPDK := dataEngine == "" || dataEngine == spdk.DataEngine

	without := []NodeWithoutLog{}
	for _, node := range slices.Sorted(maps.Keys(nodes)) {
		var missing []MissingLog
		if !hasLog(managerFiles, node) {
			missing = append(missing, MissingLog{Source: event.SourceManager})
		}
		if !hasLog(kernelFiles, node) {
			slices.Sort(kernelSkips[node])
			missing = append(missing, MissingLog{Source: event.SourceKernel, Reasons: kernelSkips[node]})
		}
		for _, engine := range instanceManagerEngines {
			// A log whose data engine is not known can be the log of
			// this instance-manager.
			if !instanceManagers[instanceManagerOfNode{node, engine}] && !instanceManagers[instanceManagerOfNode{node, ""}] {
				missing = append(missing, MissingLog{Source: event.SourceIM, DataEngine: engine})
			}
		}
		if usesSPDK && !hasLog(spdkFiles, node) {
			missing = append(missing, MissingLog{Source: event.SourceSPDK})
		}
		if len(missing) > 0 {
			without = append(without, NodeWithoutLog{Node: node, Missing: missing})
		}
	}
	return without
}
