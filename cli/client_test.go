package cli

import "testing"

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"pages.example.com":         "https://pages.example.com",
		"pages.example.com/":        "https://pages.example.com",
		"localhost:8080":            "http://localhost:8080",
		"localhost":                 "http://localhost",
		"pages.localhost:8080":      "http://pages.localhost:8080",
		"127.0.0.1:8080":            "http://127.0.0.1:8080",
		"[::1]:8080":                "http://[::1]:8080",
		"https://localhost:8443":    "https://localhost:8443",
		"http://pages.example.com":  "http://pages.example.com",
		"localhost.example.com:443": "https://localhost.example.com:443",
	} {
		got, err := normalizeServer(in)
		if err != nil || got != want {
			t.Errorf("normalizeServer(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
