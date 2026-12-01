package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
)

// Check is a full row of the checks table.
//
// It embeds model.Check, so the six fields an agent sees are defined in one
// place and promoted here (c.ID works). When this struct is turned into JSON,
// encoding/json flattens the embedded fields, so the output still has "id",
// "name", "url" and so on at the top level.
type Check struct {
	model.Check
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
}

// CheckWithState is a check plus the server's current verdict and the agents
// it is assigned to, which is what GET /api/checks returns.
type CheckWithState struct {
	Check
	State    string  `json:"state"`
	AgentIDs []int64 `json:"agent_ids"`
}

// CreateCheck inserts a check and returns its new id.
func (s *Store) CreateCheck(ctx context.Context, c Check) (int64, error) {
	if c.CreatedAt == "" {
		c.CreatedAt = nowUTC()
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO checks (name, url, interval_seconds, timeout_seconds, expected_status, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.Name, c.URL, c.IntervalSeconds, c.TimeoutSeconds, c.ExpectedStatus, c.Enabled, c.CreatedAt)
	if err != nil {
		return 0, err
	}

	return res.LastInsertId()
}

// GetCheck returns one check, or ErrNotFound.
func (s *Store) GetCheck(ctx context.Context, id int64) (Check, error) {
	var c Check
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, url, interval_seconds, timeout_seconds, expected_status, enabled, created_at
		FROM checks
		WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.URL, &c.IntervalSeconds, &c.TimeoutSeconds,
			&c.ExpectedStatus, &c.Enabled, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, ErrNotFound
	}
	if err != nil {
		return Check{}, err
	}

	return c, nil
}

// UpdateCheck replaces every editable field of a check.
func (s *Store) UpdateCheck(ctx context.Context, c Check) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE checks
		SET name = ?, url = ?, interval_seconds = ?, timeout_seconds = ?,
		    expected_status = ?, enabled = ?
		WHERE id = ?`,
		c.Name, c.URL, c.IntervalSeconds, c.TimeoutSeconds,
		c.ExpectedStatus, c.Enabled, c.ID)
	if err != nil {
		return err
	}

	return mustAffectOne(res)
}

// DeleteCheck deletes a check. Assignments, results and state are removed by
// the ON DELETE CASCADE rules.
func (s *Store) DeleteCheck(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM checks WHERE id = ?`, id)
	if err != nil {
		return err
	}

	return mustAffectOne(res)
}

// ListChecks returns every check with its state and assigned agent ids.
func (s *Store) ListChecks(ctx context.Context) ([]CheckWithState, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, url, interval_seconds, timeout_seconds, expected_status, enabled, created_at
		FROM checks
		ORDER BY id`)
	if err != nil {
		return nil, err
	}

	checks := []CheckWithState{}
	position := map[int64]int{} // check id -> index in checks
	for rows.Next() {
		var c CheckWithState
		err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.IntervalSeconds, &c.TimeoutSeconds,
			&c.ExpectedStatus, &c.Enabled, &c.CreatedAt)
		if err != nil {
			rows.Close()
			return nil, err
		}
		c.State = "unknown"
		c.AgentIDs = []int64{}
		position[c.ID] = len(checks)
		checks = append(checks, c)
	}
	// Close (and check) the rows before the next query: there is only one
	// database connection, so an open rows loop would block it.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `
		SELECT check_id, agent_id
		FROM assignments
		ORDER BY check_id, agent_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var checkID, agentID int64
		if err := rows.Scan(&checkID, &agentID); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := position[checkID]; ok {
			checks[i].AgentIDs = append(checks[i].AgentIDs, agentID)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `SELECT check_id, status FROM check_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var checkID int64
		var status string
		if err := rows.Scan(&checkID, &status); err != nil {
			return nil, err
		}
		if i, ok := position[checkID]; ok {
			checks[i].State = status
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return checks, nil
}

// ListChecksForAgent returns the enabled checks assigned to one agent. It is
// the query behind GET /api/agent/checks.
func (s *Store) ListChecksForAgent(ctx context.Context, agentID int64) ([]model.Check, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.name, c.url, c.interval_seconds, c.timeout_seconds, c.expected_status
		FROM checks c
		JOIN assignments a ON a.check_id = c.id
		WHERE a.agent_id = ? AND c.enabled = 1
		ORDER BY c.id`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	checks := []model.Check{}
	for rows.Next() {
		var c model.Check
		err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.IntervalSeconds,
			&c.TimeoutSeconds, &c.ExpectedStatus)
		if err != nil {
			return nil, err
		}
		checks = append(checks, c)
	}

	return checks, rows.Err()
}

// SetCheckAgents replaces the set of agents a check is assigned to.
func (s *Store) SetCheckAgents(ctx context.Context, checkID int64, agentIDs []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rollback is a no-op after a successful Commit, so this is always safe.
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM assignments WHERE check_id = ?`, checkID); err != nil {
		return err
	}

	for _, agentID := range agentIDs {
		// INSERT OR IGNORE makes a duplicate id in the request harmless.
		_, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO assignments (check_id, agent_id) VALUES (?, ?)`,
			checkID, agentID)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}
