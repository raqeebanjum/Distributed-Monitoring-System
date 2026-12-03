// Package scheduler decides whether each check is up, down or unknown, and
// runs the hourly cleanup of old results.
package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

// The three states a check can have.
const (
	StatusUnknown = "unknown"
	StatusUp      = "up"
	StatusDown    = "down"
)

// OnlineWindow is how recently an agent must have checked in to be online.
const OnlineWindow = 90 * time.Second

// resultRetention is how long results are kept before the hourly cleanup.
const resultRetention = 7 * 24 * time.Hour

// Notifier receives alerts for state changes. internal/notifier implements it;
// tests can use a small fake.
type Notifier interface {
	Notify(checkName, status string, at time.Time)
}

// Scheduler recomputes check state and cleans up old results.
type Scheduler struct {
	store    *store.Store
	notifier Notifier

	// A state update is a read-modify-write. This mutex serialises them, so
	// two results for the same check arriving together cannot interleave and
	// save a verdict based on stale input. The data is small, so one lock is
	// plenty.
	mu sync.Mutex
}

// New returns a Scheduler that reads and writes through st and alerts n on
// up/down changes. n may be nil.
func New(st *store.Store, n Notifier) *Scheduler {
	return &Scheduler{store: st, notifier: n}
}

// AfterResult recomputes one check's state. The API calls it after every
// stored result, for that check only.
func (s *Scheduler) AfterResult(ctx context.Context, checkID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	check, err := s.store.GetCheck(ctx, checkID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted while the result was in flight
	}
	if err != nil {
		return err
	}

	// A check with no stored state is unknown until its first good result.
	current := store.CheckState{Status: StatusUnknown}
	stored, err := s.store.GetCheckState(ctx, checkID)
	switch {
	case err == nil:
		current = stored
	case !errors.Is(err, store.ErrNotFound):
		return err
	}

	snapshots, err := s.store.AgentSnapshots(ctx, checkID)
	if err != nil {
		return err
	}

	now := time.Now()
	next := Evaluate(current.Status, now, check.IntervalSeconds, snapshots)
	if next == current.Status {
		return nil
	}

	if err := s.store.SetCheckState(ctx, checkID, next, now.UTC().Format(time.RFC3339)); err != nil {
		return err
	}

	slog.Info("check state changed",
		"check_id", checkID,
		"from", current.Status,
		"to", next)

	// Only real up/down flips alert, so first discovery (unknown -> up) and
	// an initial failure do not wake anyone up.
	if s.notifier != nil && isAlertTransition(current.Status, next) {
		s.notifier.Notify(check.Name, next, now)
	}

	return nil
}

// isAlertTransition reports the two changes that deserve a webhook.
func isAlertTransition(from, to string) bool {
	return (from == StatusUp && to == StatusDown) ||
		(from == StatusDown && to == StatusUp)
}

// Evaluate returns the state a check should have.
//
// current is returned unchanged when there is fresh evidence but it is not
// strong enough to move the state, for example a single failed result from an
// agent whose previous result was good.
func Evaluate(current string, now time.Time, intervalSeconds int, agents []store.AgentSnapshot) string {
	if current == "" {
		current = StatusUnknown
	}

	// A result is fresh if it is newer than two check intervals.
	maxAge := 2 * time.Duration(intervalSeconds) * time.Second

	fresh := make([]store.AgentSnapshot, 0, len(agents))
	for _, a := range agents {
		if now.Sub(a.LatestAt) < maxAge {
			fresh = append(fresh, a)
		}
	}

	if len(fresh) == 0 {
		return StatusUnknown
	}

	// One fresh agent with a good latest result is enough to call it up.
	for _, a := range fresh {
		if a.LatestOK {
			return StatusUp
		}
	}

	// Every fresh latest result failed, but an agent only counts as failing
	// after two failures in a row. If any fresh agent has just one failure,
	// the evidence is not strong enough yet.
	for _, a := range fresh {
		if !(a.HasPrev && !a.PrevOK) {
			return current
		}
	}

	return StatusDown
}

// Online reports whether lastSeen is within OnlineWindow of now.
func Online(lastSeen string, now time.Time) bool {
	if lastSeen == "" {
		return false
	}

	t, err := time.Parse(time.RFC3339, lastSeen)
	if err != nil {
		return false
	}

	return now.Sub(t) < OnlineWindow
}

// CleanupLoop deletes results older than seven days, at startup and then once
// an hour, until ctx is cancelled.
func (s *Scheduler) CleanupLoop(ctx context.Context) {
	s.cleanup(ctx)

	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.cleanup(ctx)
		}
	}
}

func (s *Scheduler) cleanup(ctx context.Context) {
	cutoff := time.Now().UTC().Add(-resultRetention).Format(time.RFC3339)

	n, err := s.store.DeleteResultsBefore(ctx, cutoff)
	if err != nil {
		slog.Error("delete old results", "err", err)
		return
	}
	if n > 0 {
		slog.Info("deleted old results", "count", n)
	}
}
