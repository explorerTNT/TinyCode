// Package tui implements the bubbletea terminal UI.
package tui

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/explorerTNT/TinyCode/internal/agent"
	"github.com/explorerTNT/TinyCode/internal/config"
	"github.com/explorerTNT/TinyCode/internal/i18n"
	"github.com/explorerTNT/TinyCode/internal/tools"
)

const (
	maxLogLines     = 2000
	maxTreeNodes    = 600
	maxTreeDepth    = 6
	wheelScrollStep = 3
	inputSentinel   = "\x00tinycode-quit\x00"
)

// ---------- styling ----------

// Cyan marks what is active (title, prompt, the box that takes input), gray
// frames everything else.
var (
	styleTitle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	stylePrompt  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	styleHint    = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleFrame   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240"))
	styleFrameOn = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("6"))
	styleTree    = lipgloss.NewStyle().Foreground(lipgloss.Color("248"))
	styleTreeSel = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("236"))
	styleStatus  = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	styleCode    = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	styleDiffHdr = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleDiffAdd = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	styleDiffDel = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

// highlightCode syntax-highlights a code block, returning one string per line.
func highlightCode(code, lang string) []string {
	plain := strings.Split(code, "\n")
	if lang == "" || lang == "text" {
		return plain
	}
	if strings.Count(code, "\n") > 2000 {
		return plain
	}
	lexer := lexers.Get(lang)
	if lexer == nil {
		lexer = lexers.Fallback
	}
	style := styles.Get("monokai")
	if style == nil {
		style = styles.Fallback
	}
	formatter := formatters.Get("terminal256")
	if formatter == nil {
		return plain
	}
	var buf bytes.Buffer
	it, err := lexer.Tokenise(nil, code)
	if err != nil {
		return plain
	}
	if err := formatter.Format(&buf, style, it); err != nil {
		return plain
	}
	out := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(out) == 0 {
		return plain
	}
	return out
}

// ---------- IO bridge ----------

type tuiIO struct {
	p        *tea.Program
	answerCh chan string

	mu        sync.Mutex
	buf       strings.Builder
	inCode    bool
	codeLang  string
	codeLines []string
	inDiff    bool
}

func (t *tuiIO) Printf(format string, args ...any) { t.write(fmt.Sprintf(format, args...)) }
func (t *tuiIO) Println(a ...any)                  { t.write(fmt.Sprintln(a...)) }

func (t *tuiIO) Status(text string) {
	t.p.Send(statusMsg{text: text})
}

func (t *tuiIO) Input(prompt string) (string, error) {
	t.p.Send(enableInputMsg{prompt: prompt})
	v := <-t.answerCh
	if v == inputSentinel {
		return "", io.EOF
	}
	return v, nil
}

func (t *tuiIO) write(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.WriteString(s)
	data := t.buf.String()
	for {
		i := strings.IndexByte(data, '\n')
		if i < 0 {
			t.buf.Reset()
			t.buf.WriteString(data)
			return
		}
		t.flushLine(strings.TrimRight(data[:i], "\r"))
		data = data[i+1:]
	}
}

func (t *tuiIO) flushLine(line string) {
	line = strings.ReplaceAll(line, "\r", "")
	stripped := strings.TrimSpace(line)
	if strings.HasPrefix(stripped, "```") {
		if t.inCode {
			code := strings.Join(t.codeLines, "\n")
			for _, hl := range highlightCode(code, t.codeLang) {
				t.p.Send(logMsg{line: styleCode.Render(hl)})
			}
			t.codeLines = nil
			t.inCode = false
		} else {
			t.inCode = true
			t.codeLang = strings.TrimSpace(strings.TrimPrefix(stripped, "```"))
		}
		return
	}
	if t.inCode {
		t.codeLines = append(t.codeLines, line)
		return
	}
	if colored, ok := t.diffLine(line); ok {
		t.p.Send(logMsg{line: colored})
		return
	}
	t.p.Send(logMsg{line: line})
}

// diffLine colors one line of the diff edit_file prints to the log. The
// diff starts at a "--- file" line and runs until a line that is neither
// a header, a change nor a context line, so a "- " bullet in an answer
// stays plain.
func (t *tuiIO) diffLine(line string) (string, bool) {
	if !t.inDiff {
		if !strings.HasPrefix(line, "--- ") {
			return "", false
		}
		t.inDiff = true
	}
	style := styleDiffHdr
	switch {
	case strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "@@ "):
	case strings.HasPrefix(line, "+"):
		style = styleDiffAdd
	case strings.HasPrefix(line, "-"):
		style = styleDiffDel
	case strings.HasPrefix(line, " "), strings.HasPrefix(line, "\\"), strings.HasPrefix(line, "... ("):
		style = styleCode
	default:
		t.inDiff = false
		return "", false
	}
	return style.Render(line), true
}

// ---------- messages ----------

type logMsg struct{ line string }
type statusMsg struct{ text string }
type enableInputMsg struct{ prompt string }
type agentDoneMsg struct{}

// ---------- model ----------

type model struct {
	program *tea.Program
	agent   *agent.Agent
	cfg     *config.Config

	log       []string
	logScroll int  // first visible display row of the log
	logFollow bool // the view moves with new rows until the user scrolls up

	rowsCache []string // display rows of the log, valid for rowsWidth and rowsLen
	rowsWidth int
	rowsLen   int
	rowsBelow int // display rows under the visible ones, shown as a note

	status     string
	idleStatus string

	tree       *treeNode
	treeSel    *treeNode
	treeScroll int
	treeFocus  bool

	fileIndex []fileRef

	answerCh chan string
	input    *input
	// inputActive is set while the input box takes keystrokes. answerPending
	// is set only when the agent is really waiting for them: the box also
	// opens for a mention inserted while the agent is busy.
	inputActive   bool
	answerPending bool
	sideMode      bool
	prompt        string
	ac            *autocomplete

	updateRunning bool

	lastClickNode *treeNode
	lastClickAt   time.Time

	width, height int
	ready         bool
}

func newModel(cfg *config.Config) *model {
	m := &model{
		cfg:        cfg,
		input:      newInput(),
		answerCh:   make(chan string, 1),
		idleStatus: i18n.T("tui.idle_status", filepath.Base(cfg.TN.Workspace), cfg.TN.PermissionMode),
		logFollow:  true,
	}
	m.status = m.idleStatus
	m.tree = buildTreeNodes(cfg.TN.Workspace)
	m.fileIndex = buildFileIndex(m.tree, cfg.TN.Workspace)
	m.treeSel = m.tree
	m.ac = &autocomplete{fr: newFrecency(), build: m.acCandidates}
	return m
}

func (m *model) Init() tea.Cmd { return nil }

// Run starts the TUI with the given config, optionally restoring a session
// after the agent is constructed.
func Run(cfg *config.Config, onAgentReady func(*agent.Agent)) error {
	m := newModel(cfg)
	m.appendLog(i18n.T("tui.intro"))
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	m.program = p
	io := &tuiIO{p: p, answerCh: m.answerCh}

	ag, err := agent.New(cfg, io)
	if err != nil {
		return err
	}
	// The header and the status box already show the model, the folder and
	// the permissions, so the console banner would only repeat them.
	ag.ShowBanner = false
	m.agent = ag
	if onAgentReady != nil {
		onAgentReady(ag)
	}
	if cfg.UpdateCheck {
		startUpdateCheck(p, cfg)
	}

	go func() {
		ag.Run()
		p.Send(agentDoneMsg{})
	}()

	_, err = p.Run()
	return err
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.SetWidth(msg.Width - 4)
		m.ready = true
		return m, nil

	case logMsg:
		m.appendLog(msg.line)
		return m, nil

	case statusMsg:
		m.status = msg.text
		return m, nil

	case enableInputMsg:
		m.prompt = msg.prompt
		m.inputActive = true
		m.answerPending = true
		m.sideMode = false
		m.treeFocus = false
		m.input.Reset()
		m.input.Focus()
		m.ac.hide()
		m.updateHint()
		// The main prompt means the agent is waiting for a request, not
		// working: whatever it was doing is over. Any other prompt is a
		// question in the middle of a turn, such as a permission request.
		if msg.prompt == i18n.T("agent.input_prompt") {
			m.status = m.idleStatus
		} else {
			m.status = i18n.T("tui.waiting_status", filepath.Base(m.cfg.TN.Workspace), m.cfg.TN.PermissionMode)
		}
		return m, nil

	case agentDoneMsg:
		return m, tea.Quit

	case updateFinishedMsg:
		m.updateRunning = false
		switch {
		case msg.err != nil:
			m.appendLog(i18n.T("update.failed", msg.err))
		case msg.installed:
			m.appendLog(i18n.T("update.done", msg.tag))
		default:
			m.appendLog(i18n.T("update.latest", msg.tag))
		}
		return m, nil

	case tea.MouseMsg:
		return m, m.handleMouse(msg)

	case tea.KeyMsg:
		return m, m.handleKey(msg)
	}
	return m, nil
}

func (m *model) handleKey(msg tea.KeyMsg) tea.Cmd {
	if m.treeFocus {
		return m.handleTreeKey(msg)
	}

	if m.inputActive {
		if m.ac.active() {
			switch msg.String() {
			case "up", "ctrl+p":
				m.ac.move(-1)
				return nil
			case "down", "ctrl+n":
				m.ac.move(1)
				return nil
			case "tab":
				return m.acComplete()
			case "esc":
				m.ac.hide()
				return nil
			}
		}
		switch msg.String() {
		case "enter":
			return m.submitInput()
		case "ctrl+c":
			m.answerCh <- inputSentinel
			return tea.Quit
		case "esc":
			m.prompt = ""
			m.inputActive = false
			m.answerPending = false
			m.input.Reset()
			m.input.Blur()
			m.ac.hide()
			m.answerCh <- ""
			return nil
		case "pgup":
			m.scrollLog(-m.logHeight())
			return nil
		case "pgdown":
			m.scrollLog(m.logHeight())
			return nil
		case "tab":
			// Tab accepts a gray completion when one is shown; otherwise
			// it hands the keyboard to the file tree, as the footer says.
			if m.input.Completion() == "" {
				m.treeFocus = true
				return nil
			}
			m.typeKey(msg)
			return nil
		}
		// The input is one line, so up and down have nothing to edit: they scroll the log.
		switch msg.String() {
		case "up":
			m.scrollLog(-1)
			return nil
		case "down":
			m.scrollLog(1)
			return nil
		}
		m.typeKey(msg)
		return nil
	}

	if m.sideMode {
		switch msg.String() {
		case "enter":
			return m.submitSide()
		case "ctrl+c":
			return tea.Quit
		case "esc":
			m.exitSideMode()
			return nil
		case "tab":
			m.treeFocus = true
			return nil
		default:
			m.input.Update(msg)
			return nil
		}
	}

	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		// The agent reports the stop itself ("interrupted by user"), in
		// every loop that can be running; the status says it at once.
		if m.agent != nil {
			m.agent.Abort()
			m.status = i18n.T("tui.stopping_status")
		}
		return nil
	case "f2":
		m.rebuildTree()
		return nil
	case "tab":
		m.treeFocus = true
		return nil
	}

	switch msg.String() {
	case "up", "k":
		m.scrollLog(-1)
		return nil
	case "down", "j":
		m.scrollLog(1)
		return nil
	case "pgup":
		m.scrollLog(-m.logHeight())
		return nil
	case "pgdown":
		m.scrollLog(m.logHeight())
		return nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		m.sideMode = true
		m.input.Reset()
		m.input.Focus()
		m.input.Update(msg)
	}
	return nil
}

// typeKey passes a key to the input and refreshes what depends on its
// value: the mention/command menu and the gray completion.
func (m *model) typeKey(msg tea.KeyMsg) {
	m.input.Update(msg)
	m.ac.update(m.input.Value(), m.input.Cursor())
	m.updateHint()
}

// handleTreeKey handles keys while the file tree has the keyboard. Enter on
// a file inserts its mention and returns to the input; Esc and Tab go back
// without touching the agent, whatever it is doing.
func (m *model) handleTreeKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "tab":
		m.treeFocus = false
		return nil
	case "ctrl+c":
		if m.answerPending {
			m.answerCh <- inputSentinel
		}
		return tea.Quit
	case "enter":
		if m.treeSel != nil && !m.treeSel.isDir {
			m.treeFocus = false
			return m.insertMention(m.treeSel)
		}
		m.toggleTreeSel()
	case "f2":
		m.rebuildTree()
	case "up", "k":
		m.moveTreeSel(-1)
	case "down", "j":
		m.moveTreeSel(1)
	case " ":
		m.toggleTreeSel()
	case "right", "l":
		m.treeRight()
	case "left", "h":
		m.treeLeft()
	case "pgup":
		m.moveTreeSel(-m.treeHeight())
	case "pgdown":
		m.moveTreeSel(m.treeHeight())
	case "home":
		m.treeSel = m.tree
		m.treeScroll = 0
	case "end":
		lines := m.treeLines()
		if len(lines) > 0 {
			m.treeSel = lines[len(lines)-1].node
		}
	}
	return nil
}

// updateHint recomputes the gray slash-command completion.
func (m *model) updateHint() {
	m.input.SetCompletion("")
	v := m.input.Value()
	if !strings.HasPrefix(v, "/") {
		return
	}
	token := v
	if idx := strings.IndexAny(v, " \t"); idx >= 0 {
		token = v[:idx]
	}
	if len(token) <= 1 {
		return // bare "/", no command name yet
	}
	if token != v {
		return // already typing arguments
	}
	for _, c := range agent.SlashCommands {
		if c == token {
			return // full command already typed
		}
	}
	for _, c := range agent.SlashCommands {
		if strings.HasPrefix(c, token) {
			m.input.SetCompletion(c)
			return
		}
	}
}

// resolveSlash validates a slash command. It returns the resolved value (with
// the first prefix match auto-completed) and whether it is valid.
func resolveSlash(value string) (string, bool) {
	token := value
	if idx := strings.IndexAny(value, " \t"); idx >= 0 {
		token = value[:idx]
	}
	if len(token) <= 1 {
		return "", false
	}
	for _, c := range agent.SlashCommands {
		if c == token {
			return value, true
		}
	}
	for _, c := range agent.SlashCommands {
		if strings.HasPrefix(c, token) {
			return c + value[len(token):], true
		}
	}
	return "", false
}

func (m *model) submitInput() tea.Cmd {
	raw := strings.TrimSpace(m.input.Value())
	value := raw

	if strings.HasPrefix(value, "/") {
		resolved, ok := resolveSlash(value)
		if !ok {
			m.input.SetError(i18n.T("tui.cmd_unknown", value))
			m.input.SetCompletion("")
			return nil
		}
		value = resolved
	} else if !strings.HasPrefix(value, "!") {
		value = resolveMentions(value, m.cfg.TN.Workspace)
	}

	// /update answers nothing: the agent is still waiting for its prompt,
	// so the input stays open for the real request instead of leaving the
	// agent blocked on an answer that never comes.
	if isUpdateCommand(value) {
		m.input.Reset()
		m.ac.hide()
		m.updateHint()
		return m.beginUpdate(raw)
	}

	m.input.Reset()
	m.input.Blur()
	m.inputActive = false
	m.answerPending = false
	m.ac.hide()
	m.prompt = ""
	if value != "" {
		m.appendLog(">>> " + raw)
	}
	m.answerCh <- value
	return nil
}

// exitSideMode leaves the /btw side-question input without submitting.
func (m *model) exitSideMode() {
	m.sideMode = false
	m.input.Reset()
	m.input.Blur()
}

// parseBtw extracts the question from a /btw value. ok is false when the
// value is not a valid /btw request. The marker may sit anywhere in the
// text, so a file mention inserted ahead of it still works.
func parseBtw(value string) (string, bool) {
	v := strings.TrimSpace(value)
	i := strings.Index(v, "/btw")
	if i < 0 || (i > 0 && v[i-1] != ' ') || (i+4 < len(v) && v[i+4] != ' ') {
		return "", false
	}
	q := strings.Join(strings.Fields(v[:i]+" "+v[i+4:]), " ")
	if q == "" {
		return "", false
	}
	return q, true
}

// submitSide routes a side-question submission while the agent is busy. It
// never touches answerCh (the main loop is not reading it mid-turn).
func (m *model) submitSide() tea.Cmd {
	raw := strings.TrimSpace(m.input.Value())
	m.exitSideMode()

	if raw == "" {
		return nil
	}
	if isUpdateCommand(raw) {
		return m.beginUpdate(raw)
	}
	q, ok := parseBtw(raw)
	if !ok {
		m.appendLog(i18n.T("tui.btw_hint"))
		return nil
	}
	m.appendLog("/btw " + q)
	go m.runSideQuestion(q)
	return nil
}

// runSideQuestion answers a side question off the UI loop and streams the
// result into the log panel. Send on a finished program is a safe no-op.
func (m *model) runSideQuestion(q string) {
	m.program.Send(statusMsg{text: i18n.T("tui.btw_answering")})
	answer := strings.TrimSpace(m.agent.RunSideQuestion(q))
	m.program.Send(statusMsg{text: ""})
	if answer == "" {
		m.program.Send(logMsg{line: i18n.T("tui.btw_no_answer")})
		return
	}
	for _, line := range strings.Split(answer, "\n") {
		m.program.Send(logMsg{line: line})
	}
}

// acComplete replaces the mention/command being typed with the selected
// option, then closes the menu.
func (m *model) acComplete() tea.Cmd {
	o, ok := m.ac.selectedOption()
	if !ok {
		return nil
	}
	runes := []rune(m.input.Value())
	index := m.ac.index
	cursor := m.input.Cursor()
	if index < 0 || index > cursor || cursor > len(runes) {
		m.ac.hide()
		return nil
	}
	m.input.SetValue(string(runes[:index]) + o.Value + string(runes[cursor:]))
	if o.Path != "" {
		m.ac.fr.touch(o.Path)
	}
	m.ac.hide()
	m.updateHint()
	return nil
}

func (m *model) appendLog(line string) {
	if line == "" {
		return
	}
	// Tabs would not line up with the wrap width.
	m.log = append(m.log, strings.ReplaceAll(line, "\t", "    "))
	if len(m.log) > maxLogLines {
		dropped := m.log[:len(m.log)-maxLogLines]
		m.log = m.log[len(m.log)-maxLogLines:]
		// A view the user is holding must not jump over the rows that left.
		if !m.logFollow && m.rowsCache != nil {
			n := 0
			for _, l := range dropped {
				n += len(m.wrappedRows(l))
			}
			m.logScroll = max(m.logScroll-n, 0)
		}
	}
}

// wrappedRows splits one log line into rows that fit the panel. The ANSI
// state is carried over, so highlighted code keeps its colors after a break.
func (m *model) wrappedRows(line string) []string {
	return strings.Split(ansi.Wrap(line, max(m.rowsWidth-4, 1), ""), "\n")
}

// logRows returns every display row of the log, two cells in from the border.
// Rows are counted, not lines: a wrapped line takes several rows, so the
// scroll offset and the tail of the log land exactly on the terminal.
func (m *model) logRows(width int) []string {
	if m.rowsCache != nil && m.rowsWidth == width && m.rowsLen == len(m.log) {
		return m.rowsCache
	}
	m.rowsWidth = width
	var rows []string
	for _, line := range m.log {
		for _, part := range m.wrappedRows(line) {
			rows = append(rows, "  "+part)
		}
	}
	m.rowsCache, m.rowsLen = rows, len(m.log)
	return rows
}

// scrollLog moves the view by n display rows, negative upwards. Scrolling up
// stops following the newest rows; the offset is clamped on the next render.
func (m *model) scrollLog(n int) {
	if n < 0 {
		m.logFollow = false
	}
	m.logScroll += n
	if m.logScroll < 0 {
		m.logScroll = 0
	}
}

func (m *model) inputBlockHeight() int {
	lines := 1 // input line
	if m.inputActive {
		if n := len(m.ac.rows()); n > 0 {
			lines += n // autocomplete menu rows (no border)
		}
		if m.prompt != "" && !m.promptInline() {
			lines += strings.Count(m.prompt, "\n") + 1
		}
	} else {
		lines++ // hint line (busy or side-question prompt)
	}
	if m.input.Error() != "" {
		lines++
	}
	return lines + 2 // border
}

func (m *model) bodyH() int {
	h := m.height - 1 - 1 - m.inputBlockHeight() // header + footer + input block
	if h < 1 {
		h = 1
	}
	return h
}

// sideWidths returns the widths of the log panel (left) and the side panel
// (right), mirroring the split used in View.
func (m *model) sideWidths() (leftW, rightW int) {
	leftW = m.width * 3 / 4
	rightW = m.width - leftW
	if rightW < 24 {
		rightW = 24
		leftW = m.width - rightW
	}
	return leftW, rightW
}

// treePanelGeometry returns the absolute screen row of the first visible tree
// line and the number of tree lines shown, matching the layout in View. ok is
// false when the tree panel is not rendered.
func (m *model) treePanelGeometry() (topY, innerHeight int, ok bool) {
	bodyH := m.bodyH()
	statusH := 6
	treeH := bodyH - statusH
	if treeH < 0 {
		statusH = bodyH
		treeH = 0
	}
	if treeH < 4 {
		return 0, 0, false // box needs borders(2)+title(1)+content(1)
	}
	topY = 1 + statusH + 2 // header + status box + tree top border + title
	visibleLines := len(m.treeLines())
	innerCap := treeH - 3
	if innerCap < 1 {
		innerCap = 1
	}
	inner := visibleLines
	if inner > innerCap {
		inner = innerCap
	}
	if inner < 1 {
		inner = 1
	}
	innerHeight = inner
	return topY, innerHeight, true
}

func (m *model) logHeight() int {
	h := m.bodyH() - 2
	if h < 1 {
		h = 1
	}
	return h
}

// ---------- view ----------

func (m *model) View() string {
	if !m.ready {
		return i18n.T("tui.loading")
	}

	bodyH := m.bodyH()
	leftW, rightW := m.sideWidths()

	header := styleTitle.Render("tiny-code") + styleHint.Render(i18n.T("tui.subtitle"))
	if m.agent != nil {
		header += styleHint.Render(i18n.T("tui.model_info", m.agent.ModelName(), m.agent.PermissionMode()))
	}

	// lipgloss Height/Width apply to content only, the border adds 2 rows and
	// 2 cols on top, so size the content total-2 and cap the final block at
	// the total (issue #4: boxes grew past the terminal and slid the layout).
	log := styleFrame.
		Width(leftW - 2).
		Height(bodyH - 2).
		MaxHeight(bodyH).
		Render(m.scrolledLog(bodyH-2, leftW-2))

	statusH := 6
	treeH := bodyH - statusH
	if treeH < 0 {
		statusH = bodyH
		treeH = 0
	}
	// The tree box needs borders(2)+title(1)+content(1)=4 rows; below that
	// the status box takes the whole body.
	renderTree := treeH >= 4

	statusTotal := statusH
	if !renderTree {
		statusTotal = bodyH
	}
	status := styleFrame.
		Width(rightW - 2).
		Height(statusTotal - 2).
		MaxHeight(statusTotal).
		Render(m.statusContent(rightW - 2))

	side := status
	if renderTree {
		innerCap := treeH - 3 // borders(2) + title(1)
		if innerCap < 1 {
			innerCap = 1
		}
		title := i18n.T("tui.files")
		treeFrame := styleFrame
		if m.treeFocus {
			title = i18n.T("tui.files_active")
			treeFrame = styleFrameOn
		}
		tree := treeFrame.
			Width(rightW - 2).
			Height(treeH - 2).
			MaxHeight(treeH).
			Render(title + "\n" + m.treeContent(rightW-2, innerCap))
		side = lipgloss.JoinVertical(lipgloss.Left, status, tree)
	}

	body := lipgloss.JoinHorizontal(lipgloss.Top, log, side)

	inputBlock := m.inputView()

	footer := styleHint.Render(i18n.T("tui.footer"))
	if m.treeFocus {
		footer = styleHint.Render(i18n.T("tui.footer_tree"))
	}

	return lipgloss.JoinVertical(lipgloss.Left, header, body, inputBlock, footer)
}

// inputView renders the dedicated input block: a short prompt sits in front
// of the input line, a question takes its own row, and an inline error may
// follow. The input box is always rendered so a side question can be typed
// while the agent is busy.
func (m *model) inputView() string {
	var lines []string
	if m.inputActive {
		if ac := m.ac.View(m.width - 2); ac != "" {
			lines = append(lines, ac)
		}
		line := m.input.View()
		prompt := strings.TrimRight(m.prompt, "\n")
		switch {
		case m.promptInline():
			line = stylePrompt.Render(prompt) + line
		case prompt != "":
			lines = append(lines, stylePrompt.Render(prompt))
		}
		lines = append(lines, line)
	} else {
		hint := i18n.T("tui.agent_busy")
		if m.sideMode {
			hint = i18n.T("tui.btw_input")
		}
		lines = append(lines, styleHint.Render(truncate(hint, m.width-2)), m.input.View())
	}
	if e := m.input.Error(); e != "" {
		lines = append(lines, styleErr.Render("  ✗ "+e))
	}
	frame := styleFrame
	if m.inputActive || m.sideMode {
		frame = styleFrameOn
	}
	return frame.Width(m.width - 2).Render(strings.Join(lines, "\n"))
}

// promptInline reports whether the prompt is short enough to sit in front of
// the input line.
func (m *model) promptInline() bool {
	p := strings.TrimRight(m.prompt, "\n")
	return p != "" && !strings.Contains(p, "\n") && ansi.StringWidth(p) <= 6
}

// statusContent renders the status box: what the agent is doing, a note about
// rows the user has not scrolled to, each line cut to the box width.
func (m *model) statusContent(width int) string {
	lines := []string{truncate(i18n.T("tui.status_label"), width)}
	if m.rowsBelow > 0 {
		lines = append(lines, styleHint.Render(truncate(i18n.T("tui.new_lines", m.rowsBelow), width)))
	}
	for _, ln := range strings.Split(m.status, "\n") {
		lines = append(lines, styleStatus.Render(truncate(ln, width)))
	}
	return strings.Join(lines, "\n")
}

// truncate cuts s to at most w terminal cells and marks the cut with an
// ellipsis. ANSI sequences in s survive.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

// scrolledLog returns exactly height display rows of the log. While logFollow
// is set the view moves with the newest rows; it is dropped by scrolling up
// and picked up again when the view is back at the tail.
func (m *model) scrolledLog(height, width int) string {
	if height < 1 {
		height = 1
	}
	rows := m.logRows(width)
	bottom := max(len(rows)-height, 0)
	if m.logFollow {
		m.logScroll = bottom
	}
	m.logScroll = min(max(m.logScroll, 0), bottom)
	m.logFollow = m.logScroll == bottom
	end := min(m.logScroll+height, len(rows))
	m.rowsBelow = len(rows) - end
	if len(rows) == 0 {
		return styleHint.Render(i18n.T("tui.empty"))
	}
	view := append([]string(nil), rows[m.logScroll:end]...)
	for len(view) < height {
		view = append(view, "")
	}
	return strings.Join(view, "\n")
}

func (m *model) treeContent(width, height int) string {
	if height < 1 {
		height = 1
	}
	lines := m.treeLines()
	total := len(lines)
	if total == 0 {
		return styleTree.Render(truncate(i18n.T("tui.empty"), width))
	}
	if m.treeSel == nil {
		m.treeSel = lines[0].node
	}

	selIdx := 0
	for i, l := range lines {
		if l.node == m.treeSel {
			selIdx = i
			break
		}
	}
	if selIdx < m.treeScroll {
		m.treeScroll = selIdx
	}
	if selIdx >= m.treeScroll+height {
		m.treeScroll = selIdx - height + 1
	}
	if m.treeScroll > total-height {
		m.treeScroll = total - height
	}
	if m.treeScroll < 0 {
		m.treeScroll = 0
	}
	end := m.treeScroll + height
	if end > total {
		end = total
	}

	var b strings.Builder
	for i := m.treeScroll; i < end; i++ {
		text := truncate(renderTreeLine(lines[i]), width)
		if i == selIdx {
			text = styleTreeSel.Width(width).Render(text)
		} else {
			text = styleTree.Render(text)
		}
		if i > m.treeScroll {
			b.WriteByte('\n')
		}
		b.WriteString(text)
	}
	return b.String()
}

// treeHeight returns the inner height of the tree panel.
func (m *model) treeHeight() int {
	h := m.bodyH() - 6 - 3 // status block(6) + border(2) + title(1)
	if h < 1 {
		h = 1
	}
	return h
}

// ---------- file tree ----------

// treeNode is a node in the interactive file tree.
type treeNode struct {
	name     string
	path     string
	isDir    bool
	expanded bool
	parent   *treeNode
	children []*treeNode
}

// treeLine is a single visible row in the flattened tree.
type treeLine struct {
	node  *treeNode
	depth int
}

// fileRef is a workspace file or directory collected from the tree for @
// mention candidates.
type fileRef struct {
	rel   string
	abs   string
	isDir bool
}

// buildFileIndex collects every file and directory node in the tree (already
// filtered by EXCLUDE_DIRS and hidden names) into a flat candidate list.
func buildFileIndex(root *treeNode, workspace string) []fileRef {
	var out []fileRef
	var walk func(n *treeNode)
	walk = func(n *treeNode) {
		if n != root {
			rel, err := filepath.Rel(workspace, n.path)
			if err == nil {
				out = append(out, fileRef{rel: filepath.ToSlash(rel), abs: n.path, isDir: n.isDir})
			}
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	if root != nil {
		walk(root)
	}
	return out
}

func buildTreeNodes(root string) *treeNode {
	n := &treeNode{name: filepath.Base(root), path: root, isDir: true, expanded: true}
	count := 0
	addTreeChildren(n, 0, &count)
	return n
}

func addTreeChildren(n *treeNode, depth int, count *int) {
	if depth > maxTreeDepth || *count > maxTreeNodes {
		return
	}
	entries, err := os.ReadDir(n.path)
	if err != nil {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return !entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		child := &treeNode{name: e.Name(), path: filepath.Join(n.path, e.Name()), parent: n}
		if e.IsDir() {
			if tools.EXCLUDE_DIRS[e.Name()] {
				continue
			}
			child.isDir = true
			child.expanded = false
			n.children = append(n.children, child)
			*count++
			addTreeChildren(child, depth+1, count)
		} else {
			child.isDir = false
			n.children = append(n.children, child)
			*count++
		}
	}
}

// treeLines flattens the tree into visible rows, respecting expand state.
func (m *model) treeLines() []treeLine {
	var out []treeLine
	if m.tree == nil {
		return out
	}
	var walk func(n *treeNode, depth int)
	walk = func(n *treeNode, depth int) {
		out = append(out, treeLine{node: n, depth: depth})
		if n.isDir && n.expanded {
			for _, c := range n.children {
				walk(c, depth+1)
			}
		}
	}
	walk(m.tree, 0)
	return out
}

func (m *model) rebuildTree() {
	m.tree = buildTreeNodes(m.cfg.TN.Workspace)
	m.fileIndex = buildFileIndex(m.tree, m.cfg.TN.Workspace)
	m.treeSel = m.tree
	m.treeScroll = 0
}

func (m *model) moveTreeSel(delta int) {
	lines := m.treeLines()
	if len(lines) == 0 {
		return
	}
	idx := -1
	for i, l := range lines {
		if l.node == m.treeSel {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.treeSel = lines[0].node
		return
	}
	idx += delta
	if idx < 0 {
		idx = 0
	}
	if idx >= len(lines) {
		idx = len(lines) - 1
	}
	m.treeSel = lines[idx].node
}

func (m *model) toggleTreeSel() {
	if m.treeSel != nil && m.treeSel.isDir {
		if m.treeSel.expanded {
			m.treeSel.expanded = false
			return
		}
		m.treeSel.expanded = true
	}
}

// selectParentIfDescendant moves treeSel to the folder being collapsed when
// the current selection is inside it, preventing a jump to the top.
func (m *model) selectParentIfDescendant(folder *treeNode) {
	if m.treeSel == nil || m.treeSel == folder {
		return
	}
	for n := m.treeSel; n != nil; n = n.parent {
		if n == folder {
			m.treeSel = folder
			return
		}
	}
}

// handleMouse handles wheel scrolling and clicks inside the file tree panel:
// a click selects the line, gives the tree the keyboard and toggles the
// expand/collapse state of a folder; a double click on a file inserts its
// mention.
func (m *model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	if !m.ready {
		return nil
	}

	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		leftW, rightW := m.sideWidths()
		if msg.X >= leftW+rightW {
			return nil
		}
		if msg.X < leftW {
			// over the log
			if msg.Button == tea.MouseButtonWheelUp {
				m.scrollLog(-wheelScrollStep)
			} else {
				m.scrollLog(wheelScrollStep)
			}
			return nil
		}
		topY, innerHeight, ok := m.treePanelGeometry()
		if !ok {
			return nil
		}
		if msg.Y < topY || msg.Y >= topY+innerHeight {
			return nil
		}
		if msg.Button == tea.MouseButtonWheelUp {
			m.moveTreeSel(-wheelScrollStep)
		} else {
			m.moveTreeSel(wheelScrollStep)
		}
		return nil
	}

	if msg.Button != tea.MouseButtonLeft {
		return nil
	}
	// A click on the input block or footer hands the keyboard back from the
	// tree: that is where the user is about to type.
	if msg.Y > m.bodyH() {
		m.treeFocus = false
		return nil
	}

	leftW, rightW := m.sideWidths()
	if msg.X < leftW || msg.X >= leftW+rightW {
		return nil
	}

	topY, innerHeight, ok := m.treePanelGeometry()
	if !ok {
		return nil
	}
	rel := msg.Y - topY
	if rel < 0 || rel >= innerHeight {
		return nil
	}

	lines := m.treeLines()
	idx := m.treeScroll + rel
	if idx < 0 || idx >= len(lines) {
		return nil
	}

	node := lines[idx].node
	if !node.isDir && m.lastClickNode == node && time.Since(m.lastClickAt) < 500*time.Millisecond {
		m.lastClickNode = nil
		m.lastClickAt = time.Time{}
		m.treeFocus = false
		return m.insertMention(node)
	}
	m.lastClickNode = node
	m.lastClickAt = time.Now()
	m.treeSel = node
	m.treeFocus = true
	if node.isDir {
		if node.expanded {
			m.selectParentIfDescendant(node)
		}
		node.expanded = !node.expanded
	}
	return nil
}

// insertMention inserts an @path mention for a file into the input, opening
// the input first when nothing is being typed yet: the waiting prompt when
// the agent is idle, the side-question input when it is busy.
func (m *model) insertMention(n *treeNode) tea.Cmd {
	if n.isDir {
		return nil
	}
	rel, err := filepath.Rel(m.cfg.TN.Workspace, n.path)
	if err != nil {
		return nil
	}
	mention := "@" + filepath.ToSlash(rel) + " "
	if !m.inputActive && !m.sideMode {
		m.input.Reset()
		if m.answerPending {
			// The agent is waiting for this very input.
			m.inputActive = true
		} else {
			// The agent is busy: the mention goes to the side-question
			// input. A value sent to answerCh now would be eaten later by
			// whatever prompt the agent asks next, such as a permission
			// request, and the user's text would be lost.
			m.sideMode = true
		}
	}
	value := m.input.Value()
	if value != "" && !strings.HasSuffix(value, " ") {
		value += " "
	}
	m.input.SetValue(value + mention)
	m.input.Focus()
	m.ac.hide()
	m.updateHint()
	return nil
}

func (m *model) treeRight() {
	if m.treeSel == nil {
		return
	}
	if m.treeSel.isDir {
		if !m.treeSel.expanded {
			m.treeSel.expanded = true
			return
		}
		if len(m.treeSel.children) > 0 {
			m.treeSel = m.treeSel.children[0]
		}
	}
}

func (m *model) treeLeft() {
	if m.treeSel == nil {
		return
	}
	if m.treeSel.isDir && m.treeSel.expanded {
		m.treeSel.expanded = false
		return
	}
	if m.treeSel.parent != nil {
		m.treeSel = m.treeSel.parent
	}
}

func renderTreeLine(l treeLine) string {
	indent := strings.Repeat("  ", l.depth)
	marker := "  "
	name := l.node.name
	if l.node.isDir {
		if l.node.expanded {
			marker = "◀ "
		} else {
			marker = "▶ "
		}
		name += "/"
	}
	return indent + marker + name
}
