package api

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type schema struct {
	Ref        string             `yaml:"$ref"`
	Type       string             `yaml:"type"`
	About      string             `yaml:"description"`
	Format     string             `yaml:"format"`
	Enum       []string           `yaml:"enum"`
	Properties map[string]*schema `yaml:"properties"`
	Required   []string           `yaml:"required"`
	Items      *schema            `yaml:"items"`
	AllOf      []*schema          `yaml:"allOf"`
	Example    any                `yaml:"example"`
}

type contractFile struct {
	Paths map[string]map[string]struct {
		ID        string `yaml:"operationId"`
		Responses map[string]struct {
			Content map[string]struct {
				Schema *schema `yaml:"schema"`
			} `yaml:"content"`
		} `yaml:"responses"`
	} `yaml:"paths"`
	Components struct {
		Schemas map[string]*schema `yaml:"schemas"`
	} `yaml:"components"`
}

func readContract(t *testing.T) contractFile {
	t.Helper()
	b, err := os.ReadFile("../../../openapi/forge-pages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var c contractFile
	if err := yaml.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// flat resolves a reference and merges allOf into one object schema.
func (c contractFile) flat(s *schema) *schema {
	if s.Ref != "" {
		return c.flat(c.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")])
	}
	if len(s.AllOf) == 0 {
		return s
	}
	out := &schema{Type: "object", Properties: map[string]*schema{}, Example: s.Example}
	for _, part := range s.AllOf {
		part = c.flat(part)
		maps.Copy(out.Properties, part.Properties)
		out.Required = append(out.Required, part.Required...)
	}
	return out
}

// check compares an example with its schema and returns what doesn't match.
func (c contractFile) check(at string, s *schema, v any) []string {
	s = c.flat(s)
	wrong := func() []string { return []string{fmt.Sprintf("%s: %v (%T) isn't a valid %s", at, v, v, s.Type)} }
	var out []string
	switch s.Type {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return wrong()
		}
		for _, k := range s.Required {
			if _, ok := m[k]; !ok {
				out = append(out, at+": misses "+k)
			}
		}
		for k, x := range m {
			if s.Properties[k] == nil {
				out = append(out, at+": has unknown "+k)
				continue
			}
			out = append(out, c.check(at+"."+k, s.Properties[k], x)...)
		}
	case "array":
		l, ok := v.([]any)
		if !ok {
			return wrong()
		}
		for i, x := range l {
			out = append(out, c.check(fmt.Sprintf("%s[%d]", at, i), s.Items, x)...)
		}
	case "integer":
		if _, ok := v.(int); !ok {
			return wrong()
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return wrong()
		}
	default:
		x, ok := v.(string)
		if !ok || (len(s.Enum) > 0 && !slices.Contains(s.Enum, x)) {
			return wrong()
		}
		if _, err := time.Parse(time.RFC3339, x); err != nil && s.Format == "date-time" {
			return wrong()
		}
	}
	return out
}

// Every JSON response shows an example that a client could really get.
func TestContractExamples(t *testing.T) {
	c := readContract(t)
	for path, methods := range c.Paths {
		for method, op := range methods {
			for status, r := range op.Responses {
				for media, body := range r.Content {
					if !strings.Contains(media, "json") {
						continue
					}
					s := c.flat(body.Schema)
					if s.Type == "array" {
						s = c.flat(s.Items)
					}
					if s.Example == nil && len(s.Properties) > 0 {
						t.Errorf("%s %s %s has no example", method, path, status)
					}
				}
			}
		}
	}
	for name, s := range c.Components.Schemas {
		if s.Example == nil {
			continue
		}
		for _, problem := range c.check(name, s, s.Example) {
			t.Error(problem)
		}
	}
}

// The contract lists every error code of the server with its statuses, and no others.
func TestContractErrorCodes(t *testing.T) {
	listed := readContract(t).Components.Schemas["ErrorCode"]
	source := serverErrorCodes(t)
	if want := slices.Sorted(maps.Keys(source)); !slices.Equal(listed.Enum, want) {
		for _, code := range want {
			if !slices.Contains(listed.Enum, code) {
				t.Errorf("ErrorCode misses %s", code)
			}
		}
		for _, code := range listed.Enum {
			if source[code] == nil {
				t.Errorf("ErrorCode lists %s, which the server doesn't use", code)
			}
		}
		if !t.Failed() {
			t.Error("sort the codes of ErrorCode")
		}
	}
	statuses := map[string]int{
		"BadRequest": 400, "Unauthorized": 401, "Forbidden": 403, "NotFound": 404, "Conflict": 409, "TooLarge": 413,
		"TooManyRequests": 429, "BadGateway": 502, "Unavailable": 503, "GatewayTimeout": 504, "extractErr": 400, "limitErr": 413,
	}
	described := map[string]bool{}
	for line := range strings.Lines(listed.About) {
		status, codes, _ := strings.Cut(strings.TrimPrefix(line, "- "), ": ")
		for code := range strings.SplitSeq(strings.TrimSpace(codes), ", ") {
			described[status+" "+strings.Trim(code, "`")] = true
		}
	}
	for code, kinds := range source {
		for _, kind := range kinds {
			if status := statuses[kind]; status != 0 && !described[fmt.Sprintf("%d %s", status, code)] {
				t.Errorf("the description of ErrorCode misses %s for status %d", code, status)
			}
		}
	}
}
