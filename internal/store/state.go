package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CheckState is the stored verdict for one check.
type CheckState struct {
	Status string
	Since  string
}

// AgentSnapshot is the newest evidence from one agent for one check: its most
// recent result and, when it has one, the result before that.
type AgentSnapshot struct {
	AgentID  int64
	LatestOK bool
	LatestAt time.Time
	PrevOK   bool
	HasPrev  bool
}

// GetCheckState returns the stored state, or ErrNotFound if the check has
// never had one (a brand new check, for example).
func (s *Store) GetCheckState(ctx context.Context, checkID int64) (CheckState, error) {
	var state CheckState
	err := s.db.QueryRowContext(ctx,
		`SELECT status, since FROM check_state WHERE check_id = ?`, checkID).
		Scan(&state.Status, &state.Since)
	if errors.Is(err, sql.ErrNoRows) {
		return CheckState{}, ErrNotFound
	}
	if err != nil {
		return CheckState{}, err
	}

	return state, nil
}

// SetCheckState inserts or replaces the state for one check.
func (s *Store) SetCheckState(ctx context.Context, checkID int64, status, since string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO check_state (check_id, status, since)
		VALUES (?, ?, ?)
		ON CONFLICT(check_id) DO UPDATE
		SET status = excluded.status, since = excluded.since`,
		checkID, status, since)

	return err
}

// AgentSnapshots returns the two most recent results of every agent currently
// assigned to the check.
//
// The ROW_NUMBER() window function numbers each agent's results from newest to
// oldest; the outer query keeps ranks 1 and 2. The result comes back ordered
// by agent id and rank, so rank 1 is always immediately followed by rank 2 for
// the same agent.
func (s *Store) AgentSnapshots(ctx context.Context, checkID int64) ([]AgentSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT agent_id, ok, checked_at, rn
		FROM (
			SELECT r.agent_id, r.ok, r.checked_at,
			       ROW_NUMBER() OVER (
			           PARTITION BY r.agent_id
			           ORDER BY r.checked_at DESC, r.id DESC
			       ) AS rn
			FROM results r
			JOIN assignments a
			  ON a.check_id = r.check_id AND a.agent_id = r.agent_id
			WHERE r.check_id = ?
		)
		WHERE rn <= 2
		ORDER BY agent_id, rn`, checkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	snapshots := []AgentSnapshot{}
	for rows.Next() {
		var agentID int64
		var ok bool
		var checkedAt string
		var rank int
		if err := rows.Scan(&agentID, &ok, &checkedAt, &rank); err != nil {
			return nil, err
		}

		at, err := time.Parse(time.RFC3339, checkedAt)
		if err != nil {
			return nil, fmt.Errorf("parse checked_at %q: %w", checkedAt, err)
		}

		if rank == 1 {
			snapshots = append(snapshots, AgentSnapshot{
				AgentID:  agentID,
				LatestOK: ok,
				LatestAt: at,
			})
			continue
		}

		if len(snapshots) > 0 {
			last := &snapshots[len(snapshots)-1]
			last.PrevOK = ok
			last.HasPrev = true
		}
	}

	return snapshots, rows.Err()
}

// DeleteResultsBefore deletes results checked before cutoff (RFC 3339) and
// returns how many rows were removed.
func (s *Store) DeleteResultsBefore(ctx context.Context, cutoff string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM results WHERE checked_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}

	return res.RowsAffected()
}
