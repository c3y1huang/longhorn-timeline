package spdk

import (
	"regexp"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
)

// resetDone matches the message that spdk_tgt writes when it has tried to
// connect again to an NVMe target that it uses, for example to a replica
// on another node:
//
//	[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.
//	[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller successful.
//
// A reset closes the connection to the target and opens it again. In the
// brackets are the NQN of the target, its address, and the ID that the
// target gave the connection.
//
// The pattern has three groups: the NQN, the address, and the result.
var resetDone = regexp.MustCompile(`^\[([^,\]]+),([^,\]]+),cntlid:\d+\] Resetting controller (failed|successful)\.$`)

// keepAliveTimeout matches the message that spdk_tgt writes when it closes
// the connection of a host to one of its own targets, because the host
// sent nothing for too long:
//
//	Disconnecting host nqn.2023-01.io.longhorn.spdk:internal-host from subsystem nqn.2023-01.io.longhorn.spdk:volume-vol-1 due to keep alive timeout.
//
// The host is the kernel of a node, or another spdk_tgt.
//
// The pattern has one group: the NQN of the target.
var keepAliveTimeout = regexp.MustCompile(`^Disconnecting host \S+ from subsystem (\S+) due to keep alive timeout\.$`)

// Match turns a line into an event of the volume. It returns false if the
// line is not an event, or if it is about another volume.
//
// The events are of the type "connection". The object is the Longhorn
// object that the NVMe target belongs to. See resolve.FindNQN. The field
// "to" is one of these:
//
//   - "reconnect failed": spdk_tgt did not get a new connection to the
//     target. The field "addr" has the address of the target.
//   - "reconnected": spdk_tgt has a new connection to the target. The
//     field "addr" has the address of the target.
//   - "host disconnected": spdk_tgt closed the connection of a host to
//     the target. The field "reason" is "keep alive timeout".
//
// An event has the field "snapshot" if the target is a snapshot of a
// replica.
//
// For the first two, the node of the log is the node that uses the
// target, and not the node of the target. An engine uses the targets of
// its replicas.
//
// Match leaves these things out, so that a run of equal lines is one
// event in the timeline. See event.Collapse.
//
//   - The lines that say why a connection failed, for example "sock
//     connection error -111 (Connection refused)". spdk_tgt writes
//     several of them before each "Resetting controller failed", and the
//     reason changes from one try to the next.
//   - The ID of the connection.
//   - The host of a "host disconnected" event. A target can have two
//     hosts that time out in turns. The log line has the host.
//
// The caller sets the node, the file, the line number, and the raw line.
func Match(line Line, v *resolve.Volume) (event.Event, bool) {
	nqn, fields := "", map[string]string{}
	if m := resetDone.FindStringSubmatch(line.Message); m != nil {
		nqn = m[1]
		fields["addr"] = m[2]
		fields["to"] = "reconnect failed"
		if m[3] == "successful" {
			fields["to"] = "reconnected"
		}
	} else if m := keepAliveTimeout.FindStringSubmatch(line.Message); m != nil {
		nqn = m[1]
		fields["to"], fields["reason"] = "host disconnected", "keep alive timeout"
	} else {
		return event.Event{}, false
	}

	target, snapshot, ok := v.FindNQN(nqn)
	if !ok {
		return event.Event{}, false
	}
	if snapshot != "" {
		fields["snapshot"] = snapshot
	}
	return event.Event{
		Time:   line.Time,
		Source: event.SourceSPDK,
		Kind:   target.Kind,
		Object: target.Name,
		Type:   event.TypeConnection,
		Fields: fields,
	}, true
}
