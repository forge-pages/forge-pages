package tlsprovider

import "time"

// WithRenewCheck makes CertMagic look for due renewals more often.
func WithRenewCheck(o Options, d time.Duration) Options {
	o.renewCheck = d
	return o
}

// SetPorkbunTimeout shortens the limit of one API request.
func SetPorkbunTimeout(p *Provider, d time.Duration) { p.DNS.api.timeout = d }
