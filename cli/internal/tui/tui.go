// Package tui is the full-screen terminal UI (`git pages tui`): browse projects, previews,
// deployments, tokens, domains, namespaces, invites and users, and act on them, through the same
// HTTP API as the CLI.
package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

// Client is the API client (cli.Client satisfies it).
type Client interface {
	Do(ctx context.Context, method, path string, in, out any) error
}

// Options configure the TUI.
type Options struct {
	Client Client
	Server string
	Open   func(url string) // opens a URL in the browser
}

// Run starts the TUI and blocks until the user quits.
func Run(ctx context.Context, opts Options) error {
	var me meInfo
	if err := opts.Client.Do(ctx, "GET", "/api/v1/me", nil, &me); err != nil {
		return err
	}
	m := newModel(ctx, opts, me)
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil //nolint:nilerr // interrupted by a signal: a normal way to leave
	}
	return err
}

// ---- screen definitions ----

type row struct {
	key   string // identifies the row for actions (name, id, …)
	cells []string
	url   string // opened with "o"
}

type col struct {
	title string
	width int  // fixed width, or the minimum for flex columns
	flex  bool // takes a share of the remaining width
}

type result struct {
	status      string
	reveal      string // shown once in a dialog (new tokens, invite commands)
	revealTitle string
	pop         bool // leave the current view afterwards (e.g. the project was deleted)
	wait        *wait
	prompt      *action
}

// wait is a second, long-running step of an action (e.g. a login in the browser): its text is
// shown in a dialog until run returns; esc cancels it.
type wait struct {
	title, text string
	run         func(ctx context.Context) (result, error)
}

type action struct {
	key, help string
	needRow   bool
	input     func(r row) (prompt, initial string) // asks for a value first (an empty prompt uses initial as is)
	confirm   func(r row, input string) string     // asks y/N first
	run       func(ctx context.Context, r row, input string) (result, error)
}

type screen struct {
	title   string
	columns []col
	load    func(ctx context.Context) ([]row, error)
	actions []action
	enter   func(r row) *group // drill down
	empty   string
}

type group struct {
	title   string
	screens []*screenState
	active  int
}

func newGroup(title string, screens ...*screen) *group {
	g := &group{title: title}
	for _, s := range screens {
		g.screens = append(g.screens, newScreenState(s))
	}
	return g
}

type screenState struct {
	def     *screen
	table   table.Model
	rows    []row
	shown   []row
	filter  string
	loaded  bool
	loading bool
	err     error
	width   int
	height  int
}

func newScreenState(s *screen) *screenState {
	km := table.KeyMap{
		LineUp:       key.NewBinding(key.WithKeys("up", "k")),
		LineDown:     key.NewBinding(key.WithKeys("down", "j")),
		PageUp:       key.NewBinding(key.WithKeys("pgup")),
		PageDown:     key.NewBinding(key.WithKeys("pgdown")),
		HalfPageUp:   key.NewBinding(key.WithKeys("ctrl+u")),
		HalfPageDown: key.NewBinding(key.WithKeys("ctrl+d")),
		GotoTop:      key.NewBinding(key.WithKeys("home")),
		GotoBottom:   key.NewBinding(key.WithKeys("end")),
	}
	st := table.DefaultStyles()
	st.Header = st.Header.BorderStyle(lipgloss.NormalBorder()).BorderBottom(true).BorderForeground(colDim).Bold(true)
	st.Selected = st.Selected.Foreground(lipgloss.Color("0")).Background(colAccent).Bold(false)
	t := table.New(table.WithFocused(true), table.WithKeyMap(km), table.WithStyles(st))
	ss := &screenState{def: s, table: t}
	ss.layout(100, 20) // the table needs columns before rows; resized on the first WindowSizeMsg
	return ss
}

func (s *screenState) selected() (row, bool) {
	i := s.table.Cursor()
	if i < 0 || i >= len(s.shown) {
		return row{}, false
	}
	return s.shown[i], true
}

func (s *screenState) applyFilter() {
	s.shown = s.shown[:0]
	terms := strings.Fields(strings.ToLower(s.filter))
	for _, r := range s.rows {
		hay := strings.ToLower(strings.Join(r.cells, " "))
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			s.shown = append(s.shown, r)
		}
	}
	trs := make([]table.Row, len(s.shown))
	for i, r := range s.shown {
		trs[i] = r.cells
	}
	s.table.SetRows(trs)
	if s.table.Cursor() >= len(trs) {
		s.table.SetCursor(max(len(trs)-1, 0))
	}
}

// layout sizes the table: fixed columns keep their width; flex columns start at their minimum (or
// their content, if narrower), grow towards their widest cell in turn, and whatever is left goes to
// the last flex column.
func (s *screenState) layout(width, height int) {
	s.width, s.height = width, height
	cols := s.def.columns
	widths := make([]int, len(cols))
	want := make([]int, len(cols))
	rest := width
	for i, c := range cols {
		want[i] = lipgloss.Width(c.title)
		for _, r := range s.rows {
			if i < len(r.cells) {
				want[i] = max(want[i], lipgloss.Width(r.cells[i]))
			}
		}
		widths[i] = c.width
		if c.flex && s.loaded {
			widths[i] = min(c.width, want[i]) // narrow content leaves room for the others
		}
		rest -= widths[i] + 2 // cell padding
	}
	for grew := true; grew && rest > 0; {
		grew = false
		for i, c := range cols {
			if c.flex && widths[i] < want[i] && rest > 0 {
				widths[i]++
				rest--
				grew = true
			}
		}
	}
	for i := len(cols) - 1; i >= 0 && rest > 0; i-- {
		if cols[i].flex {
			widths[i] += rest
			break
		}
	}
	tcs := make([]table.Column, len(cols))
	for i, c := range cols {
		tcs[i] = table.Column{Title: c.title, Width: widths[i]}
	}
	s.table.SetColumns(tcs)
	s.table.SetWidth(width)
	s.table.SetHeight(max(height, 3))
}

// ---- model ----

type meInfo struct {
	Account struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"account"`
}

type modal int

const (
	modalNone modal = iota
	modalConfirm
	modalInput
	modalReveal
	modalHelp
	modalWait
)

type pending struct {
	act   action
	row   row
	input string
	st    *screenState
}

type model struct {
	ctx    context.Context
	opts   Options
	me     meInfo
	stack  []*group
	width  int
	height int

	status    string
	statusErr bool
	busy      int
	spinner   spinner.Model

	modal       modal
	pending     *pending
	confirmText string
	input       textinput.Model
	inputPrompt string
	revealTitle string
	reveal      string
	waitTitle   string
	waitText    string
	waitCancel  context.CancelFunc

	filtering   bool
	filterInput textinput.Model

	forges forgeList
}

type loadedMsg struct {
	st   *screenState
	rows []row
	err  error
}

type doneMsg struct {
	st     *screenState
	res    result
	err    error
	waited bool // the result of a wait step
}

func newModel(ctx context.Context, opts Options, me meInfo) *model {
	m := &model{ctx: ctx, opts: opts, me: me, width: 100, height: 30}
	m.spinner = spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(lipgloss.NewStyle().Foreground(colAccent)))
	m.input = textinput.New()
	m.filterInput = textinput.New()
	m.filterInput.Prompt = "/"
	m.stack = []*group{m.rootGroup()}
	return m
}

func (m *model) group() *group         { return m.stack[len(m.stack)-1] }
func (m *model) current() *screenState { g := m.group(); return g.screens[g.active] }

func (m *model) Init() tea.Cmd { return tea.Batch(m.spinner.Tick, m.load(m.current())) }

func (m *model) load(st *screenState) tea.Cmd {
	st.loading = true
	ctx := m.ctx
	return func() tea.Msg {
		rows, err := st.def.load(ctx)
		return loadedMsg{st: st, rows: rows, err: err}
	}
}

// show makes sure the current screen is loaded and sized.
func (m *model) show() tea.Cmd {
	st := m.current()
	m.resize()
	if !st.loaded && !st.loading {
		return m.load(st)
	}
	return nil
}

func (m *model) bodyHeight() int {
	// header, tabs, blank line, status, help (+ filter line)
	h := m.height - 5
	if m.filtering || m.current().filter != "" {
		h--
	}
	return h
}

func (m *model) resize() {
	for _, g := range m.stack {
		for _, s := range g.screens {
			s.layout(m.width, m.bodyHeight()-1)
		}
	}
}

func (m *model) setStatus(msg string, isErr bool) {
	m.status, m.statusErr = msg, isErr
}

func errText(err error) string {
	if e, ok := apierr.As(err); ok {
		if e.Hint != "" {
			return e.Message + " — " + e.Hint
		}
		return e.Message
	}
	return err.Error()
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case loadedMsg:
		st := msg.st
		st.loading, st.loaded, st.err = false, true, msg.err
		if msg.err == nil {
			st.rows = msg.rows
			st.applyFilter()
			st.layout(st.width, st.height) // column widths follow the content
		}
		return m, nil
	case doneMsg:
		m.busy--
		if msg.waited {
			if m.modal == modalWait {
				m.modal = modalNone
			}
			m.waitCancel()
			m.waitCancel = nil
			if errors.Is(msg.err, context.Canceled) {
				m.setStatus("Cancelled.", false)
				return m, nil
			}
		}
		if msg.err != nil {
			m.setStatus(errText(msg.err), true)
			return m, nil
		}
		if w := msg.res.wait; w != nil {
			return m, m.startWait(msg.st, w)
		}
		if a := msg.res.prompt; a != nil {
			return m, m.trigger(msg.st, *a)
		}
		m.setStatus(msg.res.status, false)
		if msg.res.reveal != "" {
			m.modal, m.reveal, m.revealTitle = modalReveal, msg.res.reveal, msg.res.revealTitle
		}
		if msg.res.pop && len(m.stack) > 1 {
			m.stack = m.stack[:len(m.stack)-1]
			return m, m.load(m.current())
		}
		return m, m.load(msg.st)
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.String() == "ctrl+c" {
		return m, tea.Quit
	}
	// Keys typed in quick succession can arrive as one message ("4n"); outside text fields each is
	// its own command.
	if k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste && m.modal != modalInput && !m.filtering {
		var cmds []tea.Cmd
		for _, r := range k.Runes {
			_, cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: k.Alt})
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)
	}
	switch m.modal {
	case modalConfirm:
		switch k.String() {
		case "y", "Y":
			m.modal = modalNone
			return m, m.run(m.pending)
		case "n", "N", "esc", "q":
			m.modal, m.pending = modalNone, nil
			m.setStatus("Cancelled.", false)
		}
		return m, nil
	case modalInput:
		switch k.String() {
		case "esc":
			m.modal, m.pending = modalNone, nil
			m.setStatus("Cancelled.", false)
			return m, nil
		case "enter":
			p := m.pending
			p.input = strings.TrimSpace(m.input.Value())
			m.input.SetValue("")
			m.modal = modalNone
			return m, m.proceed(p)
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(k)
		return m, cmd
	case modalWait:
		if k.String() == "esc" {
			m.waitCancel()
		}
		return m, nil
	case modalReveal, modalHelp:
		switch k.String() {
		case "enter", "esc", "q", "?":
			m.modal = modalNone
		}
		return m, nil
	}

	st := m.current()
	if m.filtering {
		switch k.String() {
		case "enter":
			m.filtering = false
			m.filterInput.Blur()
		case "esc":
			m.filtering = false
			m.filterInput.Blur()
			m.filterInput.SetValue("")
			st.filter = ""
			st.applyFilter()
			m.resize()
		default:
			var cmd tea.Cmd
			m.filterInput, cmd = m.filterInput.Update(k)
			st.filter = m.filterInput.Value()
			st.applyFilter()
			return m, cmd
		}
		return m, nil
	}

	g := m.group()
	switch s := k.String(); s {
	case "q":
		if len(m.stack) == 1 {
			return m, tea.Quit
		}
		m.stack = m.stack[:len(m.stack)-1]
		return m, m.show()
	case "esc", "backspace":
		if st.filter != "" {
			st.filter = ""
			m.filterInput.SetValue("")
			st.applyFilter()
			m.resize()
			return m, nil
		}
		if len(m.stack) > 1 {
			m.stack = m.stack[:len(m.stack)-1]
			return m, m.show()
		}
		return m, nil
	case "tab", "right", "l":
		g.active = (g.active + 1) % len(g.screens)
		return m, m.show()
	case "shift+tab", "left", "h":
		g.active = (g.active - 1 + len(g.screens)) % len(g.screens)
		return m, m.show()
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if i := int(s[0] - '1'); i < len(g.screens) {
			g.active = i
			return m, m.show()
		}
		return m, nil
	case "r", "ctrl+r":
		m.setStatus("", false)
		return m, m.load(st)
	case "/":
		m.filtering = true
		m.filterInput.SetValue(st.filter)
		m.resize()
		return m, m.filterInput.Focus()
	case "?":
		m.modal = modalHelp
		return m, nil
	case "enter":
		if r, ok := st.selected(); ok && st.def.enter != nil {
			m.stack = append(m.stack, st.def.enter(r))
			m.setStatus("", false)
			return m, m.show()
		}
		return m, nil
	case "o":
		if r, ok := st.selected(); ok && r.url != "" && m.opts.Open != nil {
			m.opts.Open(r.url)
			m.setStatus("Opened "+r.url, false)
		}
		return m, nil
	}
	for _, a := range st.def.actions {
		if a.key == k.String() {
			return m, m.trigger(st, a)
		}
	}
	var cmd tea.Cmd
	st.table, cmd = st.table.Update(k)
	return m, cmd
}

// trigger starts an action: input dialog → confirm dialog → run.
func (m *model) trigger(st *screenState, a action) tea.Cmd {
	r, ok := st.selected()
	if a.needRow && !ok {
		m.setStatus("Nothing selected.", true)
		return nil
	}
	p := &pending{act: a, row: r, st: st}
	if a.input != nil {
		prompt, initial := a.input(r)
		if prompt == "" {
			p.input = initial
			return m.proceed(p)
		}
		m.inputPrompt = prompt
		m.input.SetValue(initial)
		m.input.CursorEnd()
		m.modal, m.pending = modalInput, p
		return m.input.Focus()
	}
	return m.proceed(p)
}

func (m *model) proceed(p *pending) tea.Cmd {
	if p.act.confirm != nil {
		if text := p.act.confirm(p.row, p.input); text != "" {
			m.modal, m.pending, m.confirmText = modalConfirm, p, text
			return nil
		}
	}
	return m.run(p)
}

func (m *model) run(p *pending) tea.Cmd {
	m.pending = nil
	m.busy++
	m.setStatus("Working…", false)
	ctx := m.ctx
	return func() tea.Msg {
		res, err := p.act.run(ctx, p.row, p.input)
		return doneMsg{st: p.st, res: res, err: err}
	}
}

// startWait shows a wait step's dialog and runs it until it returns or is cancelled.
func (m *model) startWait(st *screenState, w *wait) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.waitCancel = cancel
	m.modal, m.waitTitle, m.waitText = modalWait, w.title, w.text
	m.busy++
	m.setStatus("Waiting…", false)
	return func() tea.Msg {
		res, err := w.run(ctx)
		return doneMsg{st: st, res: res, err: err, waited: true}
	}
}

// ---- view ----

var (
	colAccent = lipgloss.AdaptiveColor{Light: "#0a7ea4", Dark: "#5fd7ff"}
	colDim    = lipgloss.AdaptiveColor{Light: "#8a8a8a", Dark: "#6c6c6c"}
	colErr    = lipgloss.AdaptiveColor{Light: "#c62828", Dark: "#ff6b6b"}
	colOK     = lipgloss.AdaptiveColor{Light: "#2e7d32", Dark: "#87d787"}

	sTitle     = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	sDim       = lipgloss.NewStyle().Foreground(colDim)
	sTab       = lipgloss.NewStyle().Padding(0, 1).Foreground(colDim)
	sTabActive = lipgloss.NewStyle().Padding(0, 1).Bold(true).Foreground(lipgloss.Color("0")).Background(colAccent)
	sErr       = lipgloss.NewStyle().Foreground(colErr)
	sOK        = lipgloss.NewStyle().Foreground(colOK)
	sKey       = lipgloss.NewStyle().Bold(true)
	sDialog    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Padding(1, 2)
)

func (m *model) View() string {
	var b strings.Builder
	who := fmt.Sprintf("%s (%s)", m.me.Account.Name, m.me.Account.Role)
	head := sTitle.Render("forge-pages") + sDim.Render("  "+m.opts.Server+"  ·  "+who)
	if m.busy > 0 {
		head += "  " + m.spinner.View()
	}
	b.WriteString(head + "\n")
	b.WriteString(m.tabsView() + "\n\n")

	st := m.current()
	body := m.bodyView(st)
	switch m.modal {
	case modalConfirm:
		body = m.dialog(m.confirmText + "\n\n" + sKey.Render("y") + " yes   " + sKey.Render("n") + " no")
	case modalInput:
		body = m.dialog(m.inputPrompt + "\n\n" + m.input.View() + "\n\n" + sDim.Render("enter to continue, esc to cancel"))
	case modalReveal:
		body = m.dialog(sTitle.Render(m.revealTitle) + "\n\n" + m.reveal + "\n\n" + sDim.Render("This is shown only once. enter to close"))
	case modalHelp:
		body = m.dialog(m.helpText())
	case modalWait:
		body = m.dialog(sTitle.Render(m.waitTitle) + "\n\n" + m.waitText + "\n\n" + m.spinner.View() + sDim.Render(" waiting… esc to cancel"))
	}
	b.WriteString(lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body) + "\n")
	if m.filtering || st.filter != "" {
		b.WriteString(m.filterInput.View() + "\n")
	}
	switch {
	case m.statusErr:
		b.WriteString(sErr.Render(truncate(m.status, m.width)) + "\n")
	case m.status != "":
		b.WriteString(sOK.Render(truncate(m.status, m.width)) + "\n")
	default:
		b.WriteString("\n")
	}
	b.WriteString(truncate(m.keysView(st), m.width))
	return b.String()
}

func (m *model) tabsView() string {
	var crumbs []string
	for _, g := range m.stack[:len(m.stack)-1] {
		crumbs = append(crumbs, g.title)
	}
	g := m.group()
	var parts []string
	if len(crumbs) > 0 || len(m.stack) > 1 {
		parts = append(parts, sDim.Render(strings.Join(append(crumbs, g.title), " › ")+"  "))
	}
	for i, s := range g.screens {
		label := fmt.Sprintf("%d %s", i+1, s.def.title)
		if i == g.active {
			parts = append(parts, sTabActive.Render(label))
		} else {
			parts = append(parts, sTab.Render(label))
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func (m *model) bodyView(st *screenState) string {
	switch {
	case st.err != nil:
		return sErr.Render(errText(st.err)) + "\n\n" + sDim.Render("r to retry")
	case !st.loaded:
		return m.spinner.View() + " Loading…"
	case len(st.rows) == 0:
		empty := st.def.empty
		if empty == "" {
			empty = "Nothing here yet."
		}
		return sDim.Render(empty)
	case len(st.shown) == 0:
		return sDim.Render("No matches for “" + st.filter + "”.")
	}
	return st.table.View()
}

func (m *model) dialog(content string) string {
	box := sDialog.Width(min(70, max(m.width-4, 20))).Render(content)
	return lipgloss.Place(m.width, m.bodyHeight(), lipgloss.Center, lipgloss.Center, box)
}

func (m *model) keysView(st *screenState) string {
	var parts []string
	add := func(k, h string) { parts = append(parts, sKey.Render(k)+" "+sDim.Render(h)) }
	if st.def.enter != nil {
		add("enter", "open")
	}
	for _, a := range st.def.actions {
		add(a.key, a.help)
	}
	if len(m.group().screens) > 1 {
		add("tab", "next")
	}
	if len(m.stack) > 1 {
		add("esc", "back")
	}
	add("/", "filter")
	add("?", "help")
	add("q", "quit")
	return strings.Join(parts, "  ")
}

func (m *model) helpText() string {
	lines := []string{
		sTitle.Render("Keys"), "",
		"↑/↓ j/k        move            pgup/pgdn  page",
		"tab ←/→ 1-9    switch tab      enter      open",
		"esc            back            /          filter",
		"o              open in browser r          refresh",
		"q              back / quit     ctrl+c     quit",
	}
	if acts := m.current().def.actions; len(acts) > 0 {
		lines = append(lines, "", sTitle.Render("On this screen"), "")
		for _, a := range acts {
			lines = append(lines, fmt.Sprintf("%-14s %s", a.key, a.help))
		}
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, w int) string {
	if w <= 1 || lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)) > w-1 {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
