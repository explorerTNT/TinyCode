package tui

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/explorerTNT/TinyCode/internal/agent"
	"github.com/explorerTNT/TinyCode/internal/i18n"
)

var (
	keyTab    = tea.KeyMsg{Type: tea.KeyTab}
	keyEnter  = tea.KeyMsg{Type: tea.KeyEnter}
	keyEsc    = tea.KeyMsg{Type: tea.KeyEsc}
	keyCtrlC  = tea.KeyMsg{Type: tea.KeyCtrlC}
	keyDown   = tea.KeyMsg{Type: tea.KeyDown}
	keyRunesX = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")}
)

// treeModel is an idle TUI over a workspace with a.txt, sub/ and sub/b.txt,
// with a real agent so that a stop is visible in the log.
func treeModel(t *testing.T) *model {
	t.Helper()
	m := idleModel(t)
	writeFile(t, m.cfg.TN.Workspace, "a.txt", "x\n")
	writeFile(t, m.cfg.TN.Workspace, filepath.Join("sub", "b.txt"), "y\n")
	m.rebuildTree()
	ag, err := agent.New(m.cfg, stubIO{})
	if err != nil {
		t.Fatal(err)
	}
	m.agent = ag
	return m
}

// stubIO is an agent IO that prints nothing and closes every prompt.
type stubIO struct{}

func (stubIO) Printf(string, ...any)        {}
func (stubIO) Println(...any)               {}
func (stubIO) Status(string)                {}
func (stubIO) Input(string) (string, error) { return "", io.EOF }

// treeFile returns the tree node of a workspace file or folder.
func treeFile(t *testing.T, m *model, rel string) *treeNode {
	t.Helper()
	for _, l := range m.treeLines() {
		if r, err := filepath.Rel(m.cfg.TN.Workspace, l.node.path); err == nil && filepath.ToSlash(r) == rel {
			return l.node
		}
	}
	t.Fatalf("%s is not in the tree", rel)
	return nil
}

func click(x, y int) tea.MouseMsg {
	return tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: x, Y: y}
}

// Before, Tab went to the input whenever the agent was waiting, so the
// footer's "Tab: files" only worked while the agent was busy.
func TestTabOpensTreeWhileAgentWaits(t *testing.T) {
	m := idleModel(t)
	m.Update(keyTab)
	if !m.treeFocus {
		t.Fatal("Tab must hand the keyboard to the file tree")
	}
	m.Update(keyRunesX)
	if got := m.input.Value(); got != "" {
		t.Errorf("typing reached the input while the tree has the keyboard: %q", got)
	}

	m.Update(keyTab)
	if m.treeFocus {
		t.Error("Tab in the tree must go back to the input")
	}
	if !m.inputActive || !m.answerPending {
		t.Error("Tab must leave the waiting prompt open")
	}
	if len(m.answerCh) != 0 {
		t.Error("Tab must not answer the agent")
	}
	m.Update(keyRunesX)
	if got := m.input.Value(); got != "x" {
		t.Errorf("input after returning from the tree = %q, want x", got)
	}
}

func TestTabAcceptsCompletionBeforeTree(t *testing.T) {
	m := idleModel(t)
	m.typeKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/pl")})
	if m.input.Completion() != "/plan" {
		t.Fatalf("completion = %q, want /plan", m.input.Completion())
	}
	m.Update(keyTab)
	if m.treeFocus {
		t.Error("Tab must accept the shown completion before leaving for the tree")
	}
	if got := m.input.Value(); got != "/plan" {
		t.Errorf("input = %q, want /plan", got)
	}
}

// Enter on a file inserts its mention and returns to the prompt; on a
// folder it only expands or folds it.
func TestEnterInTreeInsertsMention(t *testing.T) {
	m := treeModel(t)
	m.Update(keyTab)
	m.treeSel = treeFile(t, m, "a.txt")
	m.Update(keyEnter)
	if m.treeFocus {
		t.Error("Enter on a file must return to the input")
	}
	if got := m.input.Value(); got != "@a.txt " {
		t.Errorf("input = %q, want @a.txt with a trailing space", got)
	}
	if !m.inputActive || !m.answerPending {
		t.Error("the mention must land in the waiting prompt")
	}

	m.Update(keyTab)
	m.treeSel = treeFile(t, m, "sub")
	m.Update(keyEnter)
	if !m.treeFocus {
		t.Error("Enter on a folder must keep the tree focused")
	}
	if !treeFile(t, m, "sub").expanded {
		t.Error("Enter on a folded folder must expand it")
	}
	if got := m.input.Value(); got != "@a.txt " {
		t.Errorf("folding a folder changed the input: %q", got)
	}
}

// Before, Esc in the tree printed "generation stopped" and aborted the
// agent, although nothing was running.
func TestEscInTreeGoesBackQuietly(t *testing.T) {
	m := treeModel(t)
	before := len(m.log)
	m.treeFocus = true
	m.Update(keyEsc)
	if m.treeFocus {
		t.Error("Esc must leave the tree")
	}
	if len(m.log) != before {
		t.Errorf("Esc in the tree wrote to the log: %q", logText(m))
	}
	if m.agent.Aborted() {
		t.Error("Esc in the tree must not stop the agent")
	}
	if !m.inputActive {
		t.Error("Esc in the tree must not close the waiting prompt")
	}

	// Agent busy: the tree is reached from the log view; the same Esc must
	// not stop anything either.
	m.inputActive, m.answerPending = false, false
	m.treeFocus = true
	m.Update(keyEsc)
	if m.treeFocus || m.agent.Aborted() || len(m.log) != before {
		t.Errorf("busy agent: treeFocus = %v, aborted = %v, log = %q", m.treeFocus, m.agent.Aborted(), logText(m))
	}

	// Outside the tree Esc still stops the agent; the agent itself reports
	// it, so the TUI only marks the status.
	m.Update(keyEsc)
	if !m.agent.Aborted() || m.status != i18n.T("tui.stopping_status") {
		t.Errorf("Esc outside the tree: aborted = %v, status = %q", m.agent.Aborted(), m.status)
	}
	if len(m.log) != before {
		t.Errorf("the stop must be reported once, by the agent: %q", logText(m))
	}
}

func TestCtrlCInTreeQuits(t *testing.T) {
	m := idleModel(t)
	m.treeFocus = true
	if cmd := m.handleKey(keyCtrlC); cmd == nil {
		t.Fatal("Ctrl+C in the tree must quit")
	}
	if got := <-m.answerCh; got != inputSentinel {
		t.Errorf("the waiting agent got %q, want the quit sentinel", got)
	}

	m.inputActive, m.answerPending = false, false
	m.treeFocus = true
	if cmd := m.handleKey(keyCtrlC); cmd == nil {
		t.Fatal("Ctrl+C in the tree must quit while the agent is busy")
	}
	if len(m.answerCh) != 0 {
		t.Error("a busy agent must not be answered")
	}
}

// The slash menu used to list ten bare commands. It now shows a description
// per command, drops the /sessions duplicate and keeps to maxMenuRows rows.
func TestSlashMenuIsShortAndDescribed(t *testing.T) {
	m := idleModel(t)
	m.typeKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	if len(m.ac.options) <= maxMenuRows {
		t.Fatalf("options = %d, want more than %d to exercise the row window", len(m.ac.options), maxMenuRows)
	}
	for _, o := range m.ac.options {
		if o.Description == "" {
			t.Errorf("%s has no description", o.Display)
		}
		if o.Display == hiddenCommand {
			t.Errorf("%s duplicates /session and must stay out of the menu", o.Display)
		}
	}
	if got := len(m.ac.rows()); got != maxMenuRows {
		t.Errorf("menu rows = %d, want %d", got, maxMenuRows)
	}
	if got := m.inputBlockHeight(); got != maxMenuRows+3 {
		t.Errorf("input block height = %d, want %d (menu, input line and border)", got, maxMenuRows+3)
	}
	rows := viewRows(t, m)
	if len(rows) != m.height {
		t.Errorf("view height with the open menu = %d, want %d", len(rows), m.height)
	}

	for i := 0; i < len(m.ac.options)-1; i++ {
		m.Update(keyDown)
	}
	last := m.ac.options[len(m.ac.options)-1].Display
	if view := stripANSI(m.ac.View(m.width - 2)); !strings.Contains(view, last) {
		t.Errorf("the last option %s is not visible after moving down:\n%s", last, view)
	}
}

func TestTreeFooterAndMouseFocus(t *testing.T) {
	m := treeModel(t)
	m.Update(keyTab)
	rows := viewRows(t, m)
	if footer := stripANSI(rows[len(rows)-1]); !strings.Contains(footer, i18n.T("tui.footer_tree")) {
		t.Errorf("footer in the tree = %q, want the tree keys", footer)
	}

	// A click on the input block hands the keyboard back.
	m.Update(click(2, m.bodyH()+1))
	if m.treeFocus {
		t.Error("a click on the input block must leave the tree")
	}

	// A click on a file selects it and gives the tree the keyboard.
	leftW, _ := m.sideWidths()
	topY, _, ok := m.treePanelGeometry()
	if !ok {
		t.Fatal("tree panel not rendered")
	}
	fileY := topY + 1 // root folder is the first row, a.txt the next
	m.Update(click(leftW+2, fileY))
	if !m.treeFocus || m.treeSel != treeFile(t, m, "a.txt") {
		t.Errorf("treeFocus = %v, selection = %v; want the tree focused on a.txt", m.treeFocus, m.treeSel)
	}

	// A double click inserts the mention and returns to typing.
	m.Update(click(leftW+2, fileY))
	if m.treeFocus {
		t.Error("a double click must return to the input")
	}
	if got := m.input.Value(); got != "@a.txt " {
		t.Errorf("input after the double click = %q", got)
	}
}

// A mention inserted while a side question is being typed goes in front of
// the question, separated by a space, and keeps what was typed.
func TestMentionKeepsSideQuestionText(t *testing.T) {
	m := treeModel(t)
	m.inputActive, m.answerPending = false, false
	m.sideMode = true
	m.input.SetValue("what is")
	m.treeFocus = true
	m.treeSel = treeFile(t, m, "a.txt")
	m.Update(keyEnter)
	if got := m.input.Value(); got != "what is @a.txt " {
		t.Errorf("input = %q", got)
	}
	if !m.sideMode || m.treeFocus {
		t.Errorf("sideMode = %v, treeFocus = %v; want true and false", m.sideMode, m.treeFocus)
	}
}
