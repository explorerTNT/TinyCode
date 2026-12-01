package tools

import (
	"strings"
	"testing"
)

// A script that asks for input() is not broken: commands run without a
// terminal, and the hint must say so instead of sending the model to hunt
// for a bug (a live run spent two rounds on exactly that).
func TestFormatOutputExplainsInputEOF(t *testing.T) {
	stderr := "Enter a number: Traceback (most recent call last):\n" +
		"  File \"fib.py\", line 22, in <module>\n    n = int(input(\"Enter a number: \"))\n" +
		"EOFError: EOF when reading a line\n"
	got := formatOutput("python fib.py", "Enter a number:", stderr, 1)
	if !strings.Contains(got, "HINT: The script called input()") || strings.Contains(got, "The script crashed") {
		t.Fatalf("result = %q", got)
	}

	// Another EOFError, a truncated file, keeps the crash hint.
	got = formatOutput("python x.py", "", "Traceback (most recent call last):\nEOFError: Compressed file ended before the end-of-stream marker was reached", 1)
	if strings.Contains(got, "input()") || !strings.Contains(got, "The script crashed") {
		t.Fatalf("result = %q", got)
	}
}
