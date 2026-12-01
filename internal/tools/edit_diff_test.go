package tools

import (
	"fmt"
	"strings"
	"testing"
)

// captureNotes routes edit_file side notes into a slice for the test.
func captureNotes(t *testing.T) *[]string {
	t.Helper()
	prev := note
	var notes []string
	note = func(format string, args ...any) { notes = append(notes, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { note = prev })
	return &notes
}

// The user sees what an edit changed: the diff goes to the log as a side
// note, while the model's copy of the result stays as short as before.
func TestEditFileReportsDiffAsNote(t *testing.T) {
	ws := numberedWorkspace(t)
	notes := captureNotes(t)

	got := EditFile(ws, "calc.py", "    return a - b", "    return a + b", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") {
		t.Fatalf("edit result = %q", got)
	}
	if strings.Contains(got, "@@") {
		t.Errorf("the diff leaked into the model's result: %q", got)
	}
	if len(*notes) != 1 {
		t.Fatalf("notes = %q, want exactly one diff", *notes)
	}
	want := "--- calc.py\n+++ calc.py\n@@ -1,3 +1,3 @@\n def add(a, b):\n-    return a - b\n+    return a + b\n "
	if d := strings.TrimRight((*notes)[0], "\n"); d != want {
		t.Errorf("diff =\n%s\nwant\n%s", d, want)
	}
}

// An edit by line numbers prints its diff too.
func TestEditFileByLinesReportsDiff(t *testing.T) {
	ws := numberedWorkspace(t)
	notes := captureNotes(t)

	EditFile(ws, "calc.py", "", "    return a * b", float64(2), float64(2))
	if len(*notes) != 1 || !strings.Contains((*notes)[0], "-    return a - b\n+    return a * b") {
		t.Fatalf("notes = %q", *notes)
	}
}

func TestEditDiffIsCapped(t *testing.T) {
	var oldText, newText strings.Builder
	for i := 0; i < 100; i++ {
		oldText.WriteString("line\n")
		newText.WriteString("changed\n")
	}
	d := editDiff("f.txt", oldText.String(), newText.String())
	lines := strings.Split(d, "\n")
	if len(lines) != diffMaxLines+1 {
		t.Fatalf("diff lines = %d, want %d plus the summary line", len(lines), diffMaxLines)
	}
	if !strings.HasSuffix(lines[len(lines)-1], "more diff lines)") {
		t.Errorf("the cut diff must say how much is missing: %q", lines[len(lines)-1])
	}
}
