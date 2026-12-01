package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/checker"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
)

// apiTimeout bounds one request to the server.
const apiTimeout = 10 * time.Second

// runningCheck is the bookkeeping for one check goroutine.
type runningCheck struct {
	check  model.Check
	cancel context.CancelFunc
}

// agent polls the server, keeps one goroutine per check, and posts results.
type agent struct {
	serverURL string
	key       string
	pollEvery time.Duration
	client    *http.Client
	log       *slog.Logger

	// mu guards running, because polls (which change it) and the shutdown
	// path can touch it. The check goroutines themselves never lock it.
	mu      sync.Mutex
	running map[int64]*runningCheck
	wg      sync.WaitGroup
}

func newAgent(serverURL, key string, pollEvery time.Duration, log *slog.Logger) *agent {
	return &agent{
		serverURL: strings.TrimRight(serverURL, "/"),
		key:       key,
		pollEvery: pollEvery,
		client:    &http.Client{Timeout: apiTimeout},
		log:       log,
		running:   map[int64]*runningCheck{},
	}
}

// run polls until ctx is cancelled, then waits for the check goroutines.
func (a *agent) run(ctx context.Context) {
	a.log.Info("agent starting",
		"version", version,
		"server", a.serverURL,
		"poll_seconds", int(a.pollEvery.Seconds()))

	a.poll(ctx)

	ticker := time.NewTicker(a.pollEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			a.log.Info("agent stopping")
			// Every check goroutine inherits the cancelled context and exits
			// by itself; waiting here makes the shutdown clean.
			a.wg.Wait()
			return
		case <-ticker.C:
			a.poll(ctx)
		}
	}
}

// poll fetches the checks, applies any changes, and sends a heartbeat. A
// failed poll leaves the currently running checks untouched.
func (a *agent) poll(ctx context.Context) {
	checks, err := a.fetchChecks(ctx)
	if err != nil {
		a.log.Error("fetch checks failed", "err", err)
	} else {
		a.log.Debug("polled checks", "count", len(checks))
		a.reconcile(ctx, checks)
	}

	if err := a.heartbeat(ctx); err != nil {
		a.log.Error("heartbeat failed", "err", err)
	}
}

// reconcile starts, restarts and stops check goroutines so they match the
// checks the server just sent.
func (a *agent) reconcile(ctx context.Context, checks []model.Check) {
	a.mu.Lock()
	defer a.mu.Unlock()

	wanted := make(map[int64]bool, len(checks))
	for _, c := range checks {
		wanted[c.ID] = true

		rc, isRunning := a.running[c.ID]
		if isRunning && rc.check == c {
			continue // nothing changed
		}
		if isRunning {
			a.log.Info("check changed, restarting", "id", c.ID, "name", c.Name)
			a.stopLocked(c.ID)
		}

		// The child context lets us stop just this check without stopping
		// the whole agent.
		checkCtx, cancel := context.WithCancel(ctx)
		a.running[c.ID] = &runningCheck{check: c, cancel: cancel}
		a.wg.Add(1)
		go a.runCheck(checkCtx, c)
	}

	// Deleting from a map while ranging over it is allowed in Go.
	for id, rc := range a.running {
		if !wanted[id] {
			a.log.Info("check no longer assigned, stopping", "id", id, "name", rc.check.Name)
			a.stopLocked(id)
		}
	}
}

// stopLocked cancels and forgets a check. The caller must hold a.mu.
func (a *agent) stopLocked(id int64) {
	rc, ok := a.running[id]
	if !ok {
		return
	}

	rc.cancel()
	delete(a.running, id)
}

// runCheck runs one check immediately and then on its interval until its
// context is cancelled.
func (a *agent) runCheck(ctx context.Context, c model.Check) {
	defer a.wg.Done()

	interval := time.Duration(c.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}
	timeout := time.Duration(c.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	// One Checker per check: the timeout is fixed for the life of the check,
	// and reusing its http.Client keeps connections warm between runs.
	chk := checker.New(timeout)

	a.log.Info("check started", "id", c.ID, "name", c.Name, "every_seconds", int(interval.Seconds()))

	a.runOnce(ctx, c, chk)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			a.log.Info("check stopped", "id", c.ID, "name", c.Name)
			return
		case <-ticker.C:
			a.runOnce(ctx, c, chk)
		}
	}
}

// runOnce runs the check and posts the result. A failed post is logged and
// dropped; v0.1 does not buffer results.
func (a *agent) runOnce(ctx context.Context, c model.Check, chk *checker.Checker) {
	result := chk.Check(ctx, c.URL, c.ExpectedStatus)
	if ctx.Err() != nil {
		return // shutting down; do not report a half-finished check
	}

	res := model.Result{
		CheckID:    c.ID,
		CheckedAt:  time.Now().UTC().Format(time.RFC3339),
		OK:         result.OK,
		StatusCode: result.StatusCode,
		LatencyMS:  result.LatencyMS,
		Error:      result.Error,
	}

	if err := a.postResult(ctx, res); err != nil {
		a.log.Error("post result failed", "check_id", c.ID, "err", err)
		return
	}

	a.log.Info("result reported",
		"check_id", c.ID,
		"name", c.Name,
		"ok", result.OK,
		"status_code", result.StatusCode,
		"latency_ms", result.LatencyMS,
		"error", result.Error)
}

// fetchChecks asks the server which checks this agent should run.
func (a *agent) fetchChecks(ctx context.Context) ([]model.Check, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.serverURL+"/api/agent/checks", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.key)

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, responseError("GET /api/agent/checks", resp)
	}

	var body struct {
		Checks []model.Check `json:"checks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode checks: %w", err)
	}

	return body.Checks, nil
}

// postResult sends one result. The server answers 204, so there is no body.
func (a *agent) postResult(ctx context.Context, result model.Result) error {
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.serverURL+"/api/agent/results", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.key)

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return responseError("POST /api/agent/results", resp)
	}

	return nil
}

// heartbeat tells the server this agent is alive.
func (a *agent) heartbeat(ctx context.Context) error {
	payload := struct {
		AgentVersion string `json:"agent_version"`
	}{AgentVersion: version}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.serverURL+"/api/agent/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.key)

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return responseError("POST /api/agent/heartbeat", resp)
	}

	return nil
}

// responseError builds a short error from an unexpected response, including
// the server's JSON message when there is one (a wrong key, for example).
func responseError(what string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return fmt.Errorf("%s: %s %s", what, resp.Status, strings.TrimSpace(string(body)))
}
