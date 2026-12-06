package ansi

import "testing"

func TestStrip(t *testing.T) {
	for _, tt := range []struct {
		name, in, want string
	}{
		{"plain", "Compiling...", "Compiling..."},
		{"utf8 preserved", "✓ café — 日本語", "✓ café — 日本語"},
		{"sgr", "\x1b[32m\x1b[1mLoading\x1b[0m profiles.yml", "Loading profiles.yml"},
		{"csi erase", "\x1b[2Kdone", "done"},
		{"osc bel", "hi\x1b]8;;https://example.com\x07link\x1b]8;;\x07!", "hilink!"},
		{"osc st", "hi\x1b]0;title\x1b\\ok", "hiok"},
		{"dcs st", "a\x1bP1$r0m\x1b\\b", "ab"},
		{"charset", "\x1b(Bhello\x1b(0", "hello"},
		{"two-byte", "\x1b7saved\x1b8", "saved"},
		{"truncated esc", "end\x1b", "end"},
	} {
		if got := Strip(tt.in); got != tt.want {
			t.Errorf("%s: Strip(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}
