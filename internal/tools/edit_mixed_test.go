package tools

import (
	"path/filepath"
	"strings"
	"testing"
)

// mixedFile is a file saved with LF and later appended with a CRLF line, as
// PowerShell's Set-Content does.
const mixedFile = "def add(a, b):\n    return a - b\n\n\ndef sub(a, b):\n    return a - b\n\r\n"

func mixedWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	writeBytesAt(t, filepath.Join(ws, "calc.py"), []byte(mixedFile))
	captureNotes(t)
	return ws
}

// Seen live: with one CRLF in the file, edit_file split it by CRLF only,
// saw "1 lines" and refused start_line 2; the model fell back to rewriting
// the whole file. Every line counts now, and the other lines keep their
// bytes.
func TestEditFileMixedLineEndingsByLines(t *testing.T) {
	ws := mixedWorkspace(t)
	got := EditFile(ws, "calc.py", "", "    return a + b", float64(2), float64(2))
	if !strings.HasPrefix(got, "Successfully edited") {
		t.Fatalf("edit result = %q", got)
	}
	want := strings.Replace(mixedFile, "return a - b\n\n", "return a + b\n\n", 1)
	if text := fileText(t, filepath.Join(ws, "calc.py")); text != want {
		t.Fatalf("file after the edit:\n%q\nwant\n%q", text, want)
	}
}

func TestEditFileMixedLineEndingsByText(t *testing.T) {
	ws := mixedWorkspace(t)
	got := EditFile(ws, "calc.py", "def sub(a, b):\n    return a - b", "def sub(a, b):\n    return a * b", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") {
		t.Fatalf("edit result = %q", got)
	}
	// The new lines follow the LF lines they replace; the final CRLF stays.
	want := strings.Replace(mixedFile, "def sub(a, b):\n    return a - b", "def sub(a, b):\n    return a * b", 1)
	if text := fileText(t, filepath.Join(ws, "calc.py")); text != want {
		t.Fatalf("file after the edit:\n%q\nwant\n%q", text, want)
	}
}

// In a CRLF file a single-line replacement may grow into several lines:
// they take the file's breaks.
func TestEditFileMultiLineReplacementInCRLFFile(t *testing.T) {
	ws := t.TempDir()
	writeBytesAt(t, filepath.Join(ws, "a.py"), []byte("a = 1\r\nb = 2\r\nc = 3\r\n"))
	got := EditFile(ws, "a.py", "b = 2", "b = 3\nbb = 4", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") {
		t.Fatalf("edit result = %q", got)
	}
	if text := fileText(t, filepath.Join(ws, "a.py")); text != "a = 1\r\nb = 3\r\nbb = 4\r\nc = 3\r\n" {
		t.Fatalf("file after the edit: %q", text)
	}
}

// The CRLF region of a mixed file keeps its style and its neighbours.
func TestEditFileMixedLineEndingsCRLFRegion(t *testing.T) {
	ws := t.TempDir()
	writeBytesAt(t, filepath.Join(ws, "a.py"), []byte("a = 1\nb = 2\r\nc = 3\n"))
	got := EditFile(ws, "a.py", "b = 2", "b = 3\nbb = 4", nil, nil)
	if !strings.HasPrefix(got, "Successfully edited") {
		t.Fatalf("edit result = %q", got)
	}
	if text := fileText(t, filepath.Join(ws, "a.py")); text != "a = 1\nb = 3\r\nbb = 4\r\nc = 3\n" {
		t.Fatalf("file after the edit: %q", text)
	}
}

// A file without a final break stays without one, whatever the edit.
func TestEditFileKeepsMissingFinalBreak(t *testing.T) {
	ws := t.TempDir()
	writeBytesAt(t, filepath.Join(ws, "a.py"), []byte("a\nb"))
	EditFile(ws, "a.py", "", "c", float64(2), float64(2))
	if text := fileText(t, filepath.Join(ws, "a.py")); text != "a\nc" {
		t.Fatalf("file after replacing the last line: %q", text)
	}
	EditFile(ws, "a.py", "", "c\nd", float64(2), float64(2))
	if text := fileText(t, filepath.Join(ws, "a.py")); text != "a\nc\nd" {
		t.Fatalf("file after growing the last line: %q", text)
	}
}
