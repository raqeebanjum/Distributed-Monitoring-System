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

// LastResult is the newest result for one check, across all its agents. The
// dashboard uses it for the last-result time and latency columns.
type LastResult struct {
	CheckID   int64
	CheckedAt string
	LatencyMS int64
	OK        bool
}

// LatestResults returns the newest result for every check that has one.
func (s *Store) LatestResults(ctx context.Context) (map[int64]LastResult, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT check_id, checked_at, COALESCE(latency_ms, 0), ok
		FROM (
			SELECT check_id, checked_at, latency_ms, ok,
			       ROW_NUMBER() OVER (
			           PARTITION BY check_id
			           ORDER BY checked_at DESC, id DESC
			       ) AS rn
			FROM results
		)
		WHERE rn = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	latest := map[int64]LastResult{}
	for rows.Next() {
		var lr LastResult
		if err := rows.Scan(&lr.CheckID, &lr.CheckedAt, &lr.LatencyMS, &lr.OK); err != nil {
			return nil, err
		}
		latest[lr.CheckID] = lr
	}

	return latest, rows.Err()
}
