package acmetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Operations of the DNS API.
const (
	Retrieve  = "retrieve"
	Create    = "create"
	Delete    = "delete"
	DeleteTXT = "deleteByNameType"
)

// Fault is how the fake API mistreats a request.
type Fault int

const (
	// Refuse answers with HTTP 200 and an error status, without doing anything.
	Refuse Fault = iota + 1
	// Hang never answers and does nothing.
	Hang
	// Drop carries out the request, then closes the connection without an answer.
	Drop
	// Limit answers with HTTP 429 and Retry-After: 120.
	Limit
)

// Porkbun is a fake of the DNS part of Porkbun's API for one zone.
type Porkbun struct {
	URL string

	zone string

	mu      sync.Mutex
	records []record
	nextID  int
	calls   []string
	faults  map[string][]Fault
	onCall  func(call string)
}

type record struct {
	id                  int
	name, kind, content string
	changed             time.Time
	deleted             bool // kept for nameservers that lag behind
}

func newPorkbun(t testing.TB, zone string) *Porkbun {
	p := &Porkbun{zone: zone, nextID: 1001, faults: map[string][]Fault{}}
	s := httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(s.Close)
	p.URL = s.URL
	return p
}

// Add creates a record like the operator would: without a check and without recording a call. Name
// is absolute. The record is visible on all nameservers at once.
func (p *Porkbun) Add(name, kind, content string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.add(name, kind, content, time.Time{})
}

func (p *Porkbun) add(name, kind, content string, changed time.Time) int {
	p.nextID++
	p.records = append(p.records, record{id: p.nextID, name: name, kind: kind, content: content, changed: changed})
	return p.nextID
}

// Records lists the zone as "TYPE name content", sorted.
func (p *Porkbun) Records() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, r := range p.records {
		if !r.deleted {
			out = append(out, r.kind+" "+r.name+" "+r.content)
		}
	}
	slices.Sort(out)
	return out
}

// Calls returns the requests received so far: "retrieve", "create TYPE name content",
// "delete TYPE name content" and "deleteByNameType TYPE name". Refused requests are included.
func (p *Porkbun) Calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// Writes returns the calls that change the zone.
func (p *Porkbun) Writes() []string {
	return slices.DeleteFunc(p.Calls(), func(c string) bool { return c == Retrieve })
}

// Reset forgets the recorded calls.
func (p *Porkbun) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = nil
}

// Fail mistreats the next requests of an operation, one fault each. A zero fault lets one through.
func (p *Porkbun) Fail(operation string, faults ...Fault) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.faults[operation] = append(p.faults[operation], faults...)
}

// OnCall registers a function that is called with each request before it is carried out.
func (p *Porkbun) OnCall(f func(call string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onCall = f
}

// visible returns the records a nameserver that lags behind serves.
func (p *Porkbun) visible(lag time.Duration) []record {
	p.mu.Lock()
	defer p.mu.Unlock()
	since := time.Now().Add(-lag)
	var out []record
	for _, r := range p.records {
		if r.changed.After(since) == r.deleted {
			out = append(out, r)
		}
	}
	return out
}

func (p *Porkbun) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		APIKey, SecretAPIKey string
		Name, Type, Content  string
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		refuse(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if req.APIKey != APIKey || req.SecretAPIKey != SecretAPIKey {
		refuse(w, http.StatusForbidden, "INVALID_API_KEYS", "Invalid API key: "+req.APIKey+" "+req.SecretAPIKey)
		return
	}
	path := strings.Split(strings.TrimPrefix(r.URL.Path, "/dns/"), "/")
	if len(path) < 2 || path[1] != p.zone {
		refuse(w, http.StatusBadRequest, "INVALID_DOMAIN", "Invalid domain.")
		return
	}
	operation, args := path[0], path[2:]

	p.mu.Lock()
	call, apply := p.plan(operation, args, req.Name, req.Type, req.Content)
	p.calls = append(p.calls, call)
	var fault Fault
	if f := p.faults[operation]; len(f) > 0 {
		fault, p.faults[operation] = f[0], f[1:]
	}
	onCall := p.onCall
	p.mu.Unlock()
	if onCall != nil {
		onCall(call)
	}

	switch fault {
	case Hang:
		<-r.Context().Done()
		return
	case Refuse:
		answer(w, http.StatusOK, map[string]any{"status": "ERROR", "message": "Something went wrong for " + req.SecretAPIKey})
		return
	case Limit:
		w.Header().Set("Retry-After", "120")
		refuse(w, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED", "Too many requests.")
		return
	}
	p.mu.Lock()
	status, body := apply()
	p.mu.Unlock()
	if fault == Drop {
		panic(http.ErrAbortHandler)
	}
	answer(w, status, body)
}

// plan describes a request and returns the function that carries it out. Both need the lock.
func (p *Porkbun) plan(operation string, args []string, sub, kind, content string) (call string, apply func() (int, map[string]any)) {
	ok := map[string]any{"status": "SUCCESS"}
	failed := func(code, message string) (int, map[string]any) {
		return http.StatusBadRequest, map[string]any{"status": "ERROR", "code": code, "message": message}
	}
	switch {
	case operation == Retrieve && len(args) == 0:
		return Retrieve, func() (int, map[string]any) {
			list := []map[string]any{}
			for _, r := range p.records {
				if !r.deleted {
					list = append(list, map[string]any{
						"id": strconv.Itoa(r.id), "name": r.name, "type": r.kind, "content": r.content, "ttl": "600", "prio": "0", "notes": nil,
					})
				}
			}
			return http.StatusOK, map[string]any{"status": "SUCCESS", "cloudflare": "enabled", "records": list}
		}
	case operation == Create && len(args) == 0:
		name := p.absolute(sub)
		return fmt.Sprintf("create %s %s %s", kind, name, content), func() (int, map[string]any) {
			for _, r := range p.records {
				switch {
				case r.deleted || r.name != name:
				case r.kind == kind && r.content == content:
					return failed("DUPLICATE_RECORD", "A record with the same name, type, and content already exists.")
				case r.kind == "CNAME" || kind == "CNAME":
					return failed("CONFLICTING_RECORD", "A CNAME can't coexist with other records.")
				}
			}
			return http.StatusOK, map[string]any{"status": "SUCCESS", "id": p.add(name, kind, content, time.Now())}
		}
	case operation == Delete && len(args) == 1:
		for i, r := range p.records {
			if strconv.Itoa(r.id) == args[0] && !r.deleted {
				return fmt.Sprintf("delete %s %s %s", r.kind, r.name, r.content), func() (int, map[string]any) {
					p.remove(i)
					return http.StatusOK, ok
				}
			}
		}
		return "delete unknown " + args[0], func() (int, map[string]any) { return failed("INVALID_RECORD_ID", "Invalid record ID.") }
	case operation == DeleteTXT && (len(args) == 1 || len(args) == 2):
		name := p.absolute(strings.Join(args[1:], ""))
		return fmt.Sprintf("deleteByNameType %s %s", args[0], name), func() (int, map[string]any) {
			for i, r := range p.records {
				if r.name == name && r.kind == args[0] && !r.deleted {
					p.remove(i)
				}
			}
			return http.StatusOK, ok
		}
	}
	return "unknown " + operation, func() (int, map[string]any) { return failed("INVALID_ENDPOINT", "No such endpoint.") }
}

func (p *Porkbun) remove(i int) {
	p.records[i].deleted, p.records[i].changed = true, time.Now()
}

func (p *Porkbun) absolute(sub string) string {
	if sub == "" {
		return p.zone
	}
	return sub + "." + p.zone
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	answer(w, status, map[string]any{"status": "ERROR", "code": code, "message": message})
}

func answer(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
