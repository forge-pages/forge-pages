package api

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

const (
	// deployProgressInterval is how often a stream repeats the current step (spec 6.4).
	deployProgressInterval = 15 * time.Second
	// deployWriteTimeout keeps a client that stopped reading from blocking the deploy.
	deployWriteTimeout = 10 * time.Second
)

func acceptsDeployStream(r *http.Request) bool {
	for _, h := range r.Header.Values("Accept") {
		for v := range strings.SplitSeq(h, ",") {
			if t, _, err := mime.ParseMediaType(v); err == nil && t == apitypes.DeployStreamType {
				return true
			}
		}
	}
	return false
}

// deployStream writes a deploy's progress as JSON lines. The response starts with the first
// progress: a deploy that doesn't wait keeps its normal response and status.
type deployStream struct {
	ctx      context.Context // the request's: nothing is written after the handler returned
	w        http.ResponseWriter
	interval time.Duration

	mu      sync.Mutex
	current apitypes.DeployProgress
	stop    chan struct{} // set once the response started
	done    bool
}

func (s *deployStream) progress(p apitypes.DeployProgress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	if s.stop == nil {
		s.stop = make(chan struct{})
		h := s.w.Header()
		h.Set("Content-Type", apitypes.DeployStreamType)
		h.Set("X-Accel-Buffering", "no") // reverse proxies must not hold lines back
		s.w.WriteHeader(http.StatusOK)
		go s.repeat()
	}
	s.current = p
	s.write(apitypes.DeployEvent{Progress: &p})
}

func (s *deployStream) repeat() {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-s.ctx.Done():
			return
		case <-t.C:
			s.mu.Lock()
			if !s.done {
				p := s.current
				s.write(apitypes.DeployEvent{Progress: &p})
			}
			s.mu.Unlock()
		}
	}
}

// finish writes the last line and reports true, or reports false if the stream never started.
// failure is the error to report, or nil after a success. Nothing is written after it returns.
func (s *deployStream) finish(res *apitypes.DeployResult, failure func() *apierr.Error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	if s.stop == nil {
		return false
	}
	close(s.stop)
	if res != nil {
		s.write(apitypes.DeployEvent{Result: res})
	} else if e := failure(); e != nil {
		s.write(apitypes.DeployEvent{Error: e})
	}
	_ = http.NewResponseController(s.w).SetWriteDeadline(time.Time{}) // the connection may be reused
	return true
}

// write sends one line. A failed write means the client is gone, which ends the request's context.
func (s *deployStream) write(e apitypes.DeployEvent) {
	rc := http.NewResponseController(s.w)
	_ = rc.SetWriteDeadline(time.Now().Add(deployWriteTimeout))
	if err := json.NewEncoder(s.w).Encode(e); err == nil {
		_ = rc.Flush()
	}
}
