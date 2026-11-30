package source

import "testing"

func TestSkipped(t *testing.T) {
	logs := Logs{Files: []LogFile{
		{Path: "logs/messages-20250608.xz", Skip: "compressed"},
		{Path: "logs/messages-20250615", Skip: "time format not supported"},
		{Path: "logs/messages"},
	}}
	if got := logs.Skipped(); got != 2 {
		t.Errorf("Skipped() = %d, want 2", got)
	}
	if got := (Logs{}).Skipped(); got != 0 {
		t.Errorf("Skipped() of no files = %d, want 0", got)
	}
}
