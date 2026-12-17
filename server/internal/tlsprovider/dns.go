package tlsprovider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// DNS manages the records of projects. It is the only code that changes the zone, and it can write
// to three names per project and no others:
//
//	<label>.<base>                  one CNAME to the base
//	*.<label>.<base>                one CNAME to the base
//	_acme-challenge.<label>.<base>  TXT records, also at _acme-challenge.<base>
//
// Operations on a project's routing records are serialized per project, and those on a challenge
// name per challenge.
type DNS struct {
	api   *porkbun
	base  string
	locks keyedMutex // by project name or challenge name; they can't collide
}

const challengeLabel = "_acme-challenge."

// projectNames are the names a project owns.
type projectNames struct{ project, wildcard, challenge string }

func (d *DNS) names(label string) (projectNames, error) {
	if !repoconfig.ValidLabel(label) {
		return projectNames{}, fmt.Errorf("invalid project name %q", label)
	}
	project := label + "." + d.base
	return projectNames{project: project, wildcard: "*." + project, challenge: challengeLabel + project}, nil
}

// Zone is a snapshot of all records in the DNS zone.
type Zone struct {
	dns     *DNS
	records map[string][]Record
}

// Zone reads the zone in one request. Use one snapshot to check many projects.
func (d *DNS) Zone(ctx context.Context) (*Zone, error) {
	records, err := d.api.records(ctx)
	if err != nil {
		return nil, err
	}
	z := &Zone{dns: d, records: map[string][]Record{}}
	for _, r := range records {
		z.records[r.Name] = append(z.records[r.Name], r)
	}
	return z, nil
}

// Conflicts returns a *ConflictError if records at a project's names differ from its routing. This
// is the check a name must pass before a project can have it.
func (z *Zone) Conflicts(label string) error {
	n, err := z.dns.names(label)
	if err != nil {
		return err
	}
	found := z.blocking(n)
	for _, name := range []string{n.project, n.wildcard} {
		found = append(found, z.misdirected(name)...)
	}
	return conflict(label, found)
}

// Routed reports whether a project's records are as they should be: both CNAMEs if the project
// needs a preview wildcard, and nothing that hides the operator's wildcard otherwise.
func (z *Zone) Routed(label string, preview bool) bool {
	n, err := z.dns.names(label)
	if err != nil || z.Conflicts(label) != nil {
		return false
	}
	if preview {
		return z.routes(n)
	}
	return !z.hidden(n)
}

// routes reports whether both CNAMEs of a project exist.
func (z *Zone) routes(n projectNames) bool {
	return len(z.matching(n.project)) > 0 && len(z.matching(n.wildcard)) > 0
}

// hidden reports whether records below the project's name exist without one at the name itself. The
// name then exists with no data, so the operator's wildcard doesn't answer for it (RFC 4592 §2.2.2).
func (z *Zone) hidden(n projectNames) bool {
	return len(z.records[n.project]) == 0 && len(z.records[n.wildcard])+len(z.records[n.challenge]) > 0
}

// matching returns the CNAMEs at name that point to the base.
func (z *Zone) matching(name string) []Record {
	return z.filter(name, func(r Record) bool { return r.Type == "CNAME" && normalizeName(r.Content) == z.dns.base })
}

// misdirected returns the address records at name that don't point to the base. They can be replaced.
func (z *Zone) misdirected(name string) []Record {
	return z.filter(name, func(r Record) bool {
		return r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME" && normalizeName(r.Content) != z.dns.base
	})
}

// blocking returns the records that only the operator can remove: other types at the project's
// names, and anything but TXT at its challenge name.
func (z *Zone) blocking(n projectNames) []Record {
	var out []Record
	for _, name := range []string{n.project, n.wildcard} {
		out = append(out, z.filter(name, func(r Record) bool { return r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME" })...)
	}
	return append(out, z.filter(n.challenge, func(r Record) bool { return r.Type != "TXT" })...)
}

func (z *Zone) filter(name string, keep func(Record) bool) []Record {
	var out []Record
	for _, r := range z.records[name] {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

func conflict(label string, records []Record) error {
	if len(records) == 0 {
		return nil
	}
	return &ConflictError{Label: label, Records: records}
}

// Check reads the zone and reports whether a project can have the name. The error is a
// *ConflictError if it can't; with any other error the zone couldn't be read.
func (d *DNS) Check(ctx context.Context, label string) error {
	z, err := d.Zone(ctx)
	if err != nil {
		return err
	}
	return z.Conflicts(label)
}

// Ensure makes both CNAMEs of a project point to the base, the project's own name first: once
// records exist below that name, the operator's wildcard no longer answers for it. It replaces
// address records and resumes a replacement that stopped halfway. Records of another type are a
// *ConflictError, and nothing is changed then.
//
// before, if not nil, is called before each write that creates a record at a name without any, with
// the flag of that name set. Its error stops the operation.
func (d *DNS) Ensure(ctx context.Context, label string, before func(project, wildcard bool) error) error {
	n, err := d.names(label)
	if err != nil {
		return err
	}
	unlock, err := d.locks.lock(ctx, label)
	if err != nil {
		return err
	}
	defer unlock()
	z, err := d.Zone(ctx)
	if err != nil {
		return err
	}
	if err := conflict(label, z.blocking(n)); err != nil {
		return err
	}
	changed := false
	for _, name := range []string{n.project, n.wildcard} {
		wrong := z.misdirected(name)
		for _, r := range wrong {
			changed = true
			if err := d.api.remove(ctx, r); err != nil {
				return err
			}
		}
		if len(z.matching(name)) > 0 {
			continue
		}
		if before != nil && len(wrong) == 0 {
			if err := before(name == n.project, name == n.wildcard); err != nil {
				return err
			}
		}
		changed = true
		if err := d.api.create(ctx, name, "CNAME", d.base); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	// The challenge must not be published before the records it would otherwise hide exist.
	if z, err = d.Zone(ctx); err != nil {
		return err
	}
	if !z.routes(n) {
		return &Error{msg: fmt.Sprintf("Porkbun accepted the CNAME records of %s but doesn't list them", n.project)}
	}
	return nil
}

// RepairProduction removes what stops the operator's wildcard from answering for a project without
// preview wildcard: misdirected address records, and leftovers below a name that has no record. It
// creates nothing. Records of another type are a *ConflictError, and nothing is changed then.
func (d *DNS) RepairProduction(ctx context.Context, label string) error {
	n, err := d.names(label)
	if err != nil {
		return err
	}
	unlock, err := d.locks.lock(ctx, label)
	if err != nil {
		return err
	}
	defer unlock()
	unlockChallenge, err := d.locks.lock(ctx, n.challenge)
	if err != nil {
		return err
	}
	defer unlockChallenge()
	z, err := d.Zone(ctx)
	if err != nil {
		return err
	}
	if err := conflict(label, z.blocking(n)); err != nil {
		return err
	}
	wrong := append(z.misdirected(n.wildcard), z.misdirected(n.project)...)
	for _, r := range wrong {
		if err := d.api.remove(ctx, r); err != nil {
			return err
		}
	}
	if len(z.matching(n.project)) > 0 {
		return nil
	}
	for _, r := range z.matching(n.wildcard) {
		if err := d.api.remove(ctx, r); err != nil {
			return err
		}
	}
	if len(z.records[n.challenge]) > 0 {
		return d.api.removeTXT(ctx, n.challenge)
	}
	return nil
}

// Remove deletes the records of a name that no project has any more: the challenge TXT records, and
// the CNAMEs to the base at the names whose flag is set. Everything else stays. The project's own
// name goes last, so it keeps answering if the removal stops halfway.
//
// guard, if not nil, is called before each deletion. Its error stops the operation.
func (d *DNS) Remove(ctx context.Context, label string, project, wildcard bool, guard func(context.Context) error) error {
	n, err := d.names(label)
	if err != nil {
		return err
	}
	unlock, err := d.locks.lock(ctx, label)
	if err != nil {
		return err
	}
	defer unlock()
	// A challenge in progress still needs all of the records.
	unlockChallenge, err := d.locks.lock(ctx, n.challenge)
	if err != nil {
		return err
	}
	defer unlockChallenge()
	z, err := d.Zone(ctx)
	if err != nil {
		return err
	}
	if guard == nil {
		guard = func(context.Context) error { return nil }
	}
	if slices.ContainsFunc(z.records[n.challenge], isTXT) {
		if err := guard(ctx); err != nil {
			return err
		}
		if err := d.api.removeTXT(ctx, n.challenge); err != nil {
			return err
		}
	}
	var ours []Record
	if wildcard {
		ours = append(ours, z.matching(n.wildcard)...)
	}
	if project {
		ours = append(ours, z.matching(n.project)...)
	}
	for _, r := range ours {
		if err := guard(ctx); err != nil {
			return err
		}
		if err := d.api.remove(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

func isTXT(r Record) bool { return r.Type == "TXT" }

// challengeNames returns the names of the project a challenge name belongs to. project is false for
// the base's own challenge name. Any other name is an error.
func (d *DNS) challengeNames(name string) (n projectNames, project bool, err error) {
	name = normalizeName(name)
	if name == challengeLabel+d.base {
		return projectNames{challenge: name}, false, nil
	}
	if len(name) > len(challengeLabel)+len(d.base)+1 {
		label := name[len(challengeLabel) : len(name)-len(d.base)-1]
		if n, err = d.names(label); err == nil && n.challenge == name {
			return n, true, nil
		}
	}
	return projectNames{}, false, fmt.Errorf("%s is not a managed ACME challenge name", name)
}

// removeChallenge deletes the TXT records at a challenge name, if there are any.
func (d *DNS) removeChallenge(ctx context.Context, name string) error {
	z, err := d.Zone(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(z.records[name], isTXT) {
		return nil
	}
	return d.api.removeTXT(ctx, name)
}

// challengeRecords is CertMagic's view of DNS. It reaches TXT records at challenge names only.
type challengeRecords struct{ dns *DNS }

var _ certmagic.DNSProvider = challengeRecords{}

// AppendRecords implements libdns.RecordAppender.
func (c challengeRecords) AppendRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	names, err := c.check(zone, records)
	if err != nil {
		return nil, err
	}
	var added []libdns.Record
	for i, r := range records {
		if err := c.dns.api.create(ctx, names[i], "TXT", r.RR().Data); err != nil {
			return added, err
		}
		added = append(added, r)
	}
	return added, nil
}

// DeleteRecords implements libdns.RecordDeleter. It deletes every TXT record at the given names:
// they are exclusive to one certificate, whose challenges don't overlap.
func (c challengeRecords) DeleteRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	names, err := c.check(zone, records)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if err := c.dns.removeChallenge(ctx, name); err != nil {
			return nil, err
		}
	}
	return records, nil
}

// check validates all records before the first write and returns their absolute names.
func (c challengeRecords) check(zone string, records []libdns.Record) ([]string, error) {
	if normalizeName(zone) != c.dns.api.zone {
		return nil, fmt.Errorf("the DNS zone %s is not the configured zone %s", normalizeName(zone), c.dns.api.zone)
	}
	names := make([]string, len(records))
	for i, r := range records {
		rr := r.RR()
		if rr.Type != "TXT" {
			return nil, errors.New("only TXT records can solve ACME challenges")
		}
		names[i] = normalizeName(libdns.AbsoluteName(rr.Name, c.dns.api.zone))
		if _, _, err := c.dns.challengeNames(names[i]); err != nil {
			return nil, err
		}
	}
	return names, nil
}

// challengeCleanupTimeout bounds removing the TXT records of a challenge. It runs even when the
// order was cancelled.
const challengeCleanupTimeout = 30 * time.Second
