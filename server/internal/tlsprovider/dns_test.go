package tlsprovider_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider/acmetest"
)

func TestEnsureFirstRegistration(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var created []string
	err := f.p.DNS.Ensure(f.ctx(), "docs", func(project, wildcard bool) error {
		switch {
		case project && !wildcard:
			created = append(created, "project")
		case wildcard && !project:
			created = append(created, "wildcard")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.wantCalls("retrieve",
		"create CNAME docs.example.test example.test",
		"create CNAME *.docs.example.test example.test",
		"retrieve")
	if !slices.Equal(created, []string{"project", "wildcard"}) {
		t.Errorf("announced %v", created)
	}

	// Matching records need no write.
	if err := f.p.DNS.Ensure(f.ctx(), "docs", func(bool, bool) error { return errors.New("nothing to create") }); err != nil {
		t.Fatal(err)
	}
	f.wantCalls("retrieve")
}

func TestEnsureStopsWhenTheCallerObjects(t *testing.T) {
	t.Parallel()
	f := setup(t)
	released := errors.New("released")
	err := f.p.DNS.Ensure(f.ctx(), "docs", func(_, wildcard bool) error {
		if wildcard {
			return released
		}
		return nil
	})
	if !errors.Is(err, released) {
		t.Fatal(err)
	}
	f.wantCalls("retrieve", "create CNAME docs.example.test example.test")
}

func TestEnsureAcceptsEquivalentRecords(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.Porkbun.Add("docs.example.test", "CNAME", "Example.TEST.")
	f.Porkbun.Add("*.docs.example.test", "CNAME", "example.test.")
	f.ensure("docs")
	if w := f.Porkbun.Writes(); len(w) != 0 {
		t.Error(w)
	}
}

func TestEnsureReplacesConflicts(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.Porkbun.Add("docs.example.test", "A", "192.0.2.1")
	f.Porkbun.Add("docs.example.test", "AAAA", "2001:db8::1")
	f.Porkbun.Add("*.docs.example.test", "CNAME", "elsewhere.test")
	f.Porkbun.Add("other.example.test", "A", "192.0.2.2")
	if err := f.p.DNS.Ensure(f.ctx(), "docs", nil); err != nil {
		t.Fatal(err)
	}
	f.wantCalls("retrieve",
		"delete A docs.example.test 192.0.2.1", "delete AAAA docs.example.test 2001:db8::1",
		"create CNAME docs.example.test example.test",
		"delete CNAME *.docs.example.test elsewhere.test",
		"create CNAME *.docs.example.test example.test",
		"retrieve")
	if !slices.Contains(f.Porkbun.Records(), "A other.example.test 192.0.2.2") {
		t.Error("another project's record is gone")
	}
}

func TestConflicts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, kind, content string
		repairable          bool
	}{
		{"docs.example.test", "A", "192.0.2.1", true},
		{"docs.example.test", "CNAME", "example.test.evil.test", true},
		{"docs.example.test", "CNAME", "notexample.test", true},
		{"*.docs.example.test", "AAAA", "2001:db8::1", true},
		{"docs.example.test", "MX", "mail.example.test", false},
		{"docs.example.test", "TXT", "v=spf1 -all", false},
		{"docs.example.test", "HTTPS", "1 . alpn=h2", false},
		{"docs.example.test", "NS", "ns.elsewhere.test", false},
		{"*.docs.example.test", "TYPE65534", "x", false},
		{"_acme-challenge.docs.example.test", "CNAME", "acme.elsewhere.test", false},
		{"_acme-challenge.docs.example.test", "NS", "ns.elsewhere.test", false},
	} {
		t.Run(tc.kind+" "+tc.name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.Porkbun.Add(tc.name, tc.kind, tc.content)
			before := f.Porkbun.Records()
			err := f.p.DNS.Check(f.ctx(), "docs")
			var conflict *tlsprovider.ConflictError
			if !errors.As(err, &conflict) {
				t.Fatalf("Check: %v", err)
			}
			if !strings.Contains(err.Error(), tc.kind+" at "+tc.name) {
				t.Errorf("the message doesn't name the record: %v", err)
			}
			f.wantCalls("retrieve")
			if tc.repairable {
				return
			}
			// Only the operator can resolve these. Nothing changes, not even the project's other name.
			for what, op := range map[string]func() error{
				"Ensure":           func() error { return f.p.DNS.Ensure(f.ctx(), "docs", nil) },
				"RepairProduction": func() error { return f.p.DNS.RepairProduction(f.ctx(), "docs") },
			} {
				if err := op(); !errors.As(err, &conflict) {
					t.Errorf("%s: %v", what, err)
				}
			}
			if w := f.Porkbun.Writes(); len(w) != 0 || !slices.Equal(before, f.Porkbun.Records()) {
				t.Errorf("writes: %v", w)
			}
		})
	}
}

func TestNoConflict(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.Porkbun.Add("notdocs.example.test", "A", "192.0.2.1")
	f.Porkbun.Add("docs.example.test.example.test", "A", "192.0.2.1")
	f.Porkbun.Add("a.b.docs.example.test", "A", "192.0.2.1")
	f.Porkbun.Add("_acme-challenge.docs.example.test", "TXT", "leftover")
	if err := f.p.DNS.Check(f.ctx(), "docs"); err != nil {
		t.Error(err)
	}
}

func TestInvalidLabels(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, label := range []string{"", "*", "a.b", "_acme-challenge", "..", "docs.", "Docs", "docs/../x"} {
		for what, err := range map[string]error{
			"Check": f.p.DNS.Check(f.ctx(), label), "Ensure": f.p.DNS.Ensure(f.ctx(), label, nil),
			"RepairProduction": f.p.DNS.RepairProduction(f.ctx(), label), "Remove": f.p.DNS.Remove(f.ctx(), label, true, true, nil),
		} {
			if err == nil {
				t.Errorf("%s accepts %q", what, label)
			}
		}
	}
	if w := f.Porkbun.Writes(); len(w) != 0 {
		t.Error(w)
	}
}

// Every request can fail before or after it took effect. The next call finishes the work.
func TestEnsureResumes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		operation string
		faults    []acmetest.Fault
		resumed   []string
	}{
		{
			"the first creation is applied without an answer", acmetest.Create,
			[]acmetest.Fault{acmetest.Drop},
			[]string{"delete A *.docs.example.test 192.0.2.1", "create CNAME *.docs.example.test example.test"},
		},
		{
			"the second creation is refused", acmetest.Create,
			[]acmetest.Fault{0, acmetest.Refuse},
			[]string{"create CNAME *.docs.example.test example.test"},
		},
		{
			"the deletion is applied without an answer", acmetest.Delete,
			[]acmetest.Fault{acmetest.Drop},
			[]string{"create CNAME *.docs.example.test example.test"},
		},
		{
			"the deletion is refused", acmetest.Delete,
			[]acmetest.Fault{acmetest.Refuse},
			[]string{"delete A *.docs.example.test 192.0.2.1", "create CNAME *.docs.example.test example.test"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.Porkbun.Add("*.docs.example.test", "A", "192.0.2.1")
			f.Porkbun.Fail(tc.operation, tc.faults...)
			if err := f.p.DNS.Ensure(f.ctx(), "docs", nil); err == nil {
				t.Fatal("the failure isn't reported")
			}
			f.calls()
			if err := f.p.DNS.Ensure(f.ctx(), "docs", nil); err != nil {
				t.Fatal(err)
			}
			f.wantCalls(append(append([]string{"retrieve"}, tc.resumed...), "retrieve")...)
		})
	}
}

func TestRefusalWithStatus200(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.Porkbun.Fail(acmetest.Retrieve, acmetest.Refuse)
	err := f.p.DNS.Check(f.ctx(), "docs")
	var conflict *tlsprovider.ConflictError
	if err == nil || errors.As(err, &conflict) {
		t.Fatalf("got %v", err)
	}
	// The fake echoes the credentials.
	if !strings.Contains(err.Error(), "Something went wrong for [redacted]") || strings.Contains(err.Error(), acmetest.SecretAPIKey) {
		t.Error(err)
	}
}

func TestRateLimitedAPI(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.Porkbun.Fail(acmetest.Retrieve, acmetest.Limit)
	at, ok := tlsprovider.RetryAt(f.p.DNS.Check(f.ctx(), "docs"))
	if wait := time.Until(at); !ok || wait < 110*time.Second || wait > 120*time.Second {
		t.Errorf("retry in %v, %t", wait, ok)
	}
}

func TestHungAPI(t *testing.T) {
	t.Parallel()
	f := setup(t)
	tlsprovider.SetPorkbunTimeout(f.p, 300*time.Millisecond)
	f.Porkbun.Fail(acmetest.Create, acmetest.Hang)
	hung := make(chan error, 1)
	go func() { hung <- f.p.DNS.Ensure(f.ctx(), "docs", nil) }()
	eventually(t, "the request hangs", func() bool { return len(f.Porkbun.Writes()) == 1 })

	// Other projects go on meanwhile, and the same one waits no longer than its context.
	start := time.Now()
	if err := f.p.DNS.Ensure(f.ctx(), "blog", nil); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx(), 20*time.Millisecond)
	defer cancel()
	if err := f.p.DNS.Ensure(ctx, "docs", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if err := <-hung; !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	if err := f.p.DNS.Ensure(f.ctx(), "docs", nil); err != nil {
		t.Errorf("after the hung request: %v", err)
	}
}

func TestRepairProduction(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		records [][3]string
		want    []string
	}{
		"nothing to do":    {nil, nil},
		"healthy previews": {[][3]string{{"docs.example.test", "CNAME", zone}, {"*.docs.example.test", "CNAME", zone}}, nil},
		"misdirected":      {[][3]string{{"docs.example.test", "A", "192.0.2.1"}}, []string{"delete A docs.example.test 192.0.2.1"}},
		"a wildcard hides the operator's": {
			[][3]string{{"*.docs.example.test", "CNAME", zone}}, []string{"delete CNAME *.docs.example.test example.test"},
		},
		"a challenge hides the operator's": {
			[][3]string{{"_acme-challenge.docs.example.test", "TXT", "x"}}, []string{"deleteByNameType TXT _acme-challenge.docs.example.test"},
		},
		"misdirected wildcard below a good name": {
			[][3]string{{"docs.example.test", "CNAME", zone}, {"*.docs.example.test", "A", "192.0.2.1"}},
			[]string{"delete A *.docs.example.test 192.0.2.1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			for _, r := range tc.records {
				f.Porkbun.Add(r[0], r[1], r[2])
			}
			z, err := f.p.DNS.Zone(f.ctx())
			if err != nil {
				t.Fatal(err)
			}
			if z.Routed("docs", false) != (len(tc.want) == 0) {
				t.Errorf("Routed = %t", z.Routed("docs", false))
			}
			f.calls()
			if err := f.p.DNS.RepairProduction(f.ctx(), "docs"); err != nil {
				t.Fatal(err)
			}
			f.wantCalls(append([]string{"retrieve"}, tc.want...)...)
			if z, err = f.p.DNS.Zone(f.ctx()); err != nil || !z.Routed("docs", false) {
				t.Errorf("not routed after the repair: %v", err)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.ensure("blog")
	f.Porkbun.Add("_acme-challenge.docs.example.test", "TXT", "leftover")
	guarded := 0
	guard := func(context.Context) error { guarded++; return nil }
	if err := f.p.DNS.Remove(f.ctx(), "docs", true, true, guard); err != nil {
		t.Fatal(err)
	}
	f.wantCalls("retrieve",
		"deleteByNameType TXT _acme-challenge.docs.example.test",
		"delete CNAME *.docs.example.test example.test",
		"delete CNAME docs.example.test example.test")
	if guarded != 3 {
		t.Errorf("guard called %d times", guarded)
	}
	if z, err := f.p.DNS.Zone(f.ctx()); err != nil || !z.Routed("blog", true) {
		t.Errorf("the other project is affected: %v", err)
	}

	// Only records the server created go, and only those to the base.
	f.Porkbun.Add("docs.example.test", "A", "192.0.2.1")
	f.Porkbun.Add("*.docs.example.test", "CNAME", "elsewhere.test")
	f.calls()
	if err := f.p.DNS.Remove(f.ctx(), "docs", true, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.p.DNS.Remove(f.ctx(), "blog", false, true, nil); err != nil {
		t.Fatal(err)
	}
	f.wantCalls("retrieve", "retrieve", "delete CNAME *.blog.example.test example.test")

	taken := errors.New("taken")
	if err := f.p.DNS.Remove(f.ctx(), "blog", true, true, func(context.Context) error { return taken }); !errors.Is(err, taken) {
		t.Error(err)
	}
	f.wantCalls("retrieve")
}

func TestZoneRouted(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("both")
	f.Porkbun.Add("half.example.test", "CNAME", zone)
	f.Porkbun.Add("wrong.example.test", "CNAME", "elsewhere.test")
	z, err := f.p.DNS.Zone(f.ctx())
	if err != nil {
		t.Fatal(err)
	}
	for label, want := range map[string][2]bool{ // production, preview
		"both": {true, true}, "half": {true, false}, "none": {true, false}, "wrong": {false, false}, "not.a.label": {false, false},
	} {
		if got := [2]bool{z.Routed(label, false), z.Routed(label, true)}; got != want {
			t.Errorf("%s: %v, want %v", label, got, want)
		}
	}
}
