package github

import (
	"errors"
	"testing"
	"time"
)

func TestWatchRetryUsesGHHTTPFormatsAndRateLimitBackoff(t *testing.T) {
	cases := []struct {
		message string
		delay   time.Duration
		retry   bool
	}{
		{"HTTP 502: 502 Bad Gateway (https://api.github.com/graphql)", 0, true},
		{"gh: Bad Gateway (HTTP 502)", 0, true},
		{"gh: API rate limit exceeded (HTTP 403)", time.Minute, true},
		{"gh: Too Many Requests (HTTP 429)", time.Minute, true},
		{"gh: Forbidden (HTTP 403)", 0, false},
	}
	for _, tt := range cases {
		client := withCalls(t, call{
			args: []string{"pr", "view"}, stderr: tt.message, err: errors.New("exit status 1"),
		})
		_, err := client.execute(t.Context(), "pr", "view")
		if delay, retry := RetryDelay(err); delay != tt.delay || retry != tt.retry {
			t.Errorf("%q gives delay %v and retry %t", tt.message, delay, retry)
		}
	}
}
