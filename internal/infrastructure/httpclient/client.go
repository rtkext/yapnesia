package httpclient

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func NewNoRedirect(timeout time.Duration) http.Client {
	return http.Client{
		Timeout: timeout,
		// Do not forward credentials to a redirect target.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// RetryAfter returns the later of a valid Retry-After deadline and now plus the minimum delay.
// trimSeconds preserves whether the caller accepts padding on a numeric value.
func RetryAfter(header string, now time.Time, minimum time.Duration, trimSeconds bool) time.Time {
	delta := header
	if trimSeconds {
		delta = strings.TrimSpace(delta)
	}
	if seconds, err := strconv.ParseInt(delta, 10, 32); err == nil {
		return now.Add(max(minimum, time.Duration(seconds)*time.Second))
	}
	until := now.Add(minimum)
	if date, err := http.ParseTime(header); err == nil && date.After(until) {
		return date
	}
	return until
}
