package passwords

import "github.com/forge-pages/forge-pages/libs/apierr"

func codeOf(err error) string {
	if e, ok := apierr.As(err); ok {
		return e.Code
	}
	return ""
}
