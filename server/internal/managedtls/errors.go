package managedtls

import (
	"context"
	"errors"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
)

// Retry policy for first issuance. Certificate delays stay below Let's Encrypt's limit of five
// failed validations per name and hour; the CA's own retry times always win.
const (
	minBackoff = time.Minute
	maxBackoff = 6 * time.Hour
	// DNS work costs no orders, so it recovers sooner.
	minDNSBackoff = 30 * time.Second
	maxDNSBackoff = 10 * time.Minute
	// conflictInterval is how often records only the operator can fix are looked at again.
	conflictInterval = 10 * time.Minute
)

// errReleased ends work on a name nothing wants anymore. It isn't a failure.
var errReleased = errors.New("the name was released")

// errShuttingDown is returned to deploys that wait while the server stops.
var errShuttingDown = &apierr.Error{Status: 503, Code: "shutting_down", Message: "the server is shutting down; deploy again in a moment"}

// dnsError marks a failure of the DNS step.
type dnsError struct{ err error }

func (e *dnsError) Error() string { return "DNS: " + e.err.Error() }
func (e *dnsError) Unwrap() error { return e.err }

func isConflict(err error) (msg string, ok bool) {
	var c *tlsprovider.ConflictError
	if errors.As(err, &c) {
		return c.Error(), true
	}
	return "", false
}

// retryDelay is the pause after the nth failure in a row (n ≥ 1).
func retryDelay(err error, n int) time.Duration {
	if _, ok := isConflict(err); ok {
		return conflictInterval
	}
	var d *dnsError
	if errors.As(err, &d) {
		return backoff(n, minDNSBackoff, maxDNSBackoff)
	}
	return backoff(n, minBackoff, maxBackoff)
}

// backoff doubles lo with every failure in a row, up to hi.
func backoff(n int, lo, hi time.Duration) time.Duration {
	d := lo
	for ; n > 1 && d < hi; n-- {
		d *= 2
	}
	return min(d, hi)
}

// conflictError is what a deploy gets when DNS records are in its name's way. msg names them.
func conflictError(msg string) *apierr.Error {
	return apierr.Conflict("dns_conflict", "%s", msg).
		WithHint("Only the server's operator can change these records. To use another name, set `name: <other-name>` in forge-pages.yml (applies on the next production deploy).")
}

// tlsError is an attempt's error as Status and Inventory show it.
func tlsError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out: " + err.Error()
	}
	return err.Error()
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
