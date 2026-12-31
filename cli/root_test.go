package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestPrintErrorHostileText(t *testing.T) {
	name := "bad\x1b[2J\u202e.txt"
	for _, c := range []struct {
		err  error
		want string
	}{
		{&fs.PathError{Op: "open", Path: name, Err: errors.New("refused")}, "error: open bad\ufffd[2J\ufffd.txt: refused\n"},
		{apierr.New("x", "no %s", name).WithHint("see %s\nor not", name), "error: no bad\ufffd[2J\ufffd.txt\n       see bad\ufffd[2J\ufffd.txt\n       or not\n"},
		{errors.New("unknown command\n\nDid you mean this?\n\tfiles\n"), "error: unknown command\n\nDid you mean this?\n\tfiles\n\n"},
	} {
		var out bytes.Buffer
		printError(&Globals{Stderr: &out}, c.err)
		if out.String() != c.want {
			t.Errorf("printed %q, want %q", out.String(), c.want)
		}

		// JSON escapes control characters itself, and keeps the text as it is.
		out.Reset()
		printError(&Globals{Stderr: &out, JSON: true}, c.err)
		var got apitypes.ErrorResponse
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || strings.Contains(out.String(), "\x1b") {
			t.Errorf("printed %q: %v", out.String(), err)
		}
		if e, ok := apierr.As(c.err); ok && got.Error.Message != e.Message || !ok && got.Error.Message != c.err.Error() {
			t.Errorf("JSON message %q", got.Error.Message)
		}
	}
}
