package spdk

import "testing"

func TestIsStart(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"first line of a process", "[2026-10-30 01:51:41.504685] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization...", true},
		{"second line of a process", "[2026-10-30 01:51:41.504908] [ DPDK EAL parameters: spdk_tgt --no-shconf -l 0 -m 2048", false},
		{"line of a function", "[2026-10-30 01:51:41.923210] app.c: 993:spdk_app_start: *NOTICE*: Starting SPDK v26.05 / DPDK 26.03.0 initialization...", false},
		{"text that ends with reinitialization", "[2026-10-30 01:51:41.504685] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 reinitialization...", false},
		{"another line", "[2026-10-30 01:51:41.923210] app.c: 993:spdk_app_start: *NOTICE*: Total cores available: 1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, ok := ParseLine(tt.text)
			if !ok {
				t.Fatal("ParseLine() cannot read the line")
			}
			if got := IsStart(line); got != tt.want {
				t.Errorf("IsStart() = %v, want %v", got, tt.want)
			}
		})
	}
}
