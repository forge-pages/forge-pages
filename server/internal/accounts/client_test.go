package accounts

import (
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestClientName(t *testing.T) {
	const (
		mac     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) "
		android = "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) "
		iphone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) "
	)
	for _, tc := range []struct{ kind, agent, want string }{
		{ClientBrowser, mac + "Chrome/143.0.0.0 Safari/537.36", "Chrome 143 on desktop"},
		{ClientBrowser, mac + "HeadlessChrome/143.0.0.0 Safari/537.36", "Chrome 143 on desktop"},
		{ClientBrowser, android + "Chrome/143.0.0.0 Mobile Safari/537.36", "Chrome 143 on mobile"},
		{ClientBrowser, android + "Chrome/143.0.0.0 Safari/537.36", "Chrome 143 on mobile"}, // a tablet
		{ClientBrowser, iphone + "CriOS/143.0.7499.38 Mobile/15E148 Safari/604.1", "Chrome 143 on mobile"},
		{ClientBrowser, mac + "Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0", "Edge 143 on desktop"},
		{ClientBrowser, android + "Chrome/143.0.0.0 Mobile Safari/537.36 EdgA/143.0.0.0", "Edge 143 on mobile"},
		{ClientBrowser, mac + "Chrome/142.0.0.0 Safari/537.36 OPR/126.0.0.0", "Opera 126 on desktop"},
		{ClientBrowser, android + "SamsungBrowser/29.0 Chrome/136.0.0.0 Mobile Safari/537.36", "Samsung Internet 29 on mobile"},
		{ClientBrowser, "Mozilla/5.0 (X11; Linux x86_64; rv:146.0) Gecko/20100101 Firefox/146.0", "Firefox 146 on desktop"},
		{ClientBrowser, iphone + "FxiOS/146.0 Mobile/15E148 Safari/605.1.15", "Firefox 146 on mobile"},
		{ClientBrowser, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.1 Safari/605.1.15", "Safari 26.1 on desktop"},
		{ClientBrowser, iphone + "Version/26.1 Mobile/15E148 Safari/604.1", "Safari 26.1 on mobile"},
		{ClientBrowser, "curl/8.7.1", ""},
		{ClientBrowser, "", ""},
		{ClientCLI, "forge-pages/0.6.0", "forge-pages CLI v0.6.0"},
		{ClientCLI, "forge-pages/v0.5.0-69-gb49b84f-dirty", "forge-pages CLI v0.5.0-69-gb49b84f-dirty"},
		{ClientCLI, "forge-pages/dev", "forge-pages CLI dev"},
		{ClientCLI, "forge-pages/<script>", ""},
		{ClientCLI, "forge-pages/" + strings.Repeat("1", 65), ""},
		{ClientCLI, "curl/8.7.1", ""},
	} {
		if got := clientName(tc.kind, tc.agent); got != tc.want {
			t.Errorf("clientName(%q, %q) = %q, want %q", tc.kind, tc.agent, got, tc.want)
		}
	}
	// Sessions from before names were recorded.
	if got := ClientName(db.Session{Client: ClientCLI}); got != "forge-pages CLI" {
		t.Errorf("unnamed CLI session = %q", got)
	}
	if got := ClientName(db.Session{Client: ClientBrowser}); got != "Browser" {
		t.Errorf("unnamed browser session = %q", got)
	}
}
