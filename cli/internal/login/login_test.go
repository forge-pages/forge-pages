package login

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// fakeServer answers login starts (rejecting stale sessions) and polls from a script of statuses.
func fakeServer(t *testing.T, statuses ...string) (*httptest.Server, *[]apitypes.LoginPollRequest) {
	t.Helper()
	var polls []apitypes.LoginPollRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case apitypes.LoginStartPath:
			if r.Header.Get("Authorization") == "Bearer stale" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(apitypes.ErrorResponse{Error: &apierr.Error{Code: "unauthenticated", Message: "stale"}})
				return
			}
			_ = json.NewEncoder(w).Encode(apitypes.LoginStart{RequestID: "r1", Mode: apitypes.LoginModeBrowser, BrowserURL: "https://pages.test/auth", ExpiresIn: 60})
		case apitypes.LoginPollPath:
			if r.Header.Get("Authorization") != "" {
				t.Error("polls must be anonymous")
			}
			var req apitypes.LoginPollRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			polls = append(polls, req)
			res := apitypes.LoginPoll{Status: statuses[min(len(polls), len(statuses))-1]}
			if res.Status == apitypes.LoginDone {
				res.SessionToken, res.Account = "fps_new", &apitypes.Account{Name: "alice"}
			}
			_ = json.NewEncoder(w).Encode(res)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &polls
}

func now(int) time.Duration { return 0 }

func TestLoginWithConfirmation(t *testing.T) {
	srv, polls := fakeServer(t, apitypes.LoginPending, apitypes.LoginConfirmationRequired, apitypes.LoginDone)
	ctx := context.Background()
	// A stale session is dropped unless linking.
	if _, err := Begin(ctx, api.New(srv.URL, api.WithToken("stale")), apitypes.LoginStartRequest{}, Options{Link: true}); err == nil {
		t.Fatal("linking with a stale session must fail")
	}
	s, err := Begin(ctx, api.New(srv.URL, api.WithToken("stale")), apitypes.LoginStartRequest{}, Options{Interval: now})
	if err != nil || s.IsDevice() || s.URL() != "https://pages.test/auth" {
		t.Fatalf("Begin: %+v, %v", s, err)
	}
	// Without a confirm callback, Wait stops at the confirmation; after Confirm it goes on.
	if _, err := s.Wait(ctx, nil); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("Wait: %v", err)
	}
	s.Confirm("abc")
	res, err := s.Wait(ctx, nil)
	if err != nil || res.SessionToken != "fps_new" || res.Account.Name != "alice" {
		t.Fatalf("Wait: %+v, %v", res, err)
	}
	if p := *polls; len(p) != 3 || p[1].ConfirmationCode != "" || p[2].ConfirmationCode != "abc" {
		t.Fatalf("polls %+v", p)
	}

	// With a confirm callback, Wait asks it and goes on.
	srv, _ = fakeServer(t, apitypes.LoginConfirmationRequired, apitypes.LoginDone)
	s, _ = Begin(ctx, api.New(srv.URL), apitypes.LoginStartRequest{}, Options{Interval: now})
	asked := 0
	if _, err := s.Wait(ctx, func(context.Context) (string, error) { asked++; return "abc", nil }); err != nil || asked != 1 {
		t.Fatalf("Wait: %v, asked %d", err, asked)
	}
}

func TestLoginExpires(t *testing.T) {
	srv, _ := fakeServer(t, apitypes.LoginPending)
	s, err := Begin(context.Background(), api.New(srv.URL), apitypes.LoginStartRequest{}, Options{Interval: now})
	if err != nil {
		t.Fatal(err)
	}
	s.deadline = time.Now().Add(20 * time.Millisecond)
	if _, err := s.Wait(context.Background(), nil); !errors.Is(err, ErrExpired) {
		t.Fatalf("Wait: %v", err)
	}
}
