package kernel

import "testing"

func TestParseDropped(t *testing.T) {
	tests := []struct {
		message string
		want    Dropped
		wantOK  bool
	}{
		{
			message: "nvme_ns_head_submit_bio: 310 callbacks suppressed",
			want:    Dropped{Name: "nvme_ns_head_submit_bio", Lines: "I/O requeued or failed", Count: 310},
			wantOK:  true,
		},
		{
			message: "blk_print_req_error: 12 callbacks suppressed",
			want:    Dropped{Name: "blk_print_req_error", Lines: "I/O error", Count: 12},
			wantOK:  true,
		},
		{
			message: "nvme_log_error: 1 callbacks suppressed",
			want:    Dropped{Name: "nvme_log_error", Lines: "command failed", Count: 1},
			wantOK:  true,
		},
		{
			message: "buffer_io_error: 96 callbacks suppressed",
			want:    Dropped{Name: "buffer_io_error", Lines: "buffer I/O error", Count: 96},
			wantOK:  true,
		},

		// Another function writes the same message.
		{message: "net_ratelimit: 5 callbacks suppressed"},
		// The name of the function is only a part of the first word.
		{message: "my_blk_print_req_error: 5 callbacks suppressed"},
		{message: "blk_print_req_error_2: 5 callbacks suppressed"},
		// The message has more text.
		{message: "blk_print_req_error: 5 callbacks suppressed again"},
		{message: "block nvme1n1: blk_print_req_error: 5 callbacks suppressed"},
		{message: "blk_print_req_error: 99999999999999999999 callbacks suppressed"},
		{message: "blk_print_req_error: callbacks suppressed"},
		{message: ""},
	}
	for _, tt := range tests {
		got, ok := ParseDropped(tt.message)
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("ParseDropped(%q) = %+v, %t, want %+v, %t", tt.message, got, ok, tt.want, tt.wantOK)
		}
	}
}
