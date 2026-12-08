package errs

import (
	"errors"
	"fmt"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

func TestTag(t *testing.T) {
	sentinel := errors.New("sentinel")
	api := apierr.NotFound("x_not_found", "x not found")
	err := fmt.Errorf("wrapped: %w", Tag(api, sentinel))
	if !errors.Is(err, sentinel) {
		t.Fatal("errors.Is doesn't find the sentinel")
	}
	if got, ok := apierr.As(err); !ok || got != api {
		t.Fatalf("apierr.As = %v, %v", got, ok)
	}
	if Tag(api, sentinel).Error() != api.Error() {
		t.Fatal("message changed")
	}
}
