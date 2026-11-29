package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// A standby that seals again after it was unsealed is unsealed again, and
// settle returns only once every server has stayed unsealed.
func TestSettleUnsealsServersThatSealAgain(t *testing.T) {
	type server struct {
		mu       sync.Mutex
		sealed   bool
		polls    int
		resealAt int // seal again on this poll; 0 never
		unseals  int
	}
	start := func(s *server) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			switch req.URL.Path {
			case "/v1/sys/seal-status":
				s.polls++
				if s.polls == s.resealAt {
					s.sealed = true
				}
			case "/v1/sys/unseal":
				var b struct{ Key string }
				_ = json.NewDecoder(req.Body).Decode(&b)
				if b.Key == "k" {
					s.sealed = false
					s.unseals++
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sealed": s.sealed})
		}))
	}
	active := &server{}
	standby := &server{resealAt: 3}
	a, b := start(active), start(standby)
	defer a.Close()
	defer b.Close()

	var log strings.Builder
	r := &replicator{tr: http.DefaultTransport, log: &log}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	begin := time.Now()
	if err := r.settle(ctx, []string{a.URL, b.URL}, "k", 200*time.Millisecond, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if standby.unseals != 1 || standby.sealed {
		t.Errorf("standby unsealed %d times, sealed %v; want once, unsealed", standby.unseals, standby.sealed)
	}
	if active.unseals != 0 {
		t.Errorf("active unsealed %d times; want 0", active.unseals)
	}
	if time.Since(begin) < 200*time.Millisecond {
		t.Errorf("settle returned before the window")
	}
	if !strings.Contains(log.String(), b.URL+" sealed again") {
		t.Errorf("log %q", log.String())
	}
}

// settle gives up when a server stays sealed, with the reason.
func TestSettleTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/sys/unseal" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"errors":["bad key"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"sealed":true}`)
	}))
	defer srv.Close()
	r := &replicator{tr: http.DefaultTransport, log: io.Discard}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err := r.settle(ctx, []string{srv.URL}, "k", time.Second, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("err %v; want the unseal error", err)
	}
}
