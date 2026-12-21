package passwords

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

var cheap = Params{Memory: 64, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

func TestHashVerify(t *testing.T) {
	ctx := context.Background()
	h, err := HashWith(ctx, "correct horse", cheap)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("unexpected encoding %q", h)
	}
	if ok, err := Verify(ctx, h, "correct horse"); !ok || err != nil {
		t.Fatalf("Verify(correct) = %v, %v", ok, err)
	}
	if ok, _ := Verify(ctx, h, "correct horsf"); ok {
		t.Fatal("wrong password verified")
	}
	h2, _ := HashWith(ctx, "correct horse", cheap)
	if h == h2 {
		t.Fatal("salts must be unique")
	}
	if ok, _ := Verify(ctx, h, strings.Repeat("x", MaxBytes+1)); ok {
		t.Fatal("overlong password verified")
	}
}

func TestDefaultParams(t *testing.T) {
	h, err := Hash(context.Background(), "password1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected parameters in %q", h)
	}
	if ok, err := Verify(context.Background(), h, "password1"); !ok || err != nil {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
}

func TestVerifyRejectsHostileParameters(t *testing.T) {
	for _, h := range []string{
		"", "plain", "$argon2i$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=999999999,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=64,t=999,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=64,t=1,p=1$c2E$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5",
	} {
		if _, err := Verify(context.Background(), h, "whatever1"); err == nil {
			t.Errorf("Verify accepted %q", h)
		}
	}
}

func TestValidate(t *testing.T) {
	for pw, code := range map[string]string{
		"short":                       "password_too_short",
		"sieben7":                     "password_too_short",
		"äöüäöüäö":                    "",
		"eightchr":                    "",
		strings.Repeat("a", MaxBytes): "",
		strings.Repeat("a", 257):      "password_too_long",
		"bad\xffutf8string":           "invalid_password",
	} {
		err := Validate(pw)
		switch {
		case code == "" && err != nil:
			t.Errorf("Validate(%q) = %v", pw, err)
		case code != "" && codeOf(err) != code:
			t.Errorf("Validate(%q) = %v, want %s", pw, err, code)
		}
	}
}

func TestWordList(t *testing.T) {
	if len(Words) != 7772 {
		t.Fatalf("word list has %d words, want 7772", len(Words))
	}
	seen := map[string]bool{}
	word := regexp.MustCompile(`^[a-z]{2,}$`)
	for _, w := range Words {
		if !word.MatchString(w) {
			t.Fatalf("invalid word %q", w)
		}
		if seen[w] {
			t.Fatalf("duplicate word %q", w)
		}
		seen[w] = true
	}
}

func TestGenerate(t *testing.T) {
	re := regexp.MustCompile(`^[a-z]{2,}-[a-z]{2,}-[a-z]{2,}$`)
	seen := map[string]bool{}
	for range 200 {
		pw := Generate()
		if !re.MatchString(pw) {
			t.Fatalf("generated %q", pw)
		}
		if Validate(pw) != nil {
			t.Fatalf("generated password %q fails validation", pw)
		}
		seen[pw] = true
	}
	if len(seen) < 199 {
		t.Fatalf("only %d distinct passphrases in 200", len(seen))
	}
}

func TestVerifyBusy(t *testing.T) {
	hash, err := HashWith(context.Background(), "correct horse", cheap)
	if err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { maxVerifyWait = d }(maxVerifyWait)
	maxVerifyWait = 10 * time.Millisecond
	for range maxConcurrent {
		slots <- struct{}{}
	}
	_, err = Verify(context.Background(), hash, "correct horse")
	for range maxConcurrent {
		<-slots
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("Verify with every slot taken: %v, want ErrBusy", err)
	}
	if ok, err := Verify(context.Background(), hash, "correct horse"); !ok || err != nil {
		t.Fatalf("Verify once slots are free: %v, %v", ok, err)
	}
}
