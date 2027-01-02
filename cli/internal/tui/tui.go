// Package tui is the full-screen terminal UI (`git pages tui`): browse projects, previews,
// deployments, tokens, domains, namespaces, invites and users, and act on them, through the same
// HTTP API as the CLI.
//
// All model state changes happen in Update. Commands (screen loads, actions) run off the UI
// goroutine and only return messages; they read the immutable options and their own arguments.
package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/sync/errgroup"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/cli/internal/login"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Options configure the TUI.
type Options struct {
	Client *api.Client            // logged in
	Open   func(url string) error // opens a URL in the browser; may take a moment to notice a failure
	Poll   login.PollInterval     // overrides the login poll interval (tests)
}

// Run starts the TUI and blocks until the user quits.
func Run(ctx context.Context, opts Options) error {
	// Leaving cancels downloads, which then remove their partial files.
	ctx, cancel := context.WithCancel(ctx)
	m, err := start(ctx, opts)
	if err != nil {
		cancel()
		return err
	}
	defer m.saving.Lock() // for good: nothing may start writing any more
	defer cancel()
	_, err = tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil //nolint:nilerr // interrupted by a signal: a normal way to leave
	}
	return err
}

// start loads what the first screen needs, all at once.
func start(ctx context.Context, opts Options) (*model, error) {
	var me apitypes.Me
	var info apitypes.ServerInfo
	g, both := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		me, err = opts.Client.Me(both)
		return err
	})
	g.Go(func() (err error) {
		info, err = opts.Client.ServerInfo(both)
		return err
	})
	// The projects can take longer than the rest, which the screen needn't wait for.
	type answer struct {
		page rowPage
		err  error
	}
	first := make(chan answer, 1)
	go func() {
		page, err := (&model{opts: opts}).projectsScreen().load(ctx, api.ListOptions{Page: 1})
		first <- answer{page, err}
	}()
	if err := g.Wait(); err != nil {
		return nil, err
	}
	m := newModel(ctx, opts, me, info)
	projects := m.current().def
	load := projects.load
	projects.load = func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
		if opts == (api.ListOptions{Page: 1}) {
			select {
			case a, ok := <-first:
				if ok {
					close(first) // later loads ask again
					return a.page, a.err
				}
			case <-ctx.Done():
				return rowPage{}, ctx.Err()
			}
		}
		return load(ctx, opts)
	}
	return m, nil
}

// pageSize is how many rows the server returns per page.
const pageSize = 25

// ---- screen definitions ----

type row struct {
	key   string // identifies the row in messages (name, id, …)
	cells []string
	links []link // see newLinks: "o" opens the first one, "g" lists them all
	data  any    // the API value the row shows, for actions
}

// link is a page a row leads to.
type link struct{ label, url string }

// newLinks are a row's links, the main one first, without empty URLs and repeated ones. The server
// builds the forge's: an empty one means that there is no page.
func newLinks(ls ...link) []link {
	var out []link
	for _, l := range ls {
		if l.url != "" && !slices.ContainsFunc(out, func(o link) bool { return o.url == l.url }) {
			out = append(out, l)
		}
	}
	return out
}

// leadWith makes the link with label the main one, if there is one.
func leadWith(ls []link, label string) []link {
	i := slices.IndexFunc(ls, func(l link) bool { return l.label == label })
	if i <= 0 {
		return ls
	}
	return slices.Concat(ls[i:i+1], ls[:i], ls[i+1:])
}

// payload is the row's API value as a T.
func payload[T any](r row) (T, bool) {
	v, ok := r.data.(T)
	return v, ok
}

// rowPage is what a screen loaded: the rows of one page, and how many there are on all of them.
type rowPage struct {
	rows     []row
	total    int      // 0: the screen isn't a list with pages
	failures []string // forges whose rows are missing
}

// pageOf is the page of a list, with its items as rows.
func pageOf[T any](l api.List[T], rows []row) rowPage {
	return rowPage{rows: rows, total: l.Total, failures: l.Failures}
}

type col struct {
	title string
	width int  // fixed width, or the minimum for flex columns
	flex  bool // takes a share of the remaining width
	drop  int  // on narrow terminals columns are left out, the highest number first; 0: never
}

type result struct {
	filters     *api.ListOptions
	status      string
	reveal      string // shown once in a dialog (new tokens, invite commands)
	revealTitle string
	guide       bool // reveal is a guide without secrets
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
	choose    func(r row) choices                  // picks the input from a list instead; without options the first initial value is used as is
	secret    bool                                 // the input is a password: never echoed
	confirm   func(r row, input string) string     // asks y/N first
	run       func(ctx context.Context, r row, input string) (result, error)
}

func (a action) binding() key.Binding {
	return key.NewBinding(key.WithKeys(a.key), key.WithHelp(a.key, a.help))
}

type screen struct {
	title   string
	columns []col
	load    func(ctx context.Context, opts api.ListOptions) (rowPage, error)
	seed    []row // rows to show until the first load, from the list that led here
	refused bool  // the server will refuse to load it: ask only when it's shown
	details bool  // its rows are fields whose long values wrap: see wrapDetails
	forges  bool  // its dialogs use the login forges: load them along with the rows
	actions []action
	enter   func(r row) *group // drill down; nil: there is nothing below this row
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
	filters                 api.ListOptions
	serverFilter            string
	failures                []string
	def                     *screen
	table                   table.Model
	fields                  []row // of a details screen: the rows before they were wrapped
	rows                    []row
	shown                   []row
	page, total, generation int
	filter                  string
	loaded                  bool
	loading                 bool
	stale                   bool         // an action may have changed it: reload when it's shown again
	early                   bool         // its rows were asked for before it was shown: actions wait for newer ones
	ahead                   bool         // the last load started before it was shown
	from                    *screenState // the list with the row that seeded it
	fromKey                 string
	err                     error
	width                   int
	height                  int
}

func newScreenState(s *screen) *screenState {
	st := table.DefaultStyles()
	st.Header = st.Header.BorderStyle(lipgloss.NormalBorder()).BorderBottom(true).BorderForeground(colDim).Bold(true)
	st.Selected = st.Selected.Foreground(lipgloss.Color("0")).Background(colAccent).Bold(false)
	t := table.New(table.WithFocused(true), table.WithKeyMap(keys.table), table.WithStyles(st))
	ss := &screenState{def: s, table: t}
	ss.layout(100, 20) // the table needs columns before rows; resized on the first WindowSizeMsg
	if s.seed != nil {
		ss.loaded, ss.stale, ss.early = true, true, true
		ss.setRows(s.seed)
	}
	return ss
}

// forget drops a row that the server refuses by now, and has the list load again.
func (s *screenState) forget(key string) {
	s.stale = true
	s.rows = slices.DeleteFunc(s.rows, func(r row) bool { return r.key == key })
	s.applyFilter()
}

// selected is the row under the cursor. After a failed load none is: the rows aren't shown then.
func (s *screenState) selected() (row, bool) {
	i := s.table.Cursor()
	if s.err != nil || i < 0 || i >= len(s.shown) {
		return row{}, false
	}
	return s.shown[i], true
}

// overrides reports whether one of the screen's actions takes k from a global key. Without rows to
// act on, or when loading failed, the global key keeps working.
func (s *screenState) overrides(k tea.KeyMsg) bool {
	_, ok := s.selected()
	return ok && slices.ContainsFunc(s.def.actions, func(a action) bool { return key.Matches(k, a.binding()) })
}

// reselect moves the cursor back to the row with key after a reload reordered the rows. Without
// such a row it stays where it is.
func (s *screenState) reselect(key string) {
	if r, ok := s.selected(); !ok || r.key == key {
		return
	}
	if i := slices.IndexFunc(s.shown, func(r row) bool { return r.key == key }); i >= 0 {
		s.table.SetCursor(i)
	}
}

// setRows shows newly loaded rows.
func (s *screenState) setRows(rows []row) {
	if s.def.details {
		s.fields, s.rows = rows, wrapDetails(rows, s.width)
	} else {
		for _, r := range rows {
			for i, c := range r.cells {
				r.cells[i] = format.Printable(c)
			}
		}
		s.rows = rows
	}
	s.applyFilter()
}

func (s *screenState) applyFilter() {
	s.shown = s.shown[:0]
	for _, r := range s.rows {
		if (s.total > 0 && s.filter == s.serverFilter) || format.Match(s.filter, r.cells...) {
			s.shown = append(s.shown, r)
		}
	}
	trs := make([]table.Row, len(s.shown))
	for i, r := range s.shown {
		trs[i] = r.cells
	}
	s.table.SetRows(trs)
	// The table's cursor is -1 after a filter that matched nothing; without this no row would be selected.
	if c := s.table.Cursor(); len(trs) > 0 && (c < 0 || c >= len(trs)) {
		s.table.SetCursor(min(max(c, 0), len(trs)-1))
	}
}

// layout sizes the table: columns that don't fit are left out (see col.drop); fixed columns keep their width; flex columns start at their minimum (or
// their content, if narrower), grow towards their widest cell in turn, and whatever is left goes to
// the last flex column.
func (s *screenState) layout(width, height int) {
	resized := width != s.width
	s.width, s.height = width, height
	if resized && s.def.details {
		sel, _ := s.selected()
		s.setRows(s.fields)
		s.reselect(sel.key)
	}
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
	for rest < 0 {
		next := -1
		for i, c := range cols {
			if c.drop > 0 && widths[i] > 0 && (next < 0 || c.drop > cols[next].drop) {
				next = i
			}
		}
		if next < 0 {
			break
		}
		rest += widths[next] + 2
		widths[next], want[next] = 0, 0 // the table skips columns without a width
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
		if cols[i].flex && widths[i] > 0 {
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

// pending is an action on its way through its dialogs.
type pending struct {
	act   action
	row   row
	input string
	st    *screenState
}

type model struct {
	ctx    context.Context
	opts   Options
	me     apitypes.Me
	info   apitypes.ServerInfo
	stack  []*group
	width  int
	height int

	status    string
	statusErr bool
	busy      int
	spinner   spinner.Model

	dialog dialog // shown over the current screen, and gets the keys; nil: none. See open.
	scroll int    // the first line shown of a dialog that doesn't fit

	filtering   bool
	filterInput textinput.Model

	forges []string // hosts of the forges with login, as last loaded

	saving sync.Mutex // held while a download writes to disk
}

type loadedMsg struct {
	st               *screenState
	generation, page int
	search           string
	loaded           rowPage
	err              error
}

// forgesLoadedMsg carries the hosts of the forges with login configured.
type forgesLoadedMsg struct{ hosts []string }

type doneMsg struct {
	st     *screenState
	res    result
	err    error
	waited bool // the result of a wait step
}

// openedMsg says whether the browser started.
type openedMsg struct {
	url string
	err error
}

func newModel(ctx context.Context, opts Options, me apitypes.Me, info apitypes.ServerInfo) *model {
	m := &model{ctx: ctx, opts: opts, me: me, info: info, width: 100, height: 30}
	m.spinner = spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(lipgloss.NewStyle().Foreground(colAccent)))
	m.filterInput = textinput.New()
	m.filterInput.Prompt = "/"
	m.stack = []*group{m.rootGroup()}
	return m
}

func (m *model) group() *group         { return m.stack[len(m.stack)-1] }
func (m *model) current() *screenState { g := m.group(); return g.screens[g.active] }

func (m *model) Init() tea.Cmd { return tea.Batch(m.spinner.Tick, m.load(m.current())) }

func (m *model) load(st *screenState) tea.Cmd { return m.loadPage(st, st.page) }

// loadPage loads one page of a screen. The screen moves to it only when it loads.
func (m *model) loadPage(st *screenState, page int) tea.Cmd {
	st.loading, st.stale = true, false
	st.ahead = st != m.current()
	st.generation++
	generation := st.generation
	opts := st.filters
	opts.Page = max(1, page)
	opts.Search = st.filter
	ctx := m.ctx
	rows := func() tea.Msg {
		loaded, err := st.def.load(ctx, opts)
		return loadedMsg{st: st, generation: generation, page: opts.Page, search: opts.Search, loaded: loaded, err: err}
	}
	if !st.def.forges {
		return rows
	}
	return tea.Batch(rows, m.loadForges())
}

// loadForges fetches the login forges; dialogs prefill from them when they are known.
func (m *model) loadForges() tea.Cmd {
	ctx, c := m.ctx, m.opts.Client
	return func() tea.Msg {
		fs, err := c.LoginForges(ctx)
		if err != nil {
			return nil // optional: dialogs just don't prefill
		}
		hosts := make([]string, len(fs))
		for i, f := range fs {
			hosts[i] = f.Host
		}
		return forgesLoadedMsg{hosts: hosts}
	}
}

// openGroup opens a view. Its other tabs load along with the first, so that switching to one doesn't wait,
// except those the server will refuse.
func (m *model) openGroup(g *group) tea.Cmd {
	m.stack = append(m.stack, g)
	m.setStatus("", false)
	cmds := []tea.Cmd{m.show()}
	for _, st := range g.screens[1:] {
		if !st.def.refused {
			cmds = append(cmds, m.load(st))
		}
	}
	return tea.Batch(cmds...)
}

// show makes sure the current screen is loaded and sized.
func (m *model) show() tea.Cmd {
	st := m.current()
	m.resize()
	if st.stale || !st.loaded && !st.loading {
		return m.load(st)
	}
	return nil
}

func (m *model) bodyHeight() int {
	// header, tabs, blank line, status, help (+ filter line)
	h := m.height - 5
	if m.filterLine(m.current()) != "" {
		h--
	}
	return max(h, 1)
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

// refused reports whether the server answered and said no, unlike when it can't be reached or fails.
func refused(err error) bool {
	e, ok := apierr.As(err)
	return ok && e.Status < http.StatusInternalServerError
}

// stillLoading is the status after an action on rows that are about to be replaced.
const stillLoading = "Still loading. Try again in a moment."

// errText is what to show of an error. It may name a file that someone else named.
func errText(err error) string {
	text := err.Error()
	if e, ok := apierr.As(err); ok {
		text = e.Message
		if e.Hint != "" {
			text += " — " + e.Hint
		}
	}
	return format.PrintableText(text)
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
		if msg.generation != st.generation {
			return m, nil
		}
		turned := msg.page != st.page
		if msg.err == nil {
			st.failures = msg.loaded.failures
			st.serverFilter = msg.search
			st.total = msg.loaded.total
			st.page = msg.page
			if last := max(1, (st.total+pageSize-1)/pageSize); st.page > last {
				st.page = last
				return m, m.load(st)
			}
		}
		st.loading, st.loaded, st.err = false, true, msg.err
		// What was asked for before the screen was shown is shown at once, and loaded again when it is.
		st.early = st.ahead || st != m.current()
		st.stale = st.stale || st.early
		if msg.err == nil {
			sel, _ := st.selected()
			st.setRows(msg.loaded.rows)
			st.reselect(sel.key)
			if turned {
				st.table.GotoTop()
			}
			st.layout(st.width, st.height) // column widths follow the content
		}
		if st.from != nil && refused(msg.err) {
			st.from.forget(st.fromKey)
		}
		if st == m.current() && !st.early && m.status == stillLoading {
			m.setStatus("", false)
		}
		if m.current().stale {
			return m, m.show()
		}
		return m, nil
	case forgesLoadedMsg:
		m.forges = msg.hosts
		return m, nil
	case openedMsg:
		m.opened(msg)
		return m, nil
	case doneMsg:
		return m, m.done(msg)
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

// done handles an action's (or wait step's) result.
func (m *model) done(msg doneMsg) tea.Cmd {
	m.busy--
	if msg.waited {
		if d, ok := m.dialog.(*waitDialog); ok {
			d.cancel()
			m.dialog = nil
		}
		if errors.Is(msg.err, context.Canceled) {
			m.setStatus("Cancelled.", false)
			return nil
		}
	}
	if msg.err != nil {
		// It may have been refused because the screen is out of date, or have failed halfway.
		m.setStatus(errText(msg.err), true)
		m.invalidate()
		return m.show()
	}
	if w := msg.res.wait; w != nil {
		return m.startWait(msg.st, w)
	}
	if a := msg.res.prompt; a != nil {
		m.setStatus("", false)
		return m.trigger(msg.st, *a)
	}
	if msg.res.filters != nil {
		msg.st.filters = *msg.res.filters
		msg.st.page = 1
	}
	m.setStatus(msg.res.status, false)
	if msg.res.reveal != "" {
		m.open(&revealDialog{title: msg.res.revealTitle, body: msg.res.reveal, guide: msg.res.guide})
	}
	m.invalidate()
	if msg.res.pop {
		m.leave(msg.st)
	}
	return m.show()
}

// invalidate has every screen load again when it is shown: an action changes more than its own, e.g.
// a registration also changes the project list.
func (m *model) invalidate() {
	for _, g := range m.stack {
		for _, s := range g.screens {
			s.stale = s.loaded || s.loading
		}
	}
}

// leave closes the view that holds a screen, and those opened from it, unless it was already left.
func (m *model) leave(st *screenState) {
	if i := slices.IndexFunc(m.stack, func(g *group) bool { return slices.Contains(g.screens, st) }); i > 0 {
		m.stack = m.stack[:i]
	}
}

// open shows a dialog.
func (m *model) open(d dialog) {
	m.dialog, m.scroll = d, 0
}

// scrollDialog moves through a dialog that doesn't fit. View keeps the position in range.
func (m *model) scrollDialog(k tea.KeyMsg) bool {
	if _, choosing := m.dialog.(*choiceDialog); choosing && (k.Type == tea.KeyUp || k.Type == tea.KeyDown) {
		return false // they move its cursor
	}
	switch k.Type {
	case tea.KeyUp:
		m.scroll--
	case tea.KeyDown:
		m.scroll++
	case tea.KeyPgUp:
		m.scroll -= m.bodyHeight() / 2
	case tea.KeyPgDown:
		m.scroll += m.bodyHeight() / 2
	default:
		return false
	}
	return true
}

// idle reports whether nothing is running. Only one action runs at a time: its result may open the
// next dialog or show a secret, which must not land on top of something else.
func (m *model) idle() bool {
	if m.busy > 0 {
		m.setStatus("Still working. Wait for it to finish.", false)
	}
	return m.busy == 0
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	if key.Matches(k, keys.forceQuit) {
		return tea.Quit
	}
	// Keys typed in quick succession can arrive as one message ("4n"); outside text fields each is
	// its own command.
	if _, typing := m.dialog.(*inputDialog); k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste && !typing && !m.filtering {
		var cmds []tea.Cmd
		for _, r := range k.Runes {
			cmds = append(cmds, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: k.Alt}))
		}
		return tea.Batch(cmds...)
	}
	if m.dialog != nil {
		if m.scrollDialog(k) {
			return nil
		}
		return m.dialog.update(m, k)
	}
	if m.filtering {
		return m.filterKey(k)
	}

	st, g := m.current(), m.group()
	switch {
	case key.Matches(k, keys.prevPage):
		if st.page > 1 && !st.loading {
			return m.loadPage(st, st.page-1)
		}
		return nil
	case key.Matches(k, keys.nextPage):
		if st.page*pageSize < st.total && !st.loading {
			return m.loadPage(st, st.page+1)
		}
		return nil
	case key.Matches(k, keys.quit):
		if len(m.stack) == 1 {
			if m.busy > 0 {
				m.setStatus("Still working. ctrl+c quits anyway.", false)
				return nil
			}
			return tea.Quit
		}
		m.stack = m.stack[:len(m.stack)-1]
		m.setStatus("", false)
		return m.show()
	case key.Matches(k, keys.back):
		if st.filter != "" {
			m.clearFilter(st)
			st.page = 1
			return m.load(st)
		}
		if len(m.stack) > 1 {
			m.stack = m.stack[:len(m.stack)-1]
			m.setStatus("", false)
			return m.show()
		}
		return nil
	case key.Matches(k, keys.nextTab):
		return m.activate(g, (g.active+1)%len(g.screens))
	case key.Matches(k, keys.prevTab):
		return m.activate(g, (g.active-1+len(g.screens))%len(g.screens))
	case key.Matches(k, keys.tabN):
		if i := int(k.String()[0] - '1'); i < len(g.screens) {
			return m.activate(g, i)
		}
		return nil
	case key.Matches(k, keys.refresh) && !st.overrides(k):
		m.setStatus("", false)
		return m.load(st)
	case key.Matches(k, keys.filter):
		if !m.idle() {
			return nil
		}
		m.filtering = true
		m.filterInput.SetValue(st.filter)
		m.resize()
		return m.filterInput.Focus()
	case key.Matches(k, keys.help):
		if m.idle() {
			m.open(helpDialog{})
		}
		return nil
	case key.Matches(k, keys.enter):
		if r, ok := st.selected(); ok && st.def.enter != nil {
			if g := st.def.enter(r); g != nil {
				for _, s := range g.screens {
					if s.def.seed != nil {
						s.from, s.fromKey = st, r.key
					}
				}
				return m.openGroup(g)
			}
		}
		return nil
	case key.Matches(k, keys.browse):
		r, _ := st.selected()
		return m.openMain(r)
	case key.Matches(k, keys.links):
		r, _ := st.selected()
		return m.openLinks(r)
	}
	for _, a := range st.def.actions {
		if key.Matches(k, a.binding()) {
			if !m.idle() {
				return nil
			}
			return m.trigger(st, a)
		}
	}
	var cmd tea.Cmd
	st.table, cmd = st.table.Update(k)
	return cmd
}

// openMain opens a row's main link.
func (m *model) openMain(r row) tea.Cmd {
	if len(r.links) == 0 {
		m.setStatus("No links here.", false)
		return nil
	}
	return m.browse(r.links[0].url)
}

// openLinks lists a row's links to open one. A single one opens at once.
func (m *model) openLinks(r row) tea.Cmd {
	if len(r.links) < 2 {
		return m.openMain(r)
	}
	if !m.idle() {
		return nil
	}
	c := choices{prompt: "Open in browser", urls: true}
	for _, l := range r.links {
		c.options = append(c.options, option{value: l.label, hint: l.url})
	}
	m.open(&choiceDialog{choices: c, then: func(o option) tea.Cmd { return m.browse(o.hint) }})
	return nil
}

func opening(url string) string { return "Opening " + url + "…" }

// browse opens a URL in the browser. The result arrives as an openedMsg.
func (m *model) browse(url string) tea.Cmd {
	open := m.opts.Open
	if open == nil {
		return nil
	}
	m.setStatus(opening(url), false)
	return func() tea.Msg { return openedMsg{url: url, err: open(url)} }
}

// opened reports what browse did. Without a browser (e.g. over SSH) it shows the URL to copy, unless a
// dialog or the filter has the keys by now.
func (m *model) opened(msg openedMsg) {
	switch current := m.status == opening(msg.url); {
	case msg.err != nil && m.dialog == nil && !m.filtering:
		if current {
			m.setStatus("", false)
		}
		m.open(&urlDialog{url: msg.url, err: msg.err})
	case msg.err != nil:
		m.setStatus("No browser opened for "+msg.url, true)
	case current:
		m.setStatus("Opened "+msg.url, false)
	}
}

// activate switches to a tab.
func (m *model) activate(g *group, tab int) tea.Cmd {
	g.active = tab
	m.setStatus("", false)
	return m.show()
}

// filterKey edits the filter of the current screen.
func (m *model) filterKey(k tea.KeyMsg) tea.Cmd {
	st := m.current()
	switch k.Type {
	case tea.KeyEnter:
		m.filtering = false
		m.filterInput.Blur()
		st.page = 1
		return m.load(st)
	case tea.KeyEsc:
		m.filtering = false
		m.filterInput.Blur()
		m.clearFilter(st)
		st.page = 1
		return m.load(st)
	default:
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(k)
		st.filter = m.filterInput.Value()
		st.applyFilter()
		return cmd
	}
}

func (m *model) clearFilter(st *screenState) {
	st.filter = ""
	m.filterInput.SetValue("")
	st.applyFilter()
	m.resize()
}

// trigger starts an action: input or choice dialog → confirm dialog → run.
func (m *model) trigger(st *screenState, a action) tea.Cmd {
	r, ok := st.selected()
	if ok && st.early {
		m.setStatus(stillLoading, false)
		return nil
	}
	if a.needRow && !ok {
		m.setStatus("Nothing selected.", true)
		return nil
	}
	p := &pending{act: a, row: r, st: st}
	if a.choose != nil {
		c := a.choose(r)
		if len(c.options) == 0 {
			p.input = strings.Join(c.initial, ",")
			return m.proceed(p)
		}
		m.open(newChoiceDialog(p, c))
		return nil
	}
	if a.input != nil {
		prompt, initial := a.input(r)
		if prompt == "" {
			p.input = initial
			return m.proceed(p)
		}
		d := newInputDialog(p, prompt, initial)
		if a.secret {
			d.input.EchoMode = textinput.EchoPassword
			d.input.EchoCharacter = '•'
		}
		m.open(d)
		return d.input.Focus()
	}
	return m.proceed(p)
}

func (m *model) proceed(p *pending) tea.Cmd {
	if p.act.confirm != nil {
		if text := p.act.confirm(p.row, p.input); text != "" {
			m.open(&confirmDialog{p: p, text: text})
			return nil
		}
	}
	return m.run(p)
}

func (m *model) run(p *pending) tea.Cmd {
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
	m.open(&waitDialog{title: w.title, text: w.text, cancel: cancel})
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
	colWarn   = lipgloss.AdaptiveColor{Light: "#9a6700", Dark: "#ffd787"}
	colOK     = lipgloss.AdaptiveColor{Light: "#2e7d32", Dark: "#87d787"}

	sTitle     = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	sDim       = lipgloss.NewStyle().Foreground(colDim)
	sTab       = lipgloss.NewStyle().Padding(0, 1).Foreground(colDim)
	sTabActive = lipgloss.NewStyle().Padding(0, 1).Bold(true).Foreground(lipgloss.Color("0")).Background(colAccent)
	sErr       = lipgloss.NewStyle().Foreground(colErr)
	sOK        = lipgloss.NewStyle().Foreground(colOK)
	sWarn      = lipgloss.NewStyle().Foreground(colWarn)
	sKey       = lipgloss.NewStyle().Bold(true)
	sDialog    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Padding(1, 2)
)

func (m *model) View() string {
	var b strings.Builder
	b.WriteString(m.headerView() + "\n")
	b.WriteString(m.tabsView() + "\n\n")

	st := m.current()
	body := m.bodyView(st)
	if m.dialog != nil {
		body = m.box(m.dialog.view(m))
	}
	b.WriteString(lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body) + "\n")
	if l := m.filterLine(st); l != "" {
		b.WriteString(l + "\n")
	}
	b.WriteString(m.statusView(st) + "\n")
	if m.dialog == nil { // a dialog names its own keys
		b.WriteString(m.keysView(st))
	}
	return b.String()
}

// headerView is where you are and who you are; the server gives way on narrow terminals.
func (m *model) headerView() string {
	var crumbs string
	for _, g := range m.stack[1:] {
		crumbs += " › " + g.title
	}
	busy := ""
	if m.busy > 0 {
		busy = "  " + m.spinner.View()
	}
	head := sTitle.Render(m.stack[0].title) + crumbs
	who := fmt.Sprintf("  %s (%s) · %s", m.me.Account.Name, m.me.Account.Role, m.opts.Client.Server())
	rest := m.width - lipgloss.Width(head) - lipgloss.Width(busy)
	if rest < 4 {
		return format.Truncate(head, m.width)
	}
	return head + sDim.Render(format.Truncate(who, rest)) + busy
}

// filterLine is the filter being typed, or the filters that hide rows; empty without any.
func (m *model) filterLine(st *screenState) string {
	if m.filtering {
		return m.filterInput.View()
	}
	var parts []string
	if st.filter != "" {
		parts = append(parts, "/"+st.filter+sDim.Render("  esc clears"))
	}
	if f := st.filters; f.Forge != "" || f.Namespace != "" || f.Eligible {
		on := cmp.Or(f.Namespace, f.Forge, "all forges")
		if f.Eligible {
			on += ", eligible only"
		}
		parts = append(parts, sDim.Render("Showing "+on))
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(strings.Join(parts, "   "))
}

// statusView is what the last action did, or what is missing, with the list position beside it.
func (m *model) statusView(st *screenState) string {
	position := ""
	if st.total > 0 && len(st.rows) > 0 && st.err == nil {
		position = fmt.Sprintf("%d–%d of %d", (st.page-1)*pageSize+1, min(st.page*pageSize, st.total), st.total)
		if st.total > pageSize {
			position = sKey.Render("[ ]") + sDim.Render(" page  "+position)
		} else {
			position = sDim.Render(position)
		}
	}
	text, style := m.status, sOK
	switch {
	case m.statusErr:
		style = sErr
	case text == "" && len(st.failures) > 0:
		text, style = "Unavailable: "+strings.Join(st.failures, ", ")+". Press n to enter a repository by hand.", sWarn
	}
	room := max(m.width-lipgloss.Width(position)-2, 0)
	left := style.Render(format.Truncate(text, room))
	return left + strings.Repeat(" ", max(m.width-lipgloss.Width(left)-lipgloss.Width(position), 0)) + position
}

// tabsView shows the tabs around the active one that fit, with arrows where there are more.
func (m *model) tabsView() string {
	g := m.group()
	tabs := make([]string, len(g.screens))
	for i, s := range g.screens {
		label, style := s.def.title, sTab
		if len(g.screens) > 1 {
			label = fmt.Sprintf("%d %s", i+1, label)
		}
		if i == g.active {
			style = sTabActive
		}
		tabs[i] = style.Render(label)
	}
	const arrow = 2
	first, last := g.active, g.active
	width := lipgloss.Width(tabs[g.active])
	fits := func(i int) bool {
		if i < 0 || i >= len(tabs) {
			return false
		}
		room := m.width - 2*arrow
		if width+lipgloss.Width(tabs[i]) > room {
			return false
		}
		width += lipgloss.Width(tabs[i])
		return true
	}
	for grew := true; grew; {
		grew = false
		if fits(last + 1) {
			last, grew = last+1, true
		}
		if fits(first - 1) {
			first, grew = first-1, true
		}
	}
	line := strings.Join(tabs[first:last+1], "")
	if first > 0 {
		line = sDim.Render("‹ ") + line
	}
	if last < len(tabs)-1 {
		line += sDim.Render(" ›")
	}
	return line
}

func (m *model) bodyView(st *screenState) string {
	if st.err == nil && len(st.shown) > 0 {
		return lipgloss.NewStyle().MaxWidth(m.width).Render(st.table.View())
	}
	return lipgloss.NewStyle().Width(m.width).Render(m.messageView(st))
}

// messageView says why there are no rows.
func (m *model) messageView(st *screenState) string {
	switch {
	case st.err != nil:
		return sErr.Render(errText(st.err)) + "\n\n" + sDim.Render("r to retry")
	case !st.loaded:
		return m.spinner.View() + " Loading…"
	case st.filter != "":
		return sDim.Render("No matches for “" + st.filter + "”.")
	case m.filterLine(st) != "":
		return sDim.Render("Nothing matches these filters.")
	}
	return sDim.Render(cmp.Or(st.def.empty, "Nothing here yet."))
}

// dialogWidth is the width of a dialog's text.
func (m *model) dialogWidth() int { return max(min(70, m.width-4)-4, 4) }

// urlWidth is dialogWidth for a dialog with a URL that is fit wide. The dialog grows for it up to the
// terminal's width. When that isn't enough it also loses its borders at the sides, so that a selection
// of the broken URL contains nothing else.
func (m *model) urlWidth(fit int) (width int, open bool) {
	width = m.dialogWidth()
	switch {
	case fit <= width:
		return width, false
	case fit <= m.width-6: // borders and padding
		return fit, false
	}
	return max(m.width, 1), true
}

// urlLines breaks a URL only where a line is full.
func urlLines(url string, width int) string {
	var lines []string
	for part := range slices.Chunk([]rune(url), width) {
		lines = append(lines, string(part))
	}
	return strings.Join(lines, "\n")
}

// wrapLines breaks text into the lines a dialog shows it on.
func wrapLines(text string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
}

// box centers a dialog in the body. When it doesn't fit, its body scrolls and the foot stays.
func (m *model) box(f frame) string {
	width, open := m.urlWidth(f.fit)
	body, foot := wrapLines(f.body, width), wrapLines(f.foot, width)
	padding := 1
	room := func() int { return m.bodyHeight() - 2 - 2*padding - 1 - len(foot) } // border, padding and a blank line
	if len(body) > room() {
		padding = 0
	}
	if visible := max(room()-1, 1); len(body) > room() {
		scrollKeys := "↑/↓"
		if f.line >= 0 {
			scrollKeys = "pgup/pgdn"
		}
		if f.line > 0 { // keep the cursor in sight; page through a choice that is taller than the dialog
			top, bottom := f.line, f.last-visible+1
			m.scroll = min(max(m.scroll, min(top, bottom)), max(top, bottom))
		} else if f.line == 0 {
			m.scroll = 0
		}
		m.scroll = min(max(m.scroll, 0), len(body)-visible)
		more := sDim.Render(format.Truncate(fmt.Sprintf("%s %d–%d of %d lines", scrollKeys, m.scroll+1, m.scroll+visible, len(body)), width))
		body = append(slices.Clone(body[m.scroll:m.scroll+visible]), more)
	} else {
		m.scroll = 0
	}
	content := strings.Join(slices.Concat(body, []string{""}, foot), "\n")
	box := sDialog.Padding(padding, 2).Width(width + 4)
	if open {
		box = sDialog.Padding(padding, 0).Width(width).BorderLeft(false).BorderRight(false)
	}
	return lipgloss.Place(m.width, m.bodyHeight(), lipgloss.Center, lipgloss.Center, box.Render(content))
}

// keysView is the footer: the keys that do something on the current screen. Those that don't fit are
// only in the help, which always stays reachable from here.
func (m *model) keysView(st *screenState) string {
	var bs []key.Binding
	if st.def.enter != nil {
		bs = append(bs, keys.enter)
	}
	if r, _ := st.selected(); len(r.links) > 0 {
		bs = append(bs, keys.browse, keys.links)
	}
	for _, a := range st.def.actions {
		bs = append(bs, a.binding())
	}
	always := []key.Binding{keys.filter, keys.help, keys.quit}
	if len(m.stack) > 1 {
		always[2] = keys.back
	}
	hint := func(b key.Binding) string { return sKey.Render(shortKey(b)) + " " + sDim.Render(shortHelp(b)) }
	tail := make([]string, len(always))
	for i, b := range always {
		tail[i] = hint(b)
	}
	room := m.width - lipgloss.Width(strings.Join(tail, "  "))
	var parts []string
	for i, b := range bs {
		h := hint(b)
		room -= lipgloss.Width(h) + 2
		more := 0
		if i < len(bs)-1 {
			more = 3
		}
		if room < more {
			parts = append(parts, sDim.Render("…"))
			break
		}
		parts = append(parts, h)
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(strings.Join(append(parts, tail...), "  "))
}
