// Package model holds the types that the server and the agent both use.
package model

import (
	"errors"
	"net/url"
	"strings"
)

// Check is one URL to watch. The JSON tags match what GET /api/agent/checks
// returns, so the same struct can be used on the agent side after decoding.
type Check struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	URL             string `json:"url"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	ExpectedStatus  int    `json:"expected_status"`
}

// Defaults fills in the schema defaults for fields left at zero, so the API
// and the web form accept the same partial input.
func (c *Check) Defaults() {
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = 60
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 10
	}
	if c.ExpectedStatus == 0 {
		c.ExpectedStatus = 200
	}
}

// Validate reports the first problem that would make the check unusable. Call
// Defaults first if the optional fields may be empty.
func (c Check) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("name is required")
	}

	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("url must be an absolute http or https URL")
	}

	if c.IntervalSeconds < 1 {
		return errors.New("interval_seconds must be at least 1")
	}
	if c.TimeoutSeconds < 1 {
		return errors.New("timeout_seconds must be at least 1")
	}
	if c.ExpectedStatus < 100 || c.ExpectedStatus > 599 {
		return errors.New("expected_status must be between 100 and 599")
	}

	return nil
}

// Result is one run of one check by one agent, as posted to
// POST /api/agent/results.
//
// CheckedAt is an RFC 3339 string such as "2026-01-01T12:00:00Z" rather than a
// time.Time, because that is exactly the format the API and the database use.
// StatusCode is 0 when no response was received at all.
type Result struct {
	CheckID    int64  `json:"check_id"`
	CheckedAt  string `json:"checked_at"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error"`
}
