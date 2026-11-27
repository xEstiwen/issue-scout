package ghql

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type recorder struct {
	slept []time.Duration
}

func (r *recorder) sleep(_ context.Context, d time.Duration) error {
	r.slept = append(r.slept, d)
	return nil
}

func (r *recorder) total() (t time.Duration) {
	for _, d := range r.slept {
		t += d
	}
	return t
}

func newClient(url string, rec *recorder) *Client {
	return &Client{
		URL:        url,
		Token:      "t",
		MaxRetries: 3,
		MaxWait:    10 * time.Minute,
		Sleep:      rec.sleep,
		Now:        func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
	}
}

type result struct {
	Hello string `json:"hello"`
}

func TestQuerySuccessAndAuthHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer t" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"data":{"hello":"world"}}`))
	}))
	defer srv.Close()

	var out result
	warns, err := newClient(srv.URL, &recorder{}).Query(context.Background(), "q", &out)
	if err != nil || len(warns) != 0 || out.Hello != "world" {
		t.Fatalf("out=%+v warns=%v err=%v", out, warns, err)
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"hello":"ok"}}`))
	}))
	defer srv.Close()

	rec := &recorder{}
	var out result
	if _, err := newClient(srv.URL, rec).Query(context.Background(), "q", &out); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2", calls.Load())
	}
	if rec.total() < 30*time.Second {
		t.Errorf("slept %v, want at least the 30s Retry-After", rec.total())
	}
}

func TestSecondaryLimitWithoutHeaderWaitsAMinute(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"You have exceeded a secondary rate limit."}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"hello":"ok"}}`))
	}))
	defer srv.Close()

	rec := &recorder{}
	var out result
	if _, err := newClient(srv.URL, rec).Query(context.Background(), "q", &out); err != nil {
		t.Fatal(err)
	}
	if rec.total() < time.Minute {
		t.Errorf("slept %v, want at least a minute", rec.total())
	}
}

func TestPlain403IsNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Resource not accessible"}`))
	}))
	defer srv.Close()

	var out result
	_, err := newClient(srv.URL, &recorder{}).Query(context.Background(), "q", &out)
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 403 {
		t.Fatalf("err = %v, want HTTPError 403", err)
	}
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want 1", calls.Load())
	}
}

func TestUnauthorizedFailsFast(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := newClient(srv.URL, &recorder{})
	var out result
	if _, err := c.Query(context.Background(), "q", &out); err == nil {
		t.Fatal("want error")
	}
	if c.Requests != 1 {
		t.Errorf("requests = %d, want 1", c.Requests)
	}
}

func TestServerErrorsRetryThenGiveUp(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	c := newClient(srv.URL, &recorder{})
	c.MaxRetries = 2
	var out result
	_, err := c.Query(context.Background(), "q", &out)
	if err == nil || !strings.Contains(err.Error(), "giving up") {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d, want 3 (1 try + 2 retries)", calls.Load())
	}
}

func TestLongRateLimitWindowIsReportedNotSlept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	rec := &recorder{}
	c := newClient(srv.URL, rec)
	c.MaxWait = 5 * time.Minute
	var out result
	_, err := c.Query(context.Background(), "q", &out)
	if err == nil || !strings.Contains(err.Error(), "longer than the allowed") {
		t.Fatalf("err = %v", err)
	}
	if len(rec.slept) != 0 {
		t.Errorf("slept %v, want no sleeping", rec.slept)
	}
}

func TestPartialErrorsBecomeWarnings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"hello":"x"},"errors":[{"type":"NOT_FOUND","message":"Could not resolve repo"}]}`))
	}))
	defer srv.Close()

	var out result
	warns, err := newClient(srv.URL, &recorder{}).Query(context.Background(), "q", &out)
	if err != nil || len(warns) != 1 || !strings.Contains(warns[0], "Could not resolve") {
		t.Fatalf("warns=%v err=%v", warns, err)
	}
}

func TestErrorsWithoutDataFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"Parse error"}]}`))
	}))
	defer srv.Close()
	var out result
	if _, err := newClient(srv.URL, &recorder{}).Query(context.Background(), "q", &out); err == nil ||
		!strings.Contains(err.Error(), "Parse error") {
		t.Fatalf("err = %v", err)
	}
}

func TestCacheAvoidsSecondRequestAndExpires(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"data":{"hello":"cached"}}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newClient(srv.URL, &recorder{})
	c.Cache = &Cache{Dir: t.TempDir(), TTL: time.Hour, Now: func() time.Time { return now }}

	for i := 0; i < 2; i++ {
		var out result
		if _, err := c.Query(context.Background(), "same query", &out); err != nil || out.Hello != "cached" {
			t.Fatalf("out=%+v err=%v", out, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1 (second answer from cache)", calls.Load())
	}

	now = now.Add(2 * time.Hour)
	var out result
	if _, err := c.Query(context.Background(), "same query", &out); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 after TTL expiry", calls.Load())
	}

	if _, err := c.Query(context.Background(), "different query", &out); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d, want 3 for a different query", calls.Load())
	}
}

func TestExhaustedBudgetBlocksUntilReset(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	reset := now.Add(90 * time.Second)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"hello":"x","rateLimit":{"cost":1,"remaining":0,"resetAt":"` + reset.Format(time.RFC3339) + `"}}}`))
	}))
	defer srv.Close()

	rec := &recorder{}
	c := newClient(srv.URL, rec)
	c.Now = func() time.Time { return now }
	var out result
	if _, err := c.Query(context.Background(), "one", &out); err != nil {
		t.Fatal(err)
	}
	if len(rec.slept) != 0 && rec.total() != 0 {
		t.Fatalf("first request slept %v", rec.slept)
	}
	if _, err := c.Query(context.Background(), "two", &out); err != nil {
		t.Fatal(err)
	}
	if rec.total() != 90*time.Second {
		t.Errorf("slept %v before second request, want 90s until reset", rec.total())
	}
}

func TestMinIntervalSpacesRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"hello":"x"}}`))
	}))
	defer srv.Close()

	rec := &recorder{}
	c := newClient(srv.URL, rec)
	c.MinInterval = 2 * time.Second
	var out result
	for _, q := range []string{"a", "b"} {
		if _, err := c.Query(context.Background(), q, &out); err != nil {
			t.Fatal(err)
		}
	}
	if rec.total() != 2*time.Second {
		t.Errorf("slept %v, want 2s between the two requests", rec.total())
	}
}

func TestContextCancelStopsWaiting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := newClient(srv.URL, &recorder{})
	c.Sleep = func(ctx context.Context, d time.Duration) error { return context.Canceled }
	var out result
	if _, err := c.Query(context.Background(), "q", &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestCacheIgnoresCorruptFile(t *testing.T) {
	c := &Cache{Dir: t.TempDir(), TTL: time.Hour}
	if err := c.Put("k", []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if body, ok := c.Get("k"); !ok || string(body) != `{"a":1}` {
		t.Fatalf("Get = %q, %v", body, ok)
	}
	if err := osWriteFile(c.path("k"), []byte("not json")); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("k"); ok {
		t.Error("corrupt cache entry was accepted")
	}
}

func osWriteFile(path string, b []byte) error { return os.WriteFile(path, b, 0o644) }
