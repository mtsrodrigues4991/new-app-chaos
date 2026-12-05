package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Gates de release: o conteúdo é do pacote gate; aqui fica só o registro.
const gateSchema = `
CREATE TABLE IF NOT EXISTS gates (
  id         TEXT PRIMARY KEY,
  repo       TEXT NOT NULL,
  status     TEXT NOT NULL,
  data       TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS gates_repo ON gates(repo, created_at);
`

// SaveGate grava (ou substitui) um gate; v é serializado como JSON.
func (s *Store) SaveGate(ctx context.Context, id, repo, status string, createdAt time.Time, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO gates (id, repo, status, data, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET status = excluded.status, data = excluded.data`,
		id, repo, status, string(data), ts(createdAt))
	return err
}

// Gate lê um gate em v.
func (s *Store) Gate(ctx context.Context, id string, v any) error {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM gates WHERE id = ?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(data), v)
}

// Gates devolve o JSON dos gates mais recentes; repo e status vazios não filtram.
func (s *Store) Gates(ctx context.Context, repo, status string, limit int) ([]json.RawMessage, error) {
	q, args := `SELECT data FROM gates WHERE 1=1`, []any{}
	if repo != "" {
		q, args = q+` AND repo = ?`, append(args, repo)
	}
	if status != "" {
		q, args = q+` AND status = ?`, append(args, status)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(data))
	}
	return out, rows.Err()
}
