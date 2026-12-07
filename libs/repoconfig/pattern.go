package repoconfig

import (
	"fmt"
	"strings"
)

// Pattern is a path pattern from the repo config: literal segments, ":name" segments
// that match exactly one segment, and an optional trailing "*" captured as "splat".
type Pattern struct {
	segments []string
	splat    bool
}

// ParsePattern parses a pattern such as "/blog/:year/*".
func ParsePattern(s string) (Pattern, error) {
	if !strings.HasPrefix(s, "/") {
		return Pattern{}, fmt.Errorf("pattern %q must start with /", s)
	}
	var p Pattern
	body := strings.TrimPrefix(s, "/")
	if body == "" {
		return p, nil
	}
	parts := strings.Split(body, "/")
	for i, seg := range parts {
		if seg == "*" {
			if i != len(parts)-1 {
				return Pattern{}, fmt.Errorf("pattern %q: * is only allowed at the end", s)
			}
			p.splat = true
			break
		}
		if strings.Contains(seg, "*") {
			return Pattern{}, fmt.Errorf("pattern %q: * must be a whole segment at the end", s)
		}
		if seg == "" && i == len(parts)-1 {
			break // trailing slash
		}
		if seg == ":" {
			return Pattern{}, fmt.Errorf("pattern %q: empty parameter name", s)
		}
		p.segments = append(p.segments, seg)
	}
	return p, nil
}

// MustPattern parses a pattern that is known to be valid.
func MustPattern(s string) Pattern {
	p, err := ParsePattern(s)
	if err != nil {
		panic(err)
	}
	return p
}

// Match matches a URL path. It returns captured params ("splat" for *) and whether it matched.
// Trailing slashes are ignored for non-splat patterns.
func (p Pattern) Match(urlPath string) (map[string]string, bool) {
	body := strings.TrimPrefix(urlPath, "/")
	var parts []string
	if body != "" {
		parts = strings.Split(body, "/")
	}
	if !p.splat && len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if len(parts) < len(p.segments) || (!p.splat && len(parts) != len(p.segments)) {
		return nil, false
	}
	params := map[string]string{}
	for i, seg := range p.segments {
		if strings.HasPrefix(seg, ":") {
			if parts[i] == "" {
				return nil, false
			}
			params[seg[1:]] = parts[i]
			continue
		}
		if seg != parts[i] {
			return nil, false
		}
	}
	if p.splat {
		params["splat"] = strings.Join(parts[len(p.segments):], "/")
	}
	return params, true
}

// Expand substitutes ":name" and ":splat" placeholders in a redirect target.
func Expand(to string, params map[string]string) string {
	if len(params) == 0 {
		return to
	}
	var b strings.Builder
	for i := 0; i < len(to); i++ {
		if to[i] != ':' {
			b.WriteByte(to[i])
			continue
		}
		j := i + 1
		for j < len(to) && (isAlnum(to[j]) || to[j] == '_') {
			j++
		}
		name := to[i+1 : j]
		if v, ok := params[name]; ok && name != "" {
			b.WriteString(v)
			i = j - 1
			continue
		}
		b.WriteByte(':')
	}
	return b.String()
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
