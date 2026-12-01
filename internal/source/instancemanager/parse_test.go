package instancemanager

import (
	"testing"
	"time"
)

// The lines in these tests are from a support bundle of Longhorn v1.13.1.

const (
	runtimeTimestamp = "2026-11-25T07:20:06.217432930Z "

	tlsLine = `time="2026-11-25T07:20:06.217299435Z" level=warning msg="Failed to initialize TLS from /tls-files/; starting without TLS" func=cmd.start file="start.go:176" error="failed to initialize server TLS from /tls-files/: open /tls-files/tls.crt: no such file or directory"`

	// The first line that the instance-manager writes has no prefix.
	firstLine = `time="2026-11-25T07:20:06.217172684Z" level=info msg="Storing process logs at path: /var/log/instances" func=util.SetUpLogger file="log.go:62"`
)

func TestParse(t *testing.T) {
	tests := []struct {
		name        string
		line        string
		wantTime    string
		wantLevel   string
		wantMessage string
	}{
		{
			name:        "node file line",
			line:        linePrefix + tlsLine,
			wantTime:    "2026-11-25T07:20:06.217299435Z",
			wantLevel:   "warning",
			wantMessage: "Failed to initialize TLS from /tls-files/; starting without TLS",
		},
		{
			name:        "pod log line",
			line:        runtimeTimestamp + linePrefix + tlsLine,
			wantTime:    "2026-11-25T07:20:06.217299435Z",
			wantLevel:   "warning",
			wantMessage: "Failed to initialize TLS from /tls-files/; starting without TLS",
		},
		{
			name:        "node file line without the prefix",
			line:        firstLine,
			wantTime:    "2026-11-25T07:20:06.217172684Z",
			wantLevel:   "info",
			wantMessage: "Storing process logs at path: /var/log/instances",
		},
		{
			name:        "pod log line without the prefix",
			line:        runtimeTimestamp + firstLine,
			wantTime:    "2026-11-25T07:20:06.217172684Z",
			wantLevel:   "info",
			wantMessage: "Storing process logs at path: /var/log/instances",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			wantTime, err := time.Parse(time.RFC3339Nano, tt.wantTime)
			if err != nil {
				t.Fatal(err)
			}
			if !entry.Time.Equal(wantTime) {
				t.Errorf("Time = %v, want %v", entry.Time, wantTime)
			}
			if entry.Level != tt.wantLevel {
				t.Errorf("Level = %q, want %q", entry.Level, tt.wantLevel)
			}
			if entry.Message != tt.wantMessage {
				t.Errorf("Message = %q, want %q", entry.Message, tt.wantMessage)
			}
		})
	}
}

// The line that creates the device-mapper device has a long quoted field
// in the middle. The fields after it must still be read.
func TestParseFields(t *testing.T) {
	line := linePrefix + `time="2026-11-25T07:24:39.499890954Z" level=info msg="Creating linear dm device for NVMe/TCP initiator" func="initiator.(*Initiator).StartNvmeTCPInitiator" file="initiator.go:600" controllerName=nvme0 name=longhorn-testvol-jpi5wz namespaceName=nvme0n1 nvmeTCPInfo="&{SubsystemNQN:nqn.2023-01.io.longhorn.spdk:volume-longhorn-testvol-jpi5wz UUID: TransportAddress: TransportServiceID: ControllerName: NamespaceName: NrIoQueues:0}" transportAddress=10.42.1.21 transportServiceID=20006 ublkInfo="<nil>"`

	entry, ok := Parse(line)
	if !ok {
		t.Fatalf("Parse(%q) = false, want true", line)
	}
	if want := "Creating linear dm device for NVMe/TCP initiator"; entry.Message != want {
		t.Errorf("Message = %q, want %q", entry.Message, want)
	}
	wantFields := map[string]string{
		"func":               "initiator.(*Initiator).StartNvmeTCPInitiator",
		"file":               "initiator.go:600",
		"controllerName":     "nvme0",
		"name":               "longhorn-testvol-jpi5wz",
		"namespaceName":      "nvme0n1",
		"nvmeTCPInfo":        "&{SubsystemNQN:nqn.2023-01.io.longhorn.spdk:volume-longhorn-testvol-jpi5wz UUID: TransportAddress: TransportServiceID: ControllerName: NamespaceName: NrIoQueues:0}",
		"transportAddress":   "10.42.1.21",
		"transportServiceID": "20006",
		"ublkInfo":           "<nil>",
	}
	if len(entry.Fields) != len(wantFields) {
		t.Errorf("Fields = %v, want %v", entry.Fields, wantFields)
	}
	for key, want := range wantFields {
		if got := entry.Fields[key]; got != want {
			t.Errorf("Fields[%q] = %q, want %q", key, got, want)
		}
	}
}

func TestParseOtherLines(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{"SPDK", `2026-11-25T07:20:05.193004609Z [2026-11-25 07:20:05.192907] Starting SPDK v26.05 git sha1 f4213db23 / DPDK 26.03.0 initialization...`},
		{"start script", `2026-11-25T07:20:04.951425620Z 2026-11-25 07:20:04.951201308 Persisted SPDK cpu mask 0x3 to /host/var/lib/longhorn/instance-manager/v2/spdk_cpu_mask`},
		{"tgtd", `2026-11-25T07:18:21.415308123Z tgtd: work_timer_start(146) use timer_fd based scheduler`},
		{"Go runtime in a pod log", `2026-11-25T07:18:21.429567489Z warning: GOCOVERDIR not set, no coverage data emitted`},
		{"Go runtime in a node file", `warning: GOCOVERDIR not set, no coverage data emitted`},
		{"JSON-RPC result", `2026-11-25T07:20:05.645303544Z {"jsonrpc":"2.0","id":0,"result":true}`},
		{"prefix without a log line", linePrefix + "started"},
		{"empty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if entry, ok := Parse(tt.line); ok {
				t.Errorf("Parse(%q) = %+v, want false", tt.line, entry)
			}
		})
	}
}
