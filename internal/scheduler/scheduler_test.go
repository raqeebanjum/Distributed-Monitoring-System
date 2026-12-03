package scheduler

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

func TestEvaluate(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// snap builds one agent's two most recent results as seen at "now".
	snap := func(latestOK bool, age time.Duration, prevOK, hasPrev bool) store.AgentSnapshot {
		return store.AgentSnapshot{
			LatestOK: latestOK,
			LatestAt: now.Add(-age),
			PrevOK:   prevOK,
			HasPrev:  hasPrev,
		}
	}

	tests := []struct {
		name    string
		current string
		agents  []store.AgentSnapshot
		want    string
	}{
		{
			name:    "no results at all",
			current: StatusUp,
			want:    StatusUnknown,
		},
		{
			name:    "all results stale",
			current: StatusUp,
			agents:  []store.AgentSnapshot{snap(true, 3*time.Minute, false, false)},
			want:    StatusUnknown,
		},
		{
			name:    "exactly two intervals old is stale",
			current: StatusUp,
			agents:  []store.AgentSnapshot{snap(true, 2*time.Minute, false, false)},
			want:    StatusUnknown,
		},
		{
			name:    "just inside two intervals is fresh",
			current: StatusUp,
			agents:  []store.AgentSnapshot{snap(false, 119*time.Second, false, true)},
			want:    StatusDown,
		},
		{
			name:    "all agents failing",
			current: StatusUp,
			agents: []store.AgentSnapshot{
				snap(false, 10*time.Second, false, true),
				snap(false, 20*time.Second, false, true),
			},
			want: StatusDown,
		},
		{
			name:    "one agent succeeding",
			current: StatusDown,
			agents: []store.AgentSnapshot{
				snap(false, 10*time.Second, false, true),
				snap(true, 10*time.Second, false, false),
			},
			want: StatusUp,
		},
		{
			name:    "fresh success beats a stale failure",
			current: StatusDown,
			agents: []store.AgentSnapshot{
				snap(true, 10*time.Second, false, false),
				snap(false, 3*time.Minute, false, true),
			},
			want: StatusUp,
		},
		{
			name:    "stale success does not save a fresh failure",
			current: StatusUp,
			agents: []store.AgentSnapshot{
				snap(false, 10*time.Second, false, true),
				snap(true, 3*time.Minute, false, false),
			},
			want: StatusDown,
		},
		{
			name:    "single blip keeps the state",
			current: StatusUp,
			agents:  []store.AgentSnapshot{snap(false, 10*time.Second, true, true)},
			want:    StatusUp,
		},
		{
			name:    "first failure from unknown stays unknown",
			current: StatusUnknown,
			agents:  []store.AgentSnapshot{snap(false, 10*time.Second, false, false)},
			want:    StatusUnknown,
		},
		{
			name:    "first success is up",
			current: StatusUnknown,
			agents:  []store.AgentSnapshot{snap(true, 10*time.Second, false, false)},
			want:    StatusUp,
		},
		{
			name:    "a failing agent plus a blip keeps up",
			current: StatusUp,
			agents: []store.AgentSnapshot{
				snap(false, 10*time.Second, false, true),
				snap(false, 10*time.Second, true, true),
			},
			want: StatusUp,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Evaluate(tc.current, now, 60, tc.agents); got != tc.want {
				t.Errorf("Evaluate() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOnline(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		lastSeen string
		want     bool
	}{
		{"never seen", "", false},
		{"recent", now.Add(-30 * time.Second).Format(time.RFC3339), true},
		{"too old", now.Add(-2 * time.Minute).Format(time.RFC3339), false},
		{"invalid", "not a timestamp", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Online(tc.lastSeen, now); got != tc.want {
				t.Errorf("Online() = %v, want %v", got, tc.want)
			}
		})
	}
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	return st
}

type notification struct {
	name   string
	status string
	at     time.Time
}

// fakeNotifier records calls instead of sending them. The scheduler calls it
// synchronously, so the test can check the slice right away.
type fakeNotifier struct {
	calls []notification
}

func (f *fakeNotifier) Notify(name, status string, at time.Time) {
	f.calls = append(f.calls, notification{name: name, status: status, at: at})
}

// TestAfterResultTransitions checks the whole Phase 4 rule against a real
// database: up, one blip, down after two failures, up again after a success.
func TestAfterResultTransitions(t *testing.T) {
	st := openTestStore(t)
	notif := &fakeNotifier{}
	sched := New(st, notif)
	ctx := context.Background()

	checkID, err := st.CreateCheck(ctx, store.Check{
		Check: model.Check{
			Name:            "example",
			URL:             "http://example.com",
			IntervalSeconds: 60,
			TimeoutSeconds:  10,
			ExpectedStatus:  200,
		},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("create check: %v", err)
	}

	agentID, err := st.CreateAgent(ctx, "home", "hash-of-key")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if err := st.SetCheckAgents(ctx, checkID, []int64{agentID}); err != nil {
		t.Fatalf("assign agent: %v", err)
	}

	if _, err := st.GetCheckState(ctx, checkID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("initial state error = %v, want ErrNotFound", err)
	}

	report := func(ok bool) string {
		t.Helper()

		err := st.InsertResult(ctx, agentID, model.Result{
			CheckID:    checkID,
			CheckedAt:  time.Now().UTC().Format(time.RFC3339),
			OK:         ok,
			StatusCode: 200,
		})
		if err != nil {
			t.Fatalf("insert result: %v", err)
		}
		if err := sched.AfterResult(ctx, checkID); err != nil {
			t.Fatalf("AfterResult: %v", err)
		}

		state, err := st.GetCheckState(ctx, checkID)
		if errors.Is(err, store.ErrNotFound) {
			return StatusUnknown
		}
		if err != nil {
			t.Fatalf("get state: %v", err)
		}

		return state.Status
	}

	steps := []struct {
		name       string
		ok         bool
		want       string
		wantAlerts int
	}{
		{"first success", true, StatusUp, 0},
		{"one failure is a blip", false, StatusUp, 0},
		{"second failure goes down", false, StatusDown, 1},
		{"success goes up again", true, StatusUp, 2},
	}

	for _, step := range steps {
		if got := report(step.ok); got != step.want {
			t.Errorf("%s: state = %q, want %q", step.name, got, step.want)
		}
		if len(notif.calls) != step.wantAlerts {
			t.Errorf("%s: alerts = %d, want %d", step.name, len(notif.calls), step.wantAlerts)
		}
	}

	if len(notif.calls) != 2 {
		t.Fatalf("alerts = %+v, want exactly two", notif.calls)
	}
	if notif.calls[0].name != "example" || notif.calls[0].status != StatusDown {
		t.Errorf("first alert = %+v, want down for example", notif.calls[0])
	}
	if notif.calls[1].status != StatusUp {
		t.Errorf("second alert = %+v, want up", notif.calls[1])
	}
}
