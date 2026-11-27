package ghql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const DefaultURL = "https://api.github.com/graphql"

type Client struct {
	URL         string
	Token       string
	HTTP        *http.Client
	Cache       *Cache
	MinInterval time.Duration
	MaxRetries  int
	// longer rate-limit windows are returned as an error instead of blocking
	MaxWait time.Duration

	Sleep func(context.Context, time.Duration) error
	Now   func() time.Time

	last         time.Time
	blockedUntil time.Time
	Requests     int
}

type RateLimit struct {
	Cost      int       `json:"cost"`
	Remaining int       `json:"remaining"`
	ResetAt   time.Time `json:"resetAt"`
}

type response struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"errors"`
}

type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("github: http %d: %s", e.Status, e.Body)
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) Query(ctx context.Context, query string, out any) (warnings []string, err error) {
	if body, ok := c.Cache.Get(query); ok {
		return nil, json.Unmarshal(body, out)
	}

	var lastErr error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if err := c.throttle(ctx); err != nil {
			return nil, err
		}
		data, warns, wait, err := c.once(ctx, query)
		if err == nil {
			c.noteRateLimit(data)
			if perr := c.Cache.Put(query, data); perr != nil {
				warns = append(warns, "cache write failed: "+perr.Error())
			}
			return warns, json.Unmarshal(data, out)
		}
		lastErr = err
		if wait < 0 {
			return nil, err
		}
		if c.MaxWait > 0 && wait > c.MaxWait {
			return nil, fmt.Errorf("rate limited for %s, longer than the allowed %s: %w", wait.Round(time.Second), c.MaxWait, err)
		}
		if err := c.sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("giving up after %d retries: %w", c.MaxRetries, lastErr)
}

func (c *Client) throttle(ctx context.Context) error {
	now := c.now()
	var wait time.Duration
	if d := c.last.Add(c.MinInterval).Sub(now); d > 0 {
		wait = d
	}
	if d := c.blockedUntil.Sub(now); d > wait {
		wait = d
	}
	if c.MaxWait > 0 && wait > c.MaxWait {
		return fmt.Errorf("rate limit window of %s exceeds the allowed %s", wait.Round(time.Second), c.MaxWait)
	}
	return c.sleep(ctx, wait)
}

func (c *Client) noteRateLimit(data []byte) {
	var rl struct {
		RateLimit *RateLimit `json:"rateLimit"`
	}
	if json.Unmarshal(data, &rl) != nil || rl.RateLimit == nil {
		return
	}
	if rl.RateLimit.Remaining <= rl.RateLimit.Cost {
		c.blockedUntil = rl.RateLimit.ResetAt
	}
}

func (c *Client) once(ctx context.Context, query string) (data []byte, warns []string, wait time.Duration, err error) {
	payload, _ := json.Marshal(map[string]string{"query": query})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, -1, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "scout")

	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	c.last = c.now()
	c.Requests++
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, -1, ctx.Err()
		}
		return nil, nil, backoff(c.Requests), err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, nil, backoff(c.Requests), err
	}

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp, raw):
		return nil, nil, retryDelay(resp, c.now()), &HTTPError{resp.StatusCode, trim(raw)}
	case resp.StatusCode >= 500:
		return nil, nil, backoff(c.Requests), &HTTPError{resp.StatusCode, trim(raw)}
	default:
		return nil, nil, -1, &HTTPError{resp.StatusCode, trim(raw)}
	}

	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, nil, -1, fmt.Errorf("decode response: %w", err)
	}
	for _, e := range r.Errors {
		warns = append(warns, e.Message)
	}
	if len(r.Data) == 0 || string(r.Data) == "null" {
		if len(warns) > 0 {
			return nil, nil, -1, errors.New(strings.Join(warns, "; "))
		}
		return nil, nil, -1, errors.New("empty response")
	}
	return r.Data, warns, 0, nil
}

func isRateLimited(resp *http.Response, body []byte) bool {
	if resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return true
	}
	return strings.Contains(strings.ToLower(string(body)), "rate limit")
}

func retryDelay(resp *http.Response, now time.Time) time.Duration {
	if v := resp.Header.Get("Retry-After"); v != "" {
		if s, err := strconv.Atoi(v); err == nil && s >= 0 {
			return time.Duration(s)*time.Second + time.Second
		}
	}
	if v := resp.Header.Get("X-RateLimit-Reset"); v != "" && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if sec, err := strconv.ParseInt(v, 10, 64); err == nil {
			if d := time.Unix(sec, 0).Sub(now); d > 0 {
				return d + time.Second
			}
		}
	}
	// shortest window GitHub documents for secondary limits
	return time.Minute
}

func backoff(attempt int) time.Duration {
	base := time.Duration(1<<min(attempt, 5)) * time.Second
	return base/2 + time.Duration(rand.Int64N(int64(base/2)+1)) //nolint:gosec // jitter only
}

func trim(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
