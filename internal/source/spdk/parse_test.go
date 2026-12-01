package spdk

import (
	"testing"
	"time"
)

func TestParseLine(t *testing.T) {
	tests := []struct {
		name string
		text string
		want Line
	}{
		{
			"line with a function and a level",
			"[2026-10-30 02:34:03.282877] bdev_nvme.c:2428:bdev_nvme_reset_ctrlr_complete: *ERROR*: [nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.",
			Line{
				Time:     time.Date(2026, 10, 30, 2, 34, 3, 282877000, time.UTC),
				Level:    "ERROR",
				Function: "bdev_nvme_reset_ctrlr_complete",
				Message:  "[nqn.2023-01.io.longhorn.spdk:vol-1-r-501dc78a,10.42.1.17:20030,cntlid:1] Resetting controller failed.",
			},
		},
		{
			"spaces in front of the line number",
			"[2026-12-01 00:46:51.236567] ctrlr.c: 173:nvmf_ctrlr_keep_alive_poll: *NOTICE*: Disconnecting host nqn.2023-01.io.longhorn.spdk:internal-host from subsystem nqn.2023-01.io.longhorn.spdk:vol-1 due to keep alive timeout.",
			Line{
				Time:     time.Date(2026, 12, 1, 0, 46, 51, 236567000, time.UTC),
				Level:    "NOTICE",
				Function: "nvmf_ctrlr_keep_alive_poll",
				Message:  "Disconnecting host nqn.2023-01.io.longhorn.spdk:internal-host from subsystem nqn.2023-01.io.longhorn.spdk:vol-1 due to keep alive timeout.",
			},
		},
		{
			"source file is a path",
			"[2026-12-01 00:41:34.013168] /usr/src/spdk/include/spdk_internal/nvme_tcp.h: 420:nvme_tcp_read_data: *ERROR*: spdk_sock_recv() failed, rc -111: Connection refused",
			Line{
				Time:     time.Date(2026, 12, 1, 0, 41, 34, 13168000, time.UTC),
				Level:    "ERROR",
				Function: "nvme_tcp_read_data",
				Message:  "spdk_sock_recv() failed, rc -111: Connection refused",
			},
		},
		{
			"message starts with a tab",
			"[2026-11-25 10:40:23.100000] json_config.c: 126:app_json_config_load_subsystem_config_entry: *DEBUG*: \tmethod: nvmf_set_config",
			Line{
				Time:     time.Date(2026, 11, 25, 10, 40, 23, 100000000, time.UTC),
				Level:    "DEBUG",
				Function: "app_json_config_load_subsystem_config_entry",
				Message:  "\tmethod: nvmf_set_config",
			},
		},
		{
			"only a time and a text",
			"[2026-10-30 01:51:41.504685] Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization...",
			Line{
				Time:    time.Date(2026, 10, 30, 1, 51, 41, 504685000, time.UTC),
				Message: "Starting SPDK v26.05 git sha1 f2ef3804e / DPDK 26.03.0 initialization...",
			},
		},
		{
			"text that starts with a bracket",
			"[2026-10-30 01:51:41.504908] [ DPDK EAL parameters: spdk_tgt --no-shconf -l 0 -m 2048",
			Line{
				Time:    time.Date(2026, 10, 30, 1, 51, 41, 504908000, time.UTC),
				Message: "[ DPDK EAL parameters: spdk_tgt --no-shconf -l 0 -m 2048",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseLine(tt.text)
			if !ok || got != tt.want {
				t.Errorf("ParseLine() = %+v, %v\nwant %+v, true", got, ok, tt.want)
			}
		})
	}
}

func TestParseLineWithoutTime(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"empty line", ""},
		{"JSON text of an answer", `{"jsonrpc":"2.0","id":1,"result":true}`},
		{"time that is not a date", "[2026-13-30 02:34:03.282877] app.c: 993:spdk_app_start: *NOTICE*: Total cores available: 1"},
		{"time without microseconds", "[2026-10-30 02:34:03] app.c: 993:spdk_app_start: *NOTICE*: Total cores available: 1"},
		{"line of an instance-manager", `time="2026-10-30T02:16:48.420255946Z" level=info msg="Storing process logs at path: /var/log/instances"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := ParseLine(tt.text); ok {
				t.Errorf("ParseLine() = %+v, true; want false", got)
			}
		})
	}
}
