package store

import (
	"context"
	"database/sql"
	"errors"
)

// Agent is a row of the agents table. The key itself is never stored, only its
// hash, so it cannot be returned here.
//
// LastSeen is empty when the agent has never checked in.
type Agent struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	LastSeen  string `json:"last_seen"`
	CreatedAt string `json:"created_at"`
}

// CreateAgent inserts an agent and returns its new id. It stores only the
// SHA-256 hash of the key.
func (s *Store) CreateAgent(ctx context.Context, name, keyHash string) (int64, error) {
	// Check the name first so the API can return a clear 409 instead of the
	// driver's raw UNIQUE constraint error.
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM agents WHERE name = ?`, name).Scan(&exists)
	switch {
	case err == nil:
		return 0, ErrConflict
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}

	res, err := s.db.ExecContext(ctx,
		`INSERT INTO agents (name, key_hash, created_at) VALUES (?, ?, ?)`,
		name, keyHash, nowUTC())
	if err != nil {
		return 0, err
	}

	return res.LastInsertId()
}

// GetAgentByKeyHash finds the agent that owns a key, given the hash of that
// key. This is how every agent request identifies itself.
func (s *Store) GetAgentByKeyHash(ctx context.Context, keyHash string) (Agent, error) {
	var a Agent
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, COALESCE(last_seen, ''), created_at
		FROM agents
		WHERE key_hash = ?`, keyHash).
		Scan(&a.ID, &a.Name, &a.LastSeen, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, err
	}

	return a, nil
}

// AgentExists reports whether an agent id exists.
func (s *Store) AgentExists(ctx context.Context, id int64) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM agents WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return true, nil
}

// ListAgents returns every agent, oldest first.
func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, COALESCE(last_seen, ''), created_at
		FROM agents
		ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	agents := []Agent{}
	for rows.Next() {
		var a Agent
		if err := rows.Scan(&a.ID, &a.Name, &a.LastSeen, &a.CreatedAt); err != nil {
			return nil, err
		}
		agents = append(agents, a)
	}

	return agents, rows.Err()
}

// TouchAgent stores the current time as the agent's last_seen.
func (s *Store) TouchAgent(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET last_seen = ? WHERE id = ?`, nowUTC(), id)
	if err != nil {
		return err
	}

	return mustAffectOne(res)
}

// DeleteAgent deletes an agent. Its assignments and results are removed by the
// ON DELETE CASCADE rules.
func (s *Store) DeleteAgent(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE id = ?`, id)
	if err != nil {
		return err
	}

	return mustAffectOne(res)
}
