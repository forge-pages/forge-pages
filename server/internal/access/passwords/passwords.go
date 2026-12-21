// Package passwords hashes and verifies the shared passwords of protected environments with
// Argon2id, and generates three-word passphrases (spec 11.2).
package passwords

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed" // the word list
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Length limits of a password: at least MinLength characters, at most MaxBytes bytes. There are no
// composition rules.
const (
	MinLength = apitypes.MinPasswordLength
	MaxBytes  = apitypes.MaxPasswordBytes
)

// Params are Argon2id parameters. Memory is in KiB.
type Params struct {
	Memory  uint32
	Time    uint32
	Threads uint8
	KeyLen  uint32
	SaltLen uint32
}

// Default follows the OWASP recommendation for Argon2id (19 MiB, two passes, one lane).
var Default = Params{Memory: 19 * 1024, Time: 2, Threads: 1, KeyLen: 32, SaltLen: 16}

// Bounds on parameters read from a stored hash, so a corrupt or hostile row can't exhaust memory or CPU.
const (
	maxMemory  = 256 * 1024
	maxTime    = 16
	maxThreads = 16
	minKeyLen  = 16
	maxKeyLen  = 64
	minSaltLen = 8
	maxSaltLen = 64
)

// maxConcurrent bounds the hashes computed at once: each takes Params.Memory.
const maxConcurrent = 4

var slots = make(chan struct{}, maxConcurrent)

// maxVerifyWait bounds how long Verify waits for a slot, so a flood of attempts can't queue up
// behind the slots and delay every viewer's sign-in. A variable for tests.
var maxVerifyWait = 2 * time.Second

// ErrBusy means every hashing slot stayed taken for maxVerifyWait.
var ErrBusy = errors.New("password checks are busy")

func acquire(ctx context.Context) error {
	select {
	case slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// acquireWithin is acquire that gives up with ErrBusy after wait.
func acquireWithin(ctx context.Context, wait time.Duration) error {
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case slots <- struct{}{}:
		return nil
	case <-t.C:
		return ErrBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

func release() { <-slots }

// Validate checks a password chosen by a user.
func Validate(pw string) error {
	switch {
	case len(pw) > MaxBytes:
		return apierr.BadRequest("password_too_long", "the password must be at most %d bytes", MaxBytes)
	case !utf8.ValidString(pw):
		return apierr.BadRequest("invalid_password", "the password must be valid UTF-8")
	case utf8.RuneCountInString(pw) < MinLength:
		return apierr.BadRequest("password_too_short", "the password must be at least %d characters", MinLength)
	}
	return nil
}

var b64 = base64.RawStdEncoding

// Hash returns the PHC string of pw with a new random salt:
// $argon2id$v=19$m=…,t=…,p=…$<salt>$<hash>.
func Hash(ctx context.Context, pw string) (string, error) {
	return HashWith(ctx, pw, Default)
}

// HashWith hashes with explicit parameters (tests use cheap ones).
func HashWith(ctx context.Context, pw string, p Params) (string, error) {
	salt := make([]byte, p.SaltLen)
	_, _ = rand.Read(salt)
	if err := acquire(ctx); err != nil {
		return "", err
	}
	defer release()
	key := argon2.IDKey([]byte(pw), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// ErrInvalidHash means a stored hash couldn't be parsed or has parameters out of bounds.
var ErrInvalidHash = errors.New("invalid password hash")

// Verify reports whether pw matches the PHC string encoded. Passwords longer than MaxBytes never match.
// It returns ErrBusy when no hashing slot frees up within maxVerifyWait.
func Verify(ctx context.Context, encoded, pw string) (bool, error) {
	p, salt, want, err := parse(encoded)
	if err != nil {
		return false, err
	}
	if len(pw) > MaxBytes {
		return false, nil
	}
	if err := acquireWithin(ctx, maxVerifyWait); err != nil {
		return false, err
	}
	defer release()
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.Memory, p.Threads, uint32(len(want))) //nolint:gosec // G115: parse bounds the key length to maxKeyLen
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func parse(encoded string) (Params, []byte, []byte, error) {
	var p Params
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return p, nil, nil, ErrInvalidHash
	}
	var threads uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &threads); err != nil {
		return p, nil, nil, ErrInvalidHash
	}
	salt, err1 := b64.DecodeString(parts[4])
	key, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || p.Memory < 8 || p.Memory > maxMemory || p.Time < 1 || p.Time > maxTime ||
		threads < 1 || threads > maxThreads || len(salt) < minSaltLen || len(salt) > maxSaltLen ||
		len(key) < minKeyLen || len(key) > maxKeyLen {
		return p, nil, nil, ErrInvalidHash
	}
	p.Threads = uint8(threads)
	return p, salt, key, nil
}

//go:embed eff_large_wordlist.txt
var wordlist string

// Words is the bundled word list (see WORDLIST.md).
var Words = strings.Fields(wordlist)

// Separator joins the words of a generated passphrase.
const Separator = "-"

// Generate returns three independently and uniformly sampled words from Words, joined by hyphens.
func Generate() string {
	n := big.NewInt(int64(len(Words)))
	out := make([]string, 3)
	for i := range out {
		k, err := rand.Int(rand.Reader, n)
		if err != nil {
			panic("crypto/rand failed: " + err.Error()) // never happens (Go 1.24+)
		}
		out[i] = Words[k.Int64()]
	}
	return strings.Join(out, Separator)
}
