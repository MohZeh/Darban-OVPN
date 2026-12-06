//go:build linux

package jobs

import (
	"strings"
	"testing"
)

// An OSC 8 hyperlink holds the address in the escape itself, ended by ESC and a backslash or by BEL: both go, with
// the address, and what the link says stays.
func TestCleanRemovesAnOSCLinkWithEitherEnd(t *testing.T) {
	for name, in := range map[string]string{
		"ESC backslash": "see \x1b]8;;https://vpn.example.com/SECRET\x1b\\the link\x1b]8;;\x1b\\ done",
		"BEL":           "see \x1b]8;;https://vpn.example.com/SECRET\x07the link\x1b]8;;\x07 done",
	} {
		got := Clean(in)
		if got != "see the link done" {
			t.Errorf("%s: %q", name, got)
		}
		if strings.ContainsAny(got, "\x1b\x07") || strings.Contains(got, "vpn.example.com") || strings.Contains(got, "SECRET") {
			t.Errorf("%s: the escape or the address is left in %q", name, got)
		}
	}
}
