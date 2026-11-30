package manager

import (
	"maps"
	"testing"
	"time"
)

func TestParseLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		want Entry
	}{
		{
			name: "pod log line, with the container runtime timestamp in front",
			line: `2026-11-25T07:17:22.473539569Z time="2026-11-25T07:17:22.473410358Z" level=info msg="Volume got new owner node-1" func=controller.Run file="volume.go:253" volume=vol-1`,
			want: Entry{
				Time:    time.Date(2026, 11, 25, 7, 17, 22, 473410358, time.UTC),
				Level:   "info",
				Message: "Volume got new owner node-1",
				Fields:  map[string]string{"func": "controller.Run", "file": "volume.go:253", "volume": "vol-1"},
			},
		},
		{
			name: "line without a timestamp in front",
			line: `time="2026-11-25T07:17:22.473410358Z" level=warning msg=Stopping`,
			want: Entry{
				Time:    time.Date(2026, 11, 25, 7, 17, 22, 473410358, time.UTC),
				Level:   "warning",
				Message: "Stopping",
				Fields:  map[string]string{},
			},
		},
		{
			name: "quotes inside the message",
			line: `time="2026-11-25T07:17:31Z" level=info msg="patchOps: [{\"op\": \"replace\"}]" service=admission`,
			want: Entry{
				Time:    time.Date(2026, 11, 25, 7, 17, 31, 0, time.UTC),
				Level:   "info",
				Message: `patchOps: [{"op": "replace"}]`,
				Fields:  map[string]string{"service": "admission"},
			},
		},
		{
			name: "key with a space, empty value, and a short fraction of a second",
			line: `time="2026-11-25T07:17:31.66790494Z" level=debug msg="Instance vol-1-e-0 state is updated from  to stopped" instance manager=im-1 specNodeID= volumeName=vol-1`,
			want: Entry{
				Time:    time.Date(2026, 11, 25, 7, 17, 31, 667904940, time.UTC),
				Level:   "debug",
				Message: "Instance vol-1-e-0 state is updated from  to stopped",
				Fields:  map[string]string{"instance manager": "im-1", "specNodeID": "", "volumeName": "vol-1"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseLine(tt.line)
			if !ok {
				t.Fatal("ParseLine() returned false")
			}
			if !got.Time.Equal(tt.want.Time) || got.Level != tt.want.Level || got.Message != tt.want.Message || !maps.Equal(got.Fields, tt.want.Fields) {
				t.Errorf("ParseLine() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestParseLineOtherFormats(t *testing.T) {
	lines := map[string]string{
		"empty line":              ``,
		"Kubernetes client line":  `2026-11-25T07:17:22.468227455Z I1125 07:17:22.468151       1 leaderelection.go:258] "Attempting to acquire leader lease..." lock="longhorn-system/lock"`,
		"HTTP server line":        `2026-11-25T07:24:35.1Z 10.42.3.16 - - [25/Nov/2026:07:24:35 +0000] "POST /v1/volumes/vol-1?action=attach HTTP/1.1" 200 7443 "" "Go-http-client/1.1"`,
		"plain text":              `2026-11-25T07:17:22.450439848Z warning: GOCOVERDIR not set, no coverage data emitted`,
		"quote that never ends":   `time="2026-11-25T07:17:31Z" level=info msg="cut off`,
		"time that is not a time": `time="yesterday" level=info msg=hello`,
		"text without a key":      `time="2026-11-25T07:17:31Z" level=info leftover`,
	}
	for name, line := range lines {
		if got, ok := ParseLine(line); ok {
			t.Errorf("%s: ParseLine() = %+v, want false", name, got)
		}
	}
}
