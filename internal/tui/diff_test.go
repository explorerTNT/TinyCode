package tui

import "testing"

// edit_file prints its diff to the log. The TUI must tell diff lines from
// look-alikes in an answer: the diff runs from "--- file" to the first
// ordinary line, and only inside it are "-" and "+" lines colored.
func TestDiffLinesAreRecognized(t *testing.T) {
	io := &tuiIO{}
	for _, l := range []string{"- bullet in an answer", "+1 to that", "@at you"} {
		if _, ok := io.diffLine(l); ok {
			t.Errorf("%q outside a diff was taken for a diff line", l)
		}
	}
	for _, l := range []string{
		"--- calc.py", "+++ calc.py", "@@ -1,2 +1,2 @@",
		" def add(a, b):", "-    return a - b", "+    return a + b",
		"\\ No newline at end of file", "... (12 more diff lines)",
	} {
		if _, ok := io.diffLine(l); !ok {
			t.Errorf("%q must be part of the diff", l)
		}
	}
	if _, ok := io.diffLine("CHECK (python): syntax OK"); ok {
		t.Error("the diff must end at the first ordinary line")
	}
	if _, ok := io.diffLine("- bullet again"); ok {
		t.Error("after the diff a bullet is an ordinary line again")
	}
}
