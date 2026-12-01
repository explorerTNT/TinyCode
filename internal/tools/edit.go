package tools

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/explorerTNT/TinyCode/internal/i18n"
)

var (
	reDeclRe       = regexp.MustCompile(`^(?:class|def|async\s+def)\s+\w`)
	reDeclP        = regexp.MustCompile(`^\s*((?:async\s+def|def|class)\s+\w+)`)
	reNumberedLine = regexp.MustCompile(`^\d+:(?: |$)`)
)

// splitLineNumbers drops the "N: " prefixes read_file prints. numbered is
// true when every non-empty line of the text carries one: a small model
// copies the numbered listing into old_string and new_string verbatim.
func splitLineNumbers(old, new string) (oldText, newText string, oldNumbered, newNumbered bool) {
	strip := func(s string) (string, bool) {
		lines := strings.Split(s, "\n")
		out := make([]string, len(lines))
		numbered := false
		for i, ln := range lines {
			t := strings.TrimSpace(ln)
			if t == "" {
				continue
			}
			if !reNumberedLine.MatchString(t) {
				return "", false
			}
			numbered = true
			out[i] = reNumberedLine.ReplaceAllString(t, "")
		}
		return strings.Join(out, "\n"), numbered
	}
	oldText, oldNumbered = strip(old)
	newText, newNumbered = strip(new)
	return
}

// readText reads a text file in its own encoding so that an edit can write
// it back the same way.
func readText(filepathAbs string) (string, textEncoding, error) {
	b, err := os.ReadFile(filepathAbs)
	if err != nil {
		return "", encUTF8, err
	}
	content, enc := decodeText(b)
	return content, enc, nil
}

// writeText saves content in the encoding the file was read with. Text the
// encoding cannot store is refused rather than silently converted or
// corrupted.
func writeText(filepathAbs, content string, enc textEncoding) error {
	data, err := encodeText(content, enc)
	if err != nil {
		return errUnencodable(enc, err)
	}
	return os.WriteFile(filepathAbs, data, 0o644)
}

// diffMaxLines caps the diff printed to the log after an edit.
const diffMaxLines = 30

// writeEdit saves edited content and formats the tool result. The diff goes
// to the log as a side note, so the user sees what changed in the file
// while the model's copy of the result stays short.
func writeEdit(filepathAbs, shownPath, oldContent, newContent string, enc textEncoding, detail string) string {
	if err := writeText(filepathAbs, newContent, enc); err != nil {
		return fmt.Sprintf("Error editing file: %v", err)
	}
	diff := len(newContent) - len(oldContent)
	sign := "+"
	if diff < 0 {
		sign = ""
	}
	msg := fmt.Sprintf("Successfully edited %s (%s%d bytes, %s)", shownPath, sign, diff, detail)
	if d := editDiff(shownPath, oldContent, newContent); d != "" {
		note("%s", d)
	}
	return msg + SyntaxCheck(filepathAbs)
}

// editDiff returns the changed lines of an edit as a unified diff with one
// line of context, cut to diffMaxLines.
func editDiff(path, oldContent, newContent string) string {
	normalize := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	}
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        difflib.SplitLines(normalize(oldContent)),
		B:        difflib.SplitLines(normalize(newContent)),
		FromFile: path,
		ToFile:   path,
		Context:  1,
	})
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) > diffMaxLines {
		rest := len(lines) - diffMaxLines
		lines = append(lines[:diffMaxLines:diffMaxLines], fmt.Sprintf("... (%d more diff lines)", rest))
	}
	return strings.Join(lines, "\n")
}

// matchNewlines re-encodes text with the file's newline style.
func matchNewlines(text, content string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if strings.Contains(content, "\r\n") {
		return strings.ReplaceAll(normalized, "\n", "\r\n")
	}
	return normalized
}

func seqRatio(a, b string) float64 {
	if a == b {
		return 1.0
	}
	if a == "" || b == "" {
		return 0.0
	}
	return difflib.NewMatcher(runeSeq(a), runeSeq(b)).Ratio()
}

func runeSeq(s string) []string {
	r := []rune(s)
	out := make([]string, len(r))
	for i, c := range r {
		out[i] = string(c)
	}
	return out
}

// lineEnding returns the break a line keeps at its end, "" for the last
// line of a file without a final break.
func lineEnding(line string) string {
	if strings.HasSuffix(line, "\r\n") {
		return "\r\n"
	}
	if strings.HasSuffix(line, "\n") {
		return "\n"
	}
	return ""
}

// splitLineEnds splits text into lines that keep their own break. A file
// saved with LF and later appended with CRLF is still one text, and its
// lines must be counted and edited one by one.
func splitLineEnds(text string) []string {
	var lines []string
	for len(text) > 0 {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i+1])
		text = text[i+1:]
	}
	return lines
}

// plainBreaks re-encodes text with plain LF breaks.
func plainBreaks(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// dominantBreak returns the line break used more often in content.
func dominantBreak(content string) string {
	crlf := strings.Count(content, "\r\n")
	if crlf > strings.Count(content, "\n")-crlf {
		return "\r\n"
	}
	return "\n"
}

func replaceLines(filepathAbs, content, shownPath string, enc textEncoding, start, end int, newText string) string {
	lines := splitLineEnds(content)
	total := len(lines)
	if start < 1 || start > total {
		return fmt.Sprintf("Error: start_line %d is out of range (file has %d lines)", start, total)
	}
	if end < start {
		return fmt.Sprintf("Error: end_line %d is before start_line %d", end, start)
	}
	if end > total {
		return fmt.Sprintf("Error: end_line %d is out of range (file has %d lines)", end, total)
	}

	replaced := lines[start-1 : end]
	var newLines []string
	if newText = plainBreaks(newText); newText != "" {
		newLines = strings.Split(newText, "\n")
	}
	if len(newLines) > 1 && newLines[len(newLines)-1] == "" {
		newLines = newLines[:len(newLines)-1]
	}
	// The new lines take the break of the first replaced line, except that
	// a last line without a final break stays without one.
	eol := lineEnding(replaced[0])
	if eol == "" {
		eol = dominantBreak(content)
	}
	lastKeepsNone := end == total && lineEnding(replaced[len(replaced)-1]) == ""

	updated := make([]string, 0, total-len(replaced)+len(newLines))
	updated = append(updated, lines[:start-1]...)
	for i, l := range newLines {
		if lastKeepsNone && i == len(newLines)-1 {
			updated = append(updated, l)
			continue
		}
		updated = append(updated, l+eol)
	}
	updated = append(updated, lines[end:]...)

	return writeEdit(filepathAbs, shownPath, content, strings.Join(updated, ""), enc,
		fmt.Sprintf("lines %d-%d replaced: %d -> %d", start, end, len(replaced), len(newLines)))
}

// replaceKeepingEndings replaces oldString with newString in content. The
// match ignores the break style; the new text takes the breaks of the text
// it replaces, and every other byte of the file stays as it was.
func replaceKeepingEndings(content, oldString, newString string) (string, bool) {
	norm := plainBreaks(content)
	key := plainBreaks(oldString)
	if key == "" || strings.Count(norm, key) != 1 {
		return "", false
	}
	start := strings.Index(norm, key)
	// Positions of the normalized text mapped back onto the original bytes:
	// normalization only drops the CR of a CRLF pair.
	orig := func(pos int) int {
		j := 0
		for k := 0; k < pos; k++ {
			if content[j] == '\r' && j+1 < len(content) && content[j+1] == '\n' {
				j++
			}
			j++
		}
		return j
	}
	from, to := orig(start), orig(start+len(key))
	style := content[from:to]
	if !strings.Contains(style, "\n") {
		style = content
	}
	return content[:from] + matchNewlines(newString, style) + content[to:], true
}

// locateBlock finds the byte span in content that probe was meant to match.
func locateBlock(content, probe string) (start, end int, note string, ok bool) {
	probeLines := strings.Split(strings.Trim(probe, "\n"), "\n")
	fileLines := strings.Split(content, "\n")
	span := len(probeLines)
	if span == 0 || span > len(fileLines) {
		return 0, 0, "", false
	}

	offsets := make([]int, len(fileLines))
	pos := 0
	for i, line := range fileLines {
		offsets[i] = pos
		pos += len(line) + 1
	}
	spanBounds := func(i int) (int, int) {
		return offsets[i], offsets[i+span-1] + len(fileLines[i+span-1])
	}

	strippedProbe := make([]string, span)
	for i, l := range probeLines {
		strippedProbe[i] = strings.TrimSpace(l)
	}

	// Level 1: identical ignoring leading/trailing whitespace.
	var exact []int
	for i := 0; i+span <= len(fileLines); i++ {
		match := true
		for j := 0; j < span; j++ {
			if strings.TrimSpace(fileLines[i+j]) != strippedProbe[j] {
				match = false
				break
			}
		}
		if match {
			exact = append(exact, i)
		}
	}
	if len(exact) == 1 {
		s, e := spanBounds(exact[0])
		return s, e, " [matched ignoring indentation]", true
	}
	if len(exact) > 1 {
		return 0, 0, "", false
	}

	// Level 2: near-identical text.
	joinedProbe := strings.Join(strippedProbe, "\n")
	bestI, bestRatio, runnerUp := -1, 0.0, 0.0
	for i := 0; i+span <= len(fileLines); i++ {
		parts := make([]string, span)
		for j := 0; j < span; j++ {
			parts[j] = strings.TrimSpace(fileLines[i+j])
		}
		ratio := seqRatio(joinedProbe, strings.Join(parts, "\n"))
		if ratio > bestRatio {
			bestI, runnerUp, bestRatio = i, bestRatio, ratio
		} else if ratio > runnerUp {
			runnerUp = ratio
		}
	}
	if bestRatio >= 0.92 && bestRatio-runnerUp >= 0.05 {
		s, e := spanBounds(bestI)
		return s, e, fmt.Sprintf(" [fuzzy match, %.0f%% similar]", bestRatio*100), true
	}

	// Level 3: anchor on a declaration.
	if m := reDeclP.FindStringSubmatch(probeLines[0]); m != nil {
		signature := m[1]
		sigRe := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(signature) + `\b`)
		var hits []int
		for i, line := range fileLines {
			if sigRe.MatchString(line) {
				hits = append(hits, i)
			}
		}
		if len(hits) == 1 {
			i := hits[0]
			indent := len(fileLines[i]) - len(strings.TrimLeftFunc(fileLines[i], unicode.IsSpace))
			endI := i + 1
			for endI < len(fileLines) {
				line := fileLines[endI]
				if strings.TrimSpace(line) != "" &&
					len(line)-len(strings.TrimLeftFunc(line, unicode.IsSpace)) <= indent {
					break
				}
				endI++
			}
			return offsets[i], offsets[endI-1] + len(fileLines[endI-1]),
				fmt.Sprintf(" [matched by declaration '%s']", signature), true
		}
	}

	return 0, 0, "", false
}

func nearMiss(content, oldString string, maxHits int) string {
	if maxHits <= 0 {
		maxHits = 3
	}
	var probeLines []string
	for _, ln := range strings.Split(strings.TrimSpace(oldString), "\n") {
		if s := strings.TrimSpace(ln); s != "" {
			probeLines = append(probeLines, s)
		}
	}
	if len(probeLines) == 0 {
		return ""
	}

	lines := strings.Split(content, "\n")
	scored := map[int]float64{}
	for _, probe := range probeLines {
		isDecl := reDeclRe.MatchString(probe)
		for ln, line := range lines {
			stripped := strings.TrimSpace(line)
			if stripped == "" {
				continue
			}
			ratio := seqRatio(probe, stripped)
			if ratio < 0.6 {
				continue
			}
			if isDecl && reDeclRe.MatchString(stripped) {
				ratio += 0.5
			}
			if ratio > scored[ln+1] {
				scored[ln+1] = ratio
			}
		}
	}
	if len(scored) == 0 {
		return ""
	}

	if len(probeLines) > 1 {
		boosted := map[int]float64{}
		span := len(probeLines)
		for ln, v := range scored {
			boosted[ln] = v
			for off := 1; off <= span; off++ {
				boosted[ln] += scored[ln+off]
			}
		}
		scored = boosted
	}

	type kv struct {
		ln    int
		score float64
	}
	ranked := make([]kv, 0, len(scored))
	for ln, s := range scored {
		ranked = append(ranked, kv{ln, s})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].ln < ranked[j].ln
	})

	var out []string
	for i := 0; i < len(ranked) && i < maxHits; i++ {
		ln := ranked[i].ln
		out = append(out, fmt.Sprintf("  line %d: %s", ln, truncateRunes(lines[ln-1], 120)))
	}
	if len(ranked) > maxHits {
		out = append(out, fmt.Sprintf("  ... and %d more", len(ranked)-maxHits))
	}
	return strings.Join(out, "\n")
}

// asLineNumber coerces a line number sent as text/float. ok=false when unusable.
func asLineNumber(v any) (int, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case bool:
		return 0, false
	case float64:
		if x == float64(int(x)) {
			return int(x), true
		}
		return 0, false
	case int:
		return x, true
	case int64:
		return int(x), true
	case string:
		t := strings.TrimSpace(x)
		if t == "" {
			return 0, false
		}
		if n, err := strconv.Atoi(t); err == nil {
			return n, true
		}
		if f, err := strconv.ParseFloat(t, 64); err == nil && f == float64(int(f)) {
			return int(f), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func isBlankLineArg(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case string:
		return strings.TrimSpace(x) == ""
	case float64:
		return x == 0
	case int:
		return x == 0
	case int64:
		return x == 0
	default:
		return false
	}
}

// EditFile replaces text in a file, preferring start_line/end_line.
func EditFile(workspace, path string, oldString, newString string, rawStart, rawEnd any) string {
	filepathAbs := resolveUnder(workspace, path)
	if filepathAbs == "" {
		return outsideWorkspaceError(path)
	}
	info, err := os.Stat(filepathAbs)
	if os.IsNotExist(err) {
		return fmt.Sprintf("Error: File not found: %s", path)
	}
	if err != nil {
		return fmt.Sprintf("Error editing file: %v", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Sprintf("Error: Not a file: %s", path)
	}

	startLine, okStart := asLineNumber(rawStart)
	if !okStart && !isBlankLineArg(rawStart) {
		return fmt.Sprintf("Error: start_line must be a line number, got %v. Use the numbers printed by read_file.", rawStart)
	}
	endLine, okEnd := asLineNumber(rawEnd)
	if !okEnd && !isBlankLineArg(rawEnd) {
		return fmt.Sprintf("Error: end_line must be a line number, got %v. Use the numbers printed by read_file.", rawEnd)
	}

	content, enc, err := readText(filepathAbs)
	if err != nil {
		return fmt.Sprintf("Error editing file: %v", err)
	}

	if startLine > 0 {
		if oldString != "" {
			note("%s", i18n.T("edit.both_given", path))
		}
		if endLine == 0 {
			endLine = startLine
		}
		return replaceLines(filepathAbs, content, path, enc, startLine, endLine, newString)
	}

	if oldString == "" {
		return "Error: provide either start_line (preferred, from read_file) or old_string."
	}

	changed := fmt.Sprintf("%d lines changed", strings.Count(oldString, "\n")+1)

	// read_file prints "N: text". When the numbers come from that listing and
	// not from the file, edit by the text under them instead of failing.
	if oldText, newText, oldNumbered, newNumbered := splitLineNumbers(oldString, newString); oldNumbered {
		cmp := strings.ReplaceAll(content, "\r\n", "\n")
		plain := func(s string) string {
			return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		}
		original := strings.Contains(cmp, plain(oldString)) // the file really holds "N: text"
		ignored := false
		switch {
		case newNumbered && !original:
			oldString, newString = oldText, newText
			ignored = true
		case !newNumbered && !original && strings.Count(cmp, plain(oldText)) == 1:
			oldString = oldText
			ignored = true
		}
		if ignored {
			changed += " [line numbers copied from read_file ignored]"
		}
	}

	// The model writes LF; the file may use CRLF, in some lines or in all.
	// Match the text with breaks ignored and keep every other byte.
	if strings.Contains(content, "\r\n") && !strings.Contains(oldString, "\r\n") {
		if out, ok := replaceKeepingEndings(content, oldString, newString); ok {
			return writeEdit(filepathAbs, path, content, out, enc, changed)
		}
	}

	count := strings.Count(content, oldString)
	if count == 0 {
		start, end, matchNote, ok := locateBlock(content, oldString)
		if ok {
			newContent := content[:start] + matchNewlines(newString, content) + content[end:]
			return writeEdit(filepathAbs, path, content, newContent, enc, changed+matchNote)
		}

		short := strings.ReplaceAll(truncateRunes(strings.TrimSpace(oldString), 50), "\n", "\\n")
		hint := nearMiss(content, oldString, 3)
		msg := fmt.Sprintf("Error: Could not find '%s...' in %s", short, path)
		if hint != "" {
			msg += "\nClosest lines in the file:\n" + hint +
				"\nUse start_line/end_line with those numbers instead of retyping the text."
		} else {
			msg += "\nRun read_file first, then edit by start_line/end_line instead of matching text."
		}
		return msg
	}
	if count > 1 {
		short := strings.ReplaceAll(truncateRunes(strings.TrimSpace(oldString), 50), "\n", "\\n")
		return fmt.Sprintf("Error: Found %d occurrences of '%s...' in %s. Provide more surrounding context to make old_string unique.",
			count, short, path)
	}

	newContent := strings.Replace(content, oldString, matchNewlines(newString, breakStyle(content, oldString)), 1)
	if newContent == content {
		return "No changes made: old_string and new_string are identical. To fix a typo, new_string must differ from old_string."
	}
	return writeEdit(filepathAbs, path, content, newContent, enc, changed)
}

// breakStyle picks the text whose line breaks the replacement follows: the
// replaced text when it spans lines, otherwise the file.
func breakStyle(content, oldString string) string {
	if strings.Contains(oldString, "\n") {
		return oldString
	}
	return content
}

// note is wired by the registry to the agent's reporter; edit_file uses it for
// the "both addressing modes given" side note.
var note = func(format string, args ...any) {}

// SetNote wires the reporter used for edit_file side notes.
func SetNote(fn func(format string, args ...any)) {
	if fn != nil {
		note = fn
	}
}
