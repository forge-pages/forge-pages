// Package errs attaches sentinel errors to API errors, so callers branch with errors.Is instead of
// comparing error codes, while clients still receive the API error.
package errs

import "github.com/forge-pages/forge-pages/libs/apierr"

type tagged struct {
	api      *apierr.Error
	sentinel error
}

func (t *tagged) Error() string   { return t.api.Error() }
func (t *tagged) Unwrap() []error { return []error{t.api, t.sentinel} }

// Tag returns api marked with sentinel: errors.Is(err, sentinel) holds and apierr.As finds api.
func Tag(api *apierr.Error, sentinel error) error { return &tagged{api: api, sentinel: sentinel} }
