package kernel

import "regexp"

// The event field "to" has one of these values when a device was connected
// or removed.
const (
	deviceConnected = "connected"
	deviceRemoved   = "removed"
)

// deviceChange is the content of a kernel message that says that an NVMe
// device was connected or removed.
type deviceChange struct {
	device string // device name, for example nvme1
	to     string // deviceConnected or deviceRemoved
	nqn    string // NQN of the target; an NQN is the name of an NVMe target
	addr   string // address of the target; empty for a removed device
}

// connectMessage and removeMessage match the messages that the kernel
// writes when it connects a device and when it removes a device:
//
//	nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1-e-0", addr 10.42.1.21:20013
//	nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1-e-0", addr 10.42.1.21:20013, hostnqn: nqn.2014-08.org.nvmexpress:uuid:1b4e28ba-2fa1-11d2-883f-0016d3cca427
//	nvme nvme1: Removing ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1-e-0"
//
// Some kernels add the hostnqn part to the first message. A comma then
// follows the address. The comma is not part of the address.
var (
	connectMessage = regexp.MustCompile(`^nvme (nvme\d+): new ctrl: NQN "([^"]*)", addr ([^, ]+)(?:, hostnqn: \S+)?$`)
	removeMessage  = regexp.MustCompile(`^nvme (nvme\d+): Removing ctrl: NQN "([^"]*)"$`)
)

// parseDeviceChange reads a kernel message about an NVMe device that was
// connected or removed. It returns false for any other message.
//
// It reads the message for every device, whichever volume the device
// belongs to.
func parseDeviceChange(message string) (deviceChange, bool) {
	if m := connectMessage.FindStringSubmatch(message); m != nil {
		return deviceChange{device: m[1], to: deviceConnected, nqn: m[2], addr: m[3]}, true
	}
	if m := removeMessage.FindStringSubmatch(message); m != nil {
		return deviceChange{device: m[1], to: deviceRemoved, nqn: m[2]}, true
	}
	return deviceChange{}, false
}
