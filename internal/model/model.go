// Package model holds the types that the server and the agent both use.
package model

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
