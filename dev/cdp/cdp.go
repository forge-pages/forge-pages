// Package cdp drives a headless Chrome or Chromium over the DevTools protocol for browser tests of
// the viewer UI. It has no dependencies beyond the standard library and only what those tests need:
// navigation, evaluating JavaScript, waiting for conditions, and collecting page errors (exceptions,
// console errors, CSP violations).
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Find returns the Chrome or Chromium executable: $FORGE_PAGES_CHROME, a known install location, or
// one on PATH.
func Find() (string, bool) {
	if p := os.Getenv("FORGE_PAGES_CHROME"); p != "" {
		return p, true
	}
	for _, p := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, true
		}
	}
	return "", false
}

// Browser is one headless browser with a single page.
type Browser struct {
	cmd  *exec.Cmd
	dir  string
	ws   *wsConn
	next int

	mu       sync.Mutex
	pending  map[int]chan response
	problems []string
	closed   chan struct{}
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Options configure Launch.
type Options struct {
	// HostRules map host names to addresses, e.g. "docs.example.org" → "127.0.0.1" (Chrome's
	// --host-resolver-rules). Hosts under .localhost resolve to loopback without a rule.
	HostRules map[string]string
}

// Launch starts a headless browser with a fresh profile. Cancelling ctx stops it, like Close.
func Launch(ctx context.Context, path string, o Options) (*Browser, error) {
	dir, err := os.MkdirTemp("", "forge-pages-cdp-")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + dir,
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking",
		"--disable-component-update", "--disable-sync", "--disable-extensions", "--disable-gpu",
		"--password-store=basic", "--use-mock-keychain", "--window-size=1024,768",
		// Test servers speak plain HTTP: no automatic upgrade attempts to HTTPS.
		"--disable-features=HttpsUpgrades,HttpsFirstBalancedModeAutoEnable", "about:blank",
	}
	if len(o.HostRules) > 0 {
		var rules []string
		for host, addr := range o.HostRules {
			rules = append(rules, "MAP "+host+" "+addr)
		}
		args = append(args, "--host-resolver-rules="+strings.Join(rules, ", "))
	}
	if os.Geteuid() == 0 {
		args = append(args, "--no-sandbox") // Chrome refuses to sandbox as root (CI containers)
	}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // the test's own browser
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	b := &Browser{cmd: cmd, dir: dir, pending: map[int]chan response{}, closed: make(chan struct{})}
	if err := b.connect(ctx); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *Browser) connect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list := func(port string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/json/list", nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(out)
	}
	var port string
	for port == "" {
		raw, err := os.ReadFile(filepath.Join(b.dir, "DevToolsActivePort"))
		if err == nil {
			if lines := strings.Split(string(raw), "\n"); len(lines) >= 2 {
				port = strings.TrimSpace(lines[0])
			}
		}
		if port == "" {
			select {
			case <-ctx.Done():
				return errors.New("cdp: the browser did not start")
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	var targets []struct {
		Type string `json:"type"`
		URL  string `json:"webSocketDebuggerUrl"`
	}
	for {
		err := list(port, &targets)
		for _, t := range targets {
			if t.Type == "page" {
				ws, err := dialWS(ctx, t.URL)
				if err != nil {
					return err
				}
				b.ws = ws
				go b.read()
				for _, domain := range []string{"Runtime.enable", "Log.enable", "Page.enable"} {
					if err := b.Call(domain, nil, nil); err != nil {
						return err
					}
				}
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("cdp: no page target: %w", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (b *Browser) read() {
	defer close(b.closed)
	for {
		raw, err := b.ws.ReadMessage()
		if err != nil {
			return
		}
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			response
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.ID != 0 {
			b.mu.Lock()
			ch := b.pending[m.ID]
			delete(b.pending, m.ID)
			b.mu.Unlock()
			if ch != nil {
				ch <- m.response
			}
			continue
		}
		if p := problem(m.Method, m.Params); p != "" {
			b.mu.Lock()
			b.problems = append(b.problems, p)
			b.mu.Unlock()
		}
	}
}

// problem describes an event that means the page misbehaved: an uncaught exception, a console error
// or warning, or an error logged by the browser (CSP and SRI violations among them). Failed network
// requests are expected (protected sites answer 401) and are not problems.
func problem(method string, params json.RawMessage) string {
	switch method {
	case "Runtime.exceptionThrown":
		var p struct {
			Details struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		_ = json.Unmarshal(params, &p)
		return "exception: " + p.Details.Text + " " + p.Details.Exception.Description
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Type != "error" && p.Type != "warning" {
			return ""
		}
		var parts []string
		for _, a := range p.Args {
			if a.Value != nil {
				parts = append(parts, fmt.Sprint(a.Value))
			} else {
				parts = append(parts, a.Description)
			}
		}
		return "console." + p.Type + ": " + strings.Join(parts, " ")
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Source string `json:"source"`
				Level  string `json:"level"`
				Text   string `json:"text"`
				URL    string `json:"url"`
			} `json:"entry"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Entry.Level != "error" || p.Entry.Source == "network" {
			return ""
		}
		return "log (" + p.Entry.Source + "): " + p.Entry.Text + " " + p.Entry.URL
	}
	return ""
}

// Call sends a DevTools command and decodes its result into out (when non-nil).
func (b *Browser) Call(method string, params, out any) error {
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan response, 1)
	b.pending[id] = ch
	b.mu.Unlock()
	if params == nil {
		params = struct{}{}
	}
	msg, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err := b.ws.WriteText(msg); err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("cdp: %s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-b.closed:
		return errors.New("cdp: the browser went away")
	case <-time.After(30 * time.Second):
		return fmt.Errorf("cdp: %s timed out", method)
	}
}

// Navigate opens a URL like the address bar. It returns once the navigation started; use WaitFor
// for what the page should show.
func (b *Browser) Navigate(rawURL string) error {
	var r struct {
		ErrorText string `json:"errorText"`
	}
	if err := b.Call("Page.navigate", map[string]string{"url": rawURL}, &r); err != nil {
		return err
	}
	if r.ErrorText != "" {
		return fmt.Errorf("cdp: navigating to %s: %s", rawURL, r.ErrorText)
	}
	return nil
}

// Eval evaluates a JavaScript expression in the page (awaiting promises) and decodes its value.
func (b *Browser) Eval(expr string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := b.Call("Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true}, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		return fmt.Errorf("cdp: %s: %s %s", expr, r.Exception.Text, r.Exception.Exception.Description)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// WaitFor polls a JavaScript condition until it is true. Evaluation errors while a page loads count
// as false.
func (b *Browser) WaitFor(expr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		var ok bool
		if last = b.Eval("!!("+expr+")", &ok); last == nil && ok {
			return nil
		}
		if time.Now().After(deadline) {
			if last != nil {
				return fmt.Errorf("cdp: waiting for %s: %w", expr, last)
			}
			return fmt.Errorf("cdp: timed out waiting for %s", expr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Problems returns the page errors seen so far and forgets them.
func (b *Browser) Problems() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.problems
	b.problems = nil
	return p
}

// Close stops the browser and removes its profile.
func (b *Browser) Close() {
	if b.ws != nil {
		_ = b.ws.Close()
	}
	if b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_, _ = b.cmd.Process.Wait()
	}
	_ = os.RemoveAll(b.dir)
}

// Quote returns s as a JavaScript string literal.
func Quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
