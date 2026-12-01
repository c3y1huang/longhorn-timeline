package kernel

import (
	"testing"
	"time"
)

func TestParseLine(t *testing.T) {
	at := time.Date(2026, 11, 25, 7, 25, 17, 548123000, time.UTC)

	tests := []struct {
		name        string
		text        string
		wantKind    LineKind
		wantTime    time.Time
		wantMessage string
	}{
		{
			name:        "thread prefix",
			text:        `2026-11-25T07:25:17.548123+00:00 node-1 kernel: [T1234] nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1", addr 10.42.1.21:20013`,
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: `nvme nvme1: new ctrl: NQN "nqn.2023-01.io.longhorn.spdk:vol-1", addr 10.42.1.21:20013`,
		},
		{
			name:        "thread prefix with spaces",
			text:        "2026-11-25T07:25:17.548123+00:00 node-1 kernel: [   T12] nvme nvme1: creating 2 I/O queues.",
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: "nvme nvme1: creating 2 I/O queues.",
		},
		{
			name:        "CPU prefix",
			text:        "2026-11-25T07:25:17.548123+00:00 node-1 kernel: [    C1] nvme nvme1: starting error recovery",
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: "nvme nvme1: starting error recovery",
		},
		{
			name:        "no prefix",
			text:        "2026-11-25T07:25:17.548123+00:00 node-1 kernel: nvme nvme1: Removing ctrl: NQN \"nqn.2023-01.io.longhorn.spdk:vol-1\"",
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: "nvme nvme1: Removing ctrl: NQN \"nqn.2023-01.io.longhorn.spdk:vol-1\"",
		},
		{
			name:        "bracket that belongs to the message",
			text:        "2026-11-25T07:25:17.548123+00:00 node-1 kernel: [drm] Initialized",
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: "[drm] Initialized",
		},
		{
			name:        "spaces before the message",
			text:        "2026-11-25T07:25:17.548123+00:00 node-1 kernel: [T1234]  nvme0n1: p1 p2",
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: "nvme0n1: p1 p2",
		},
		{
			name:        "offset from UTC",
			text:        "2026-11-25T09:25:17.548123+02:00 node-1 kernel: nvme nvme1: creating 2 I/O queues.",
			wantKind:    LineKernel,
			wantTime:    at,
			wantMessage: "nvme nvme1: creating 2 I/O queues.",
		},
		{
			name:        "repeated lines",
			text:        "2026-11-25T07:25:17.548123+00:00 node-1 kernel: message repeated 9 times: [ block nvme0n1: no available path - failing I/O]",
			wantKind:    LineRepeated,
			wantTime:    at,
			wantMessage: "message repeated 9 times: [ block nvme0n1: no available path - failing I/O]",
		},
		{
			name:     "other program",
			text:     "2026-11-25T07:25:17.548123+00:00 node-1 systemd[1]: Started Session 12 of User root.",
			wantKind: LineOtherProgram,
			wantTime: at,
		},
		{
			name:     "other program without a plain name",
			text:     "2026-11-25T07:25:17.548123+00:00 node-1 [RPM][4321]: install libnvme1",
			wantKind: LineOtherProgram,
			wantTime: at,
		},
		{
			name:     "other program that mentions the kernel",
			text:     "2026-11-25T07:25:17.548123+00:00 node-1 dracut[77]: kernel: nvme nvme1: creating 2 I/O queues.",
			wantKind: LineOtherProgram,
			wantTime: at,
		},
		{
			name:     "time without the year",
			text:     "Nov 25 07:25:17 node-1 kernel: nvme nvme1: creating 2 I/O queues.",
			wantKind: LineNotParsed,
		},
		{
			name:     "time without the year, with microseconds",
			text:     "Nov 25 07:25:17.548123 node-1 kernel: nvme nvme1: creating 2 I/O queues.",
			wantKind: LineNotParsed,
		},
		{
			name:     "time only",
			text:     "2026-11-25T07:25:17.548123+00:00",
			wantKind: LineNotParsed,
		},
		{
			name:     "time and host name only",
			text:     "2026-11-25T07:25:17.548123+00:00 node-1",
			wantKind: LineNotParsed,
		},
		{
			name:     "NUL bytes",
			text:     "\x00\x00\x00\x00",
			wantKind: LineNotParsed,
		},
		{
			name:     "empty line",
			text:     "",
			wantKind: LineNotParsed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, kind := ParseLine(tt.text)
			if kind != tt.wantKind {
				t.Fatalf("ParseLine() kind = %d, want %d", kind, tt.wantKind)
			}
			if !got.Time.Equal(tt.wantTime) {
				t.Errorf("Time = %s, want %s", got.Time, tt.wantTime)
			}
			if got.Time.Location() != time.UTC {
				t.Errorf("Time is in %s, want UTC", got.Time.Location())
			}
			if got.Message != tt.wantMessage {
				t.Errorf("Message = %q, want %q", got.Message, tt.wantMessage)
			}
		})
	}
}
