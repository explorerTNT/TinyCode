package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// stripANSI drops color codes so a row can be checked as plain text.
func stripANSI(s string) string { return ansi.Strip(s) }

// lastLogRow returns the last content row of the log box: the row above its
// bottom border.
func lastLogRow(t *testing.T, m *model) string {
	t.Helper()
	rows := viewRows(t, m)
	bottom := boxCorner(rows, 0, '╰')
	if bottom < 2 {
		t.Fatalf("log box bottom border row = %d, want at least 2", bottom)
	}
	return rows[bottom-1]
}

func fillLog(m *model, n int) {
	for i := 0; i < n; i++ {
		m.appendLog(fmt.Sprintf("line %02d", i))
	}
}

// TestLogFollowsNewRows: the newest rows stay in view once the log has
// outgrown the panel. Before, the view stayed at the first lines and the end
// of a turn could not be seen at all.
func TestLogFollowsNewRows(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	fillLog(m, 60)
	if last := lastLogRow(t, m); !strings.Contains(last, "line 59") {
		t.Errorf("last visible log row = %q, want the newest line", stripANSI(last))
	}
	m.appendLog("the answer")
	if last := lastLogRow(t, m); !strings.Contains(last, "the answer") {
		t.Errorf("last visible log row after a new line = %q, want the new line", stripANSI(last))
	}
}

// TestLongLogLineKeepsTail: a line wider than the panel wraps inside it and
// the rows after it stay reachable; the box keeps its bottom border.
func TestLongLogLineKeepsTail(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	fillLog(m, 10)
	m.appendLog(strings.Repeat("x", 500))
	fillLog(m, 20)

	rows := viewRows(t, m)
	leftW, _ := m.sideWidths()
	if left, right := boxCorner(rows, 0, '╰'), lastBoxCorner(rows, leftW, '╰'); left != right {
		t.Errorf("bottom borders misaligned: left=%d right=%d", left, right)
	}
	if last := lastLogRow(t, m); !strings.Contains(last, "line 19") {
		t.Errorf("last visible log row = %q, want the line after the wrapped one", stripANSI(last))
	}
	wrapped := 0
	for _, row := range rows {
		if strings.Contains(row, strings.Repeat("x", 40)) {
			wrapped++
		}
	}
	if wrapped < 5 {
		t.Errorf("rows showing the wrapped line = %d, want at least 5", wrapped)
	}
}

// TestScrollUpHoldsView: scrolling up freezes the view while rows keep
// coming, the status notes the rows below, and scrolling back down resumes
// following the tail.
func TestScrollUpHoldsView(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	fillLog(m, 60)
	viewRows(t, m) // one render puts the view at the tail
	m.scrollLog(-3)
	if last := lastLogRow(t, m); !strings.Contains(last, "line 56") {
		t.Fatalf("last visible log row after scrolling up = %q, want line 56", stripANSI(last))
	}
	m.appendLog("a new row")
	if last := lastLogRow(t, m); !strings.Contains(last, "line 56") {
		t.Errorf("last visible log row moved to %q while scrolled up", stripANSI(last))
	}
	// Three rows were scrolled past and one arrived since.
	if m.rowsBelow != 4 || m.logFollow {
		t.Errorf("rowsBelow = %d, logFollow = %v; want 4 and false", m.rowsBelow, m.logFollow)
	}
	if box := stripANSI(m.statusContent(28)); !strings.Contains(box, "4") {
		t.Errorf("status box does not mention the rows below: %q", box)
	}
	m.scrollLog(1000)
	if last := lastLogRow(t, m); !strings.Contains(last, "a new row") {
		t.Errorf("last visible log row after scrolling down = %q, want the new row", stripANSI(last))
	}
	if !m.logFollow || m.rowsBelow != 0 {
		t.Errorf("logFollow = %v, rowsBelow = %d; want true and 0", m.logFollow, m.rowsBelow)
	}
}

// TestScrollKeysWhileInputOpen: up, down and the paging keys scroll the log
// also while the input box has the keyboard, that is whenever the agent is
// idle.
func TestScrollKeysWhileInputOpen(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	fillLog(m, 60)
	m.Update(enableInputMsg{prompt: ">>> "})
	viewRows(t, m)

	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if last := lastLogRow(t, m); !strings.Contains(last, "line 57") {
		t.Errorf("last visible log row after two ups = %q, want line 57", stripANSI(last))
	}
	if got := m.input.Value(); got != "" {
		t.Errorf("input value = %q, want untouched by scroll keys", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if last := lastLogRow(t, m); !strings.Contains(last, "line 59") {
		t.Errorf("last visible log row after page down = %q, want line 59", stripANSI(last))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.logFollow {
		t.Error("page up left the view following the tail")
	}
}

// TestStatusResetsWhenAgentWaits: the last activity line must not stay in
// the status box after the turn is over.
func TestStatusResetsWhenAgentWaits(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	m.Update(statusMsg{text: "[#7 preparing a tool call]"})
	m.Update(enableInputMsg{prompt: ">>> "})
	if m.status != m.idleStatus {
		t.Errorf("status = %q, want the idle status %q", m.status, m.idleStatus)
	}
}

// A permission question comes in the middle of a turn: the agent is not
// ready for a new request then, it waits for an answer.
func TestStatusWhilePermissionPrompt(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	m.Update(statusMsg{text: "[#3 preparing a tool call]"})
	m.Update(enableInputMsg{prompt: "Run this command?\n  $ make\nApprove? (y/n/a always) "})
	if m.status == m.idleStatus || !strings.Contains(m.status, "waiting for your answer") {
		t.Errorf("status = %q, want the waiting status", m.status)
	}
	m.Update(enableInputMsg{prompt: ">>> "})
	if m.status != m.idleStatus {
		t.Errorf("status after the turn = %q, want the idle status %q", m.status, m.idleStatus)
	}
}

// TestPromptSitsOnInputLine: the short prompt and the typed text share one
// row, so the cursor is right after the prompt instead of a row below.
func TestPromptSitsOnInputLine(t *testing.T) {
	m := layoutModel(t, 100, 40, 0)
	m.Update(enableInputMsg{prompt: ">>> "})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hi")})

	same := false
	for _, row := range viewRows(t, m) {
		if strings.Contains(row, ">>>") && strings.Contains(stripANSI(row), "hi") {
			same = true
		}
	}
	if !same {
		t.Error("no row holds both the prompt and the typed text")
	}
	if m.inputBlockHeight() != 3 {
		t.Errorf("input block height = %d, want 3 (input line and border)", m.inputBlockHeight())
	}
}
