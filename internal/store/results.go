package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
)

// CheckAssignedToAgent reports whether a check is assigned to an agent. The
// agent API uses it to reject results for checks the agent does not run.
func (s *Store) CheckAssignedToAgent(ctx context.Context, checkID, agentID int64) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM assignments WHERE check_id = ? AND agent_id = ?`,
		checkID, agentID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return true, nil
}

// InsertResult stores one result reported by one agent.
//
// The agent is passed separately because it comes from the bearer key, not
// from the request body.
func (s *Store) InsertResult(ctx context.Context, agentID int64, r model.Result) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO results (check_id, agent_id, checked_at, ok, status_code, latency_ms, error)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.CheckID, agentID, r.CheckedAt, r.OK, r.StatusCode, r.LatencyMS, r.Error)
	return err
}
