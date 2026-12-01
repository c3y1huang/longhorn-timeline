package timeline

import (
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/source/instancemanager"
	"github.com/c3y1huang/longhorn-timeline/internal/source/kernel"
)

// SubsystemCheck is the result of a check of the kernel events against a
// line of an instance-manager log.
//
// The kernel log does not say which subsystem an NVMe device belongs to,
// so the tool infers it. See kernel.Tracker. The subsystem decides which
// block device belongs to the volume: the subsystem nvme1 has the block
// device nvme1n1.
//
// The line that creates a device-mapper device names an NVMe controller
// and the block device under the new device. The instance-manager asks the
// node for them, and does not read the kernel log. So the line can confirm
// what the tool inferred for that controller.
type SubsystemCheck struct {
	// Result is one of these:
	//   - "agrees": the subsystem that the tool inferred for the
	//     controller is the one in the name of the block device.
	//   - "differs": it is another one. The tool inferred wrongly for
	//     this connection, so the events on a block device of the volume
	//     may be linked to the wrong volume, or not linked.
	//   - "not checked": the tool could not compare. See Reason.
	Result string `json:"result"`

	// KernelSubsystem is the subsystem that the tool inferred for the
	// controller, for example nvme1. It is empty if Result is "not
	// checked".
	KernelSubsystem string `json:"kernelSubsystem,omitempty"`

	// Reason says why Result is "not checked". It is one of these:
	//   - "no controller or namespace on the creation line"
	//   - "no kernel log of the node"
	//   - "connect line is later": the system log has the line that
	//     connects the controller to the volume, but with a time after
	//     the line of the instance-manager. The two logs do not take
	//     their times in the same way.
	//   - "no connect line": the kernel events have no line that
	//     connects the controller to the volume at that time.
	Reason string `json:"reason,omitempty"`
}

// The values of SubsystemCheck.Result.
const (
	SubsystemAgrees     = "agrees"
	SubsystemDiffers    = "differs"
	SubsystemNotChecked = "not checked"
)

// The values of SubsystemCheck.Reason.
const (
	noControllerOnLine = "no controller or namespace on the creation line"
	noKernelLogOfNode  = "no kernel log of the node"
	connectLineLater   = "connect line is later"
	noConnectLine      = "no connect line"
)

// The values of the field "to" in the kernel events that connect and
// remove an NVMe device. kernel.Tracker sets them.
const (
	deviceConnected = "connected"
	deviceRemoved   = "removed"
)

// checkSubsystem compares the line that creates a device-mapper device of
// the volume with the kernel events of the volume.
//
// kernelEvents are the kernel events of the volume, in the order of the
// files and lines. hasKernelLog says whether the tool read a system log of
// the node of the device.
//
// It returns nil for a device on a ublk device. Such a device has no NVMe
// controller, so the tool inferred nothing for it.
//
// The check takes the last kernel event that connects or removes the
// controller, at or before the time of the line. Other events of the
// controller, such as a failed keep-alive, do not change its subsystem.
// The check can compare only if that event connects the controller to the
// volume itself. A controller name is used again after its device is
// removed, also for a replica or a snapshot of the same volume.
//
// The check uses no tolerance for the times. If the system log gave the
// connect line a time after the line of the instance-manager, the result
// is "not checked", with the reason "connect line is later". That reason
// needs the next event that connects or removes the controller to be the
// connect to the volume.
func checkSubsystem(d instancemanager.DMDevice, volume string, kernelEvents []event.Event, hasKernelLog bool) *SubsystemCheck {
	if d.Ublk {
		return nil
	}
	notChecked := func(reason string) *SubsystemCheck {
		return &SubsystemCheck{Result: SubsystemNotChecked, Reason: reason}
	}

	subsystem, ok := kernel.BlockDeviceSubsystem(d.NamespaceAtStart)
	if d.ControllerAtStart == "" || !ok {
		return notChecked(noControllerOnLine)
	}
	if !hasKernelLog {
		return notChecked(noKernelLogOfNode)
	}

	// before is the last event that connects or removes the controller at
	// or before the line, and after is the first one after the line.
	var before, after *event.Event
	for i := range kernelEvents {
		e := &kernelEvents[i]
		if e.Source != event.SourceKernel || e.Kind != event.KindNVMe || e.Node != d.Node || e.Object != d.ControllerAtStart {
			continue
		}
		if to := e.Fields["to"]; to != deviceConnected && to != deviceRemoved {
			continue
		}
		if !e.Time.After(d.Start.Time) {
			before = e
		} else if after == nil {
			after = e
		}
	}

	connectsVolume := func(e *event.Event) bool {
		return e != nil && e.Fields["to"] == deviceConnected && e.Fields["target"] == volume && e.Fields["snapshot"] == ""
	}
	switch {
	case connectsVolume(before):
		check := &SubsystemCheck{Result: SubsystemAgrees, KernelSubsystem: before.Fields["subsystem"]}
		if check.KernelSubsystem != subsystem {
			check.Result = SubsystemDiffers
		}
		return check
	case connectsVolume(after):
		return notChecked(connectLineLater)
	default:
		return notChecked(noConnectLine)
	}
}
