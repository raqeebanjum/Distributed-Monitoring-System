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
