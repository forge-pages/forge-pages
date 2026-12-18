package managedtls

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/errs"
	"github.com/forge-pages/forge-pages/server/internal/projects/naming"
)

const (
	// defaultWait applies to waits whose context has no deadline.
	defaultWait = 5 * time.Minute
	// checkTimeout bounds a conflict check, including the wait for other work on the label.
	checkTimeout = time.Minute
	// conflictRetry is how soon a new deploy may look at a DNS conflict again. It costs no order.
	conflictRetry = 5 * time.Second
)

// CheckProject fails when the DNS records at a new project's names conflict with managed routing,
// or can't be read. It changes nothing.
func (m *Manager) CheckProject(ctx context.Context, label string) error {
	if err := naming.Validate(label); err != nil {
		return apierr.BadRequest("invalid_name", "%v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	// The cleanup of the name's previous project may be running.
	unlock, err := m.labels.lock(ctx, label)
	if err == nil {
		defer unlock()
		err = m.dns.Check(ctx, label)
	}
	if err == nil {
		return nil
	}
	if msg, ok := isConflict(err); ok {
		return conflictError(msg)
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	return errs.Tag(apierr.BadGateway("dns_unavailable", "can't check the DNS records of project name %q: %v", label, err).
		WithHint("Deploy again once the DNS provider is reachable."), err)
}

// required is the certificate a label's production or previews need.
func (m *Manager) required(label string, preview bool) string {
	if preview {
		return m.wildcard(label)
	}
	return "*." + m.base
}

// ProjectReady reports whether WaitProject would return at once. It makes no network requests.
func (m *Manager) ProjectReady(_ context.Context, label string, preview bool) bool {
	return m.Ready(m.required(label, preview))
}

// WaitProject waits until the label's production or previews can be served, until ctx ends (after
// five minutes if it has no deadline), or until no attempt is due before that. The provisioning
// itself doesn't depend on the caller. progress is called on every new step, and never when the
// name is ready.
func (m *Manager) WaitProject(ctx context.Context, label string, preview bool, progress func(stage, message string)) error {
	if m.ProjectReady(ctx, label, preview) {
		return nil
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(defaultWait)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	if err := m.refresh(ctx); err != nil { // the caller has just committed the requirement
		return err
	}
	defer m.Changed() // lets the scheduler see the waiter go
	name := m.required(label, preview)

	var waiting *entry
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if waiting != nil {
			waiting.waiters--
		}
	}()
	lastStage, lastMessage := "", ""
	for {
		m.mu.Lock()
		e := m.entries[name]
		if e == nil {
			m.mu.Unlock()
			return apierr.Conflict("superseded", "%s is no longer needed: the project was renamed or deleted", name)
		}
		if waiting != e {
			if waiting != nil {
				waiting.waiters--
			}
			waiting = e
			e.waiters++
			if m.conflict(e) != "" && m.busy[name] == nil && m.now().Sub(e.tried) >= conflictRetry {
				e.next = time.Time{} // the operator may have fixed it since
			}
			m.Changed()
		}
		st := m.certs.Status(name)
		if m.isReady(e, st) {
			m.mu.Unlock()
			return nil
		}
		if err := m.hopeless(e, time.Until(deadline)); err != nil {
			m.mu.Unlock()
			return err
		}
		stage, message := m.describe(e)
		changed := m.changed
		m.mu.Unlock()

		if progress != nil && (stage != lastStage || message != lastMessage) {
			progress(stage, message)
			lastStage, lastMessage = stage, message
		}
		select {
		case <-changed:
		case <-m.stopped:
			return errShuttingDown
		case <-ctx.Done():
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return ctx.Err()
			}
			m.mu.Lock()
			err := m.unavailable(e, "wasn't ready in time")
			m.mu.Unlock()
			return errs.Tag(err, context.DeadlineExceeded)
		}
	}
}

// hopeless returns the error of a name whose next attempt comes too late for a deploy that can
// still wait for left. Call it with mu held.
func (m *Manager) hopeless(e *entry, left time.Duration) error {
	if m.busy[e.name] != nil {
		return nil
	}
	st := m.certs.Status(e.name)
	at, ok := m.nextAttempt(e, st)
	if !ok {
		at = st.RetryAt // CertMagic renews an expired certificate, but not before this
	}
	if at.Sub(m.now()) <= left {
		return nil
	}
	if msg := m.conflict(e); msg != "" {
		return conflictError(msg)
	}
	return m.unavailable(e, "isn't ready")
}

// unavailable describes why the certificate is missing and when the server tries again.
func (m *Manager) unavailable(e *entry, what string) *apierr.Error {
	s := m.status(e.name)
	msg := fmt.Sprintf("the certificate for %s %s", e.name, what)
	if s.LastError != "" {
		msg += ": " + s.LastError
	}
	hint := "The server keeps trying. Deploy again in a few minutes."
	if s.NextAttempt != nil {
		msg += fmt.Sprintf(" (next attempt at %s)", s.NextAttempt.Format(time.RFC3339))
		hint = "Deploy again after the next attempt. An admin can start one earlier: git pages tls retry '" + e.name + "'"
	}
	return (&apierr.Error{Status: http.StatusBadGateway, Code: "tls_unavailable", Message: msg}).WithHint("%s", hint)
}

// describe returns the current step for a waiting deploy. Call it with mu held.
func (m *Manager) describe(e *entry) (stage, message string) {
	stage = apitypes.DeployStageCertificate
	if a := m.busy[e.name]; a != nil {
		stage = a.stage
	} else if !e.routed {
		stage = apitypes.DeployStageDNS
	}
	message = "waiting for the certificate for " + e.name
	if stage == apitypes.DeployStageDNS {
		message = "setting up the DNS records for " + e.name
	}
	if s := m.status(e.name); s.NextAttempt != nil && s.LastError != "" {
		message += fmt.Sprintf(", next attempt at %s after: %s", s.NextAttempt.Format("15:04:05 MST"), s.LastError)
	}
	return stage, message
}
