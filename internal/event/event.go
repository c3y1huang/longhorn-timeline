// Package event defines a timeline row and how rows are ordered.
package event

import (
	"cmp"
	"slices"
	"time"
)

// Source is where an event came from: a log, or the YAML of the bundle.
type Source string

const (
	SourceManager Source = "manager"
	SourceKernel  Source = "kernel"
	SourceIM      Source = "im"
	SourceSPDK    Source = "spdk"

	// SourceYAML is the YAML of the bundle. Its events are not changes:
	// they say what an object was like when the bundle was collected.
	SourceYAML Source = "yaml"
)

// Kind is the kind of object an event is about.
type Kind string

const (
	KindVolume         Kind = "volume"
	KindEngine         Kind = "engine"
	KindReplica        Kind = "replica"
	KindEngineFrontend Kind = "enginefrontend"
	KindNVMe           Kind = "nvme"        // an NVMe device, for example nvme1
	KindBlockDevice    Kind = "blockdevice" // a block device, for example nvme1n1
	KindFilesystem     Kind = "filesystem"  // a filesystem; the object is the device that it is on

	// KindNode is a node of the cluster. Its events are a boot of the
	// node, and a start of a program that every volume on the node
	// needs. They are about the node, and not about one volume.
	KindNode Kind = "node"
)

// Type is what changed.
type Type string

const (
	TypeState      Type = "state"
	TypeRobustness Type = "robustness"
	TypeOwner      Type = "owner"
	TypePort       Type = "port"
	TypeRestore    Type = "restore"
	TypeMode       Type = "mode" // the mode of a replica in its engine: RW, WO, or ERR
	TypeRebuild    Type = "rebuild"
	TypeRecovery   Type = "recovery"

	// TypeLifecycle is about an object that a program makes or takes
	// away, for example an engine frontend in an instance-manager. It is
	// not TypeState, which is the state that Longhorn reports for the
	// object.
	TypeLifecycle Type = "lifecycle"

	// TypeConnection is about the connection between spdk_tgt and an
	// NVMe target. See spdk.Match.
	TypeConnection Type = "connection"

	// TypeExpansion is about a change of the size of a volume.
	TypeExpansion Type = "expansion"
)

// Event is one state change, together with the log line it came from.
type Event struct {
	Time   time.Time         `json:"time"`             // when it happened, in UTC, taken from the log line
	Node   string            `json:"node"`             // node that wrote the log line
	Source Source            `json:"source"`           // log the line came from
	Kind   Kind              `json:"kind"`             // kind of object
	Object string            `json:"object"`           // object name, for example vol-1
	Type   Type              `json:"type"`             // what changed
	Fields map[string]string `json:"fields,omitempty"` // the new values, for example port=20001

	// InferredFields lists the Fields that are not in the log line.
	// The tool worked them out, for example from an earlier line, so they
	// can be wrong or out of date.
	// For example: ["port"].
	InferredFields []string `json:"inferredFields,omitempty"`

	// CounterFields lists the Fields that count up from one log line to
	// the next, for example the attempt 3/15 of a reconnect. Two events
	// that differ only in these fields say the same thing again, so
	// Collapse makes one event of them.
	// For example: ["attempt"].
	CounterFields []string `json:"counterFields,omitempty"`

	// LastFields has the values of the CounterFields in the last event
	// of a run. Fields has the values of the first one. Collapse sets
	// it, for an event that stands for a run only.
	LastFields map[string]string `json:"lastFields,omitempty"`

	File string `json:"file"` // path of the log file in the bundle; for the source yaml, of the YAML file
	Line int    `json:"line"` // line number in File; 0 for the source yaml
	Raw  string `json:"raw"`  // the log line as written; empty for the source yaml

	// OutOfOrder is true when a previous event from the same file has a later Time.
	// Sort sets it.
	OutOfOrder bool `json:"outOfOrder,omitempty"`

	// Count and LastTime are set when the event stands for a run of
	// events that say the same thing about the object. Count is the
	// number of log lines in the run, and LastTime is the time of the
	// last one. Time, File, Line, and Raw are of the first line.
	//
	// An event that stands for one log line has no Count and no
	// LastTime. Collapse sets them.
	Count    int       `json:"count,omitempty"`
	LastTime time.Time `json:"lastTime,omitzero"`
}

// Sort arranges events in timeline order.
//
// It applies these rules:
//   - Events are ordered by time, earliest first.
//   - Events from the same file keep the order they have in that file.
//     If an event has an earlier time than an earlier event in the same
//     file, Sort keeps it in place and sets OutOfOrder.
//   - Events with the same time are ordered by file path, then by line number.
//   - Events of one file that have no line number are ordered by type.
//     These are the events from the YAML of the bundle.
//
// The result is the same on every run.
func Sort(events []Event) {
	slices.SortFunc(events, func(a, b Event) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Type, b.Type))
	})

	// An event is sorted by its own time, or by the sort time of the previous
	// event from the same file if that is later.
	type row struct {
		sortTime time.Time
		event    Event
	}
	rows := make([]row, len(events))
	for i, e := range events {
		sortTime := e.Time
		e.OutOfOrder = i > 0 && events[i-1].File == e.File && rows[i-1].sortTime.After(e.Time)
		if e.OutOfOrder {
			sortTime = rows[i-1].sortTime
		}
		rows[i] = row{sortTime, e}
	}

	// The sort is stable, so events with the same sort time stay in file and line order.
	slices.SortStableFunc(rows, func(a, b row) int {
		return a.sortTime.Compare(b.sortTime)
	})
	for i, r := range rows {
		events[i] = r.event
	}
}
