// Package checker runs one HTTP check and reports what it saw.
package checker

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Result is what one check saw. It is not model.Result: the checker does not
// know the check id or the time, so those are left for the agent to fill in.
type Result struct {
	OK         bool  // true when the status code matched the expected one
	StatusCode int   // 0 when no response was received at all
	LatencyMS  int64 // milliseconds from request start to response headers
	Error      string
}

// Checker holds one http.Client with a fixed timeout.
type Checker struct {
	client *http.Client
}

// New returns a Checker that gives up after timeout.
//
// Every check has its own timeout, so the agent creates one Checker per check
// and reuses it for every run. An http.Client is safe to reuse concurrently.
func New(timeout time.Duration) *Checker {
	return &Checker{
		client: &http.Client{
			Timeout: timeout,
			// via holds the requests already made, oldest first: the original
			// request plus one per redirect. After five redirects it has six
			// entries, so this refuses the sixth redirect and keeps the chain
			// at five instead of looping forever.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 5 {
					return errors.New("too many redirects")
				}
				return nil
			},
		},
	}
}

// Check runs one GET request against rawURL and compares the status code with
// expectedStatus. There are three outcomes:
//
//   - matching status: OK is true
//   - non-matching status: OK is false and Error is empty
//   - no response: OK is false and Error says why (for example "timeout")
func (c *Checker) Check(ctx context.Context, rawURL string, expectedStatus int) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{Error: errorText(err)}
	}

	start := time.Now()
	resp, err := c.client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return Result{LatencyMS: latency, Error: errorText(err)}
	}
	// Always close the body. Otherwise the underlying connection is never
	// returned to the pool, which is a slow memory and socket leak.
	defer resp.Body.Close()

	return Result{
		OK:         resp.StatusCode == expectedStatus,
		StatusCode: resp.StatusCode,
		LatencyMS:  latency,
	}
}

// errorText turns Go's long network errors into something short enough for a
// dashboard cell, such as "timeout" or "no such host".
func errorText(err error) string {
	// net/http wraps every request error in *url.Error, which prefixes the
	// error with the method and URL. Strip that prefix; we show the URL anyway.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "no such host"
	}

	return err.Error()
}
