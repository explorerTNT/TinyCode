package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func numberedWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	writeBytesAt(t, filepath.Join(ws, "calc.py"), []byte("def add(a, b):\n    return a - b\n\n\ndef div(a, b):\n    return a / b\n"))
	return ws
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A model that copies the numbered listing of read_file into old_string
// still gets its edit: the numbers are dropped and the text under them is
// edited.
func TestEditFileIgnoresCopiedLineNumbers(t *testing.T) {
	ws := numberedWorkspace(t)
	got := EditFile(ws, "calc.py", "2:     return a - b", "2:     return a + b", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") || !strings.Contains(got, "line numbers copied from read_file ignored") {
		t.Fatalf("edit result = %q", got)
	}
	if text := fileText(t, filepath.Join(ws, "calc.py")); !strings.Contains(text, "    return a + b\n") {
		t.Fatalf("file after the edit:\n%s", text)
	}
}

func TestEditFileIgnoresCopiedLineNumbersOnManyLines(t *testing.T) {
	ws := numberedWorkspace(t)
	got := EditFile(ws, "calc.py", "1: def add(a, b):\n2:     return a - b\n3:", "1: def add(a: int, b: int):\n2:     return a + b\n3:", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") {
		t.Fatalf("edit result = %q", got)
	}
	if text := fileText(t, filepath.Join(ws, "calc.py")); !strings.HasPrefix(text, "def add(a: int, b: int):\n    return a + b\n\n\n") {
		t.Fatalf("file after the edit:\n%s", text)
	}
}

// Text that really starts with a number and a colon is content, not a
// listing: an exact match is edited as it is.
func TestEditFileKeepsNumberedContent(t *testing.T) {
	ws := t.TempDir()
	writeBytesAt(t, filepath.Join(ws, "a.bas"), []byte("10: PRINT\n20: END\n"))

	got := EditFile(ws, "a.bas", "10: PRINT", "10: PRINT 1", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") || strings.Contains(got, "line numbers") {
		t.Fatalf("edit result = %q", got)
	}
	if text := fileText(t, filepath.Join(ws, "a.bas")); text != "10: PRINT 1\n20: END\n" {
		t.Fatalf("file after the edit:\n%s", text)
	}
}

// Text without the prefix on every line is not a listing: nothing is
// stripped, and the usual hint about the closest lines is given.
func TestEditFileNeedsEveryLineNumbered(t *testing.T) {
	ws := numberedWorkspace(t)
	got := EditFile(ws, "calc.py", "2     return a - b", "2     return a + b", nil, nil)
	if !strings.HasPrefix(got, "Error: Could not find") || !strings.Contains(got, "Closest lines in the file") {
		t.Fatalf("edit result = %q", got)
	}
}

// A listing copied with a wrong line number still edits by the declaration,
// and the replacement goes in without its numbers.
func TestEditFileIgnoresCopiedLineNumbersOnDeclarationMatch(t *testing.T) {
	ws := numberedWorkspace(t)
	got := EditFile(ws, "calc.py", "1: def add(a, b):\n9:     return a - b", "1: def add(a, b):\n2:     return a + b", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") || !strings.Contains(got, "line numbers copied from read_file ignored") {
		t.Fatalf("edit result = %q", got)
	}
	if text := fileText(t, filepath.Join(ws, "calc.py")); !strings.HasPrefix(text, "def add(a, b):\n    return a + b\n\n\n") || strings.Contains(text, "2:") {
		t.Fatalf("file after the edit:\n%s", text)
	}
}
