package instancemanager

import "testing"

// The first two lines are from a support bundle of Longhorn v1.14.0-dev:
// the line as it is in a node file, and as it is in a pod log.
func TestIsStart(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{"node file", `time="2026-10-30T02:16:48.420255946Z" level=info msg="Storing process logs at path: /var/log/instances" func=util.SetUpLogger file="log.go:62"`, true},
		{"pod log", `2026-10-30T02:16:48.420432966Z time="2026-10-30T02:16:48.420255946Z" level=info msg="Storing process logs at path: /var/log/instances" func=util.SetUpLogger file="log.go:62"`, true},
		{"next line of the process", linePrefix + `time="2026-10-30T02:16:48.42038978Z" level=info msg="Creating gRPC server with no auth" func=cmd.start file="start.go:183"`, false},
		{"servers started", linePrefix + `time="2026-10-30T02:17:45.200269016Z" level=info msg="Start watching instances" func="instance.(*Server).InstanceWatch" file="instance.go:696"`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := Parse(tt.line)
			if !ok {
				t.Fatalf("Parse(%q) = false, want true", tt.line)
			}
			if got := IsStart(entry); got != tt.want {
				t.Errorf("IsStart(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}
