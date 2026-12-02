package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()

	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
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

func mustCreateCheck(t *testing.T, st *Store, name string, enabled bool) int64 {
	t.Helper()

	id, err := st.CreateCheck(context.Background(), Check{
		Check: model.Check{
			Name:            name,
			URL:             "http://example.com",
			IntervalSeconds: 60,
			TimeoutSeconds:  10,
			ExpectedStatus:  200,
		},
		Enabled: enabled,
	})
	if err != nil {
		t.Fatalf("create check %q: %v", name, err)
	}

	return id
}

// A posted result must actually reach the results table.
func TestInsertResultStoresRow(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	checkID := mustCreateCheck(t, st, "example", true)
	agentID, err := st.CreateAgent(ctx, "home", "hash-of-key")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	result := model.Result{
		CheckID:    checkID,
		CheckedAt:  "2026-01-01T12:00:00Z",
		OK:         true,
		StatusCode: 200,
		LatencyMS:  42,
	}
	if err := st.InsertResult(ctx, agentID, result); err != nil {
		t.Fatalf("insert result: %v", err)
	}

	var ok bool
	var statusCode, latencyMS int64
	err = st.db.QueryRowContext(ctx, `
		SELECT ok, status_code, latency_ms
		FROM results
		WHERE check_id = ? AND agent_id = ?`, checkID, agentID).
		Scan(&ok, &statusCode, &latencyMS)
	if err != nil {
		t.Fatalf("read result back: %v", err)
	}

	if !ok || statusCode != 200 || latencyMS != 42 {
		t.Errorf("stored result = ok:%v code:%d latency:%d, want true/200/42",
			ok, statusCode, latencyMS)
	}
}

// An agent only sees enabled checks that are assigned to it, and replacing the
// assignment removes the old one.
func TestListChecksForAgentFiltersAndReplaces(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	agentA, err := st.CreateAgent(ctx, "a", "hash-a")
	if err != nil {
		t.Fatalf("create agent a: %v", err)
	}
	agentB, err := st.CreateAgent(ctx, "b", "hash-b")
	if err != nil {
		t.Fatalf("create agent b: %v", err)
	}

	enabledID := mustCreateCheck(t, st, "enabled", true)
	disabledID := mustCreateCheck(t, st, "disabled", false)

	if err := st.SetCheckAgents(ctx, enabledID, []int64{agentA}); err != nil {
		t.Fatalf("assign enabled check: %v", err)
	}
	if err := st.SetCheckAgents(ctx, disabledID, []int64{agentA}); err != nil {
		t.Fatalf("assign disabled check: %v", err)
	}

	got, err := st.ListChecksForAgent(ctx, agentA)
	if err != nil {
		t.Fatalf("list for agent a: %v", err)
	}
	if len(got) != 1 || got[0].ID != enabledID {
		t.Errorf("agent a checks = %+v, want only the enabled check %d", got, enabledID)
	}

	// Replacing the assignment must remove agent A and add agent B.
	if err := st.SetCheckAgents(ctx, enabledID, []int64{agentB}); err != nil {
		t.Fatalf("reassign: %v", err)
	}

	got, err = st.ListChecksForAgent(ctx, agentA)
	if err != nil {
		t.Fatalf("list for agent a after reassign: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("agent a checks = %+v after reassign, want none", got)
	}

	got, err = st.ListChecksForAgent(ctx, agentB)
	if err != nil {
		t.Fatalf("list for agent b: %v", err)
	}
	if len(got) != 1 || got[0].ID != enabledID {
		t.Errorf("agent b checks = %+v, want only check %d", got, enabledID)
	}
}

// AgentSnapshots returns the two newest results per assigned agent, newest by
// checked_at and then by id, and ignores agents that are not assigned.
func TestAgentSnapshotsNewestTwoAndAssignment(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	checkID := mustCreateCheck(t, st, "example", true)
	agentID, err := st.CreateAgent(ctx, "home", "hash-home")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if err := st.SetCheckAgents(ctx, checkID, []int64{agentID}); err != nil {
		t.Fatalf("assign: %v", err)
	}

	// All three share one timestamp, so the newest is decided by id.
	at := "2026-01-01T12:00:00Z"
	for _, ok := range []bool{true, false, true} {
		if err := st.InsertResult(ctx, agentID, model.Result{
			CheckID: checkID, CheckedAt: at, OK: ok, StatusCode: 200,
		}); err != nil {
			t.Fatalf("insert result: %v", err)
		}
	}

	// Results from an agent that is not assigned must be ignored.
	otherID, err := st.CreateAgent(ctx, "other", "hash-other")
	if err != nil {
		t.Fatalf("create other agent: %v", err)
	}
	if err := st.InsertResult(ctx, otherID, model.Result{
		CheckID: checkID, CheckedAt: at, OK: false, StatusCode: 500,
	}); err != nil {
		t.Fatalf("insert other result: %v", err)
	}

	snapshots, err := st.AgentSnapshots(ctx, checkID)
	if err != nil {
		t.Fatalf("AgentSnapshots: %v", err)
	}
	if len(snapshots) != 1 {
		t.Fatalf("snapshots = %+v, want one assigned agent", snapshots)
	}

	got := snapshots[0]
	if got.AgentID != agentID || !got.LatestOK || !got.HasPrev || got.PrevOK {
		t.Errorf("snapshot = %+v, want agent %d latest ok, previous failed", got, agentID)
	}
}

func TestDeleteResultsBefore(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	checkID := mustCreateCheck(t, st, "example", true)
	agentID, err := st.CreateAgent(ctx, "home", "hash")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	for _, checkedAt := range []string{"2020-01-01T00:00:00Z", "2026-01-01T00:00:00Z"} {
		if err := st.InsertResult(ctx, agentID, model.Result{
			CheckID: checkID, CheckedAt: checkedAt, OK: true, StatusCode: 200,
		}); err != nil {
			t.Fatalf("insert result: %v", err)
		}
	}

	n, err := st.DeleteResultsBefore(ctx, "2025-01-01T00:00:00Z")
	if err != nil {
		t.Fatalf("DeleteResultsBefore: %v", err)
	}
	if n != 1 {
		t.Errorf("deleted %d rows, want 1", n)
	}

	var count int
	if err := st.db.QueryRowContext(ctx, `SELECT count(*) FROM results`).Scan(&count); err != nil {
		t.Fatalf("count results: %v", err)
	}
	if count != 1 {
		t.Errorf("remaining results = %d, want 1", count)
	}
}
