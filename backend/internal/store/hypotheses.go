package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Hipóteses geradas a partir do código e as gerações (cada pedido à IA). O conteúdo é do pacote
// hypothesis; aqui fica só o registro.
const hypothesisSchema = `
CREATE TABLE IF NOT EXISTS hypotheses (
  id            TEXT PRIMARY KEY,
  scenario_id   TEXT NOT NULL,
  generation_id TEXT NOT NULL,
  status        TEXT NOT NULL,
  data          TEXT NOT NULL,
  created_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS hypotheses_scenario ON hypotheses(scenario_id, created_at);
CREATE TABLE IF NOT EXISTS hypothesis_generations (
  id          TEXT PRIMARY KEY,
  scenario_id TEXT NOT NULL,
  status      TEXT NOT NULL,
  data        TEXT NOT NULL,
  created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS hypothesis_generations_scenario ON hypothesis_generations(scenario_id, created_at);
CREATE TABLE IF NOT EXISTS run_hypothesis (
  run_id        TEXT PRIMARY KEY,
  hypothesis_id TEXT NOT NULL
);
`

// SaveHypothesis grava (ou substitui) uma hipótese; v é serializado como JSON.
func (s *Store) SaveHypothesis(ctx context.Context, id, scenarioID, generationID, status string, createdAt time.Time, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO hypotheses (id, scenario_id, generation_id, status, data, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET status = excluded.status, data = excluded.data`,
		id, scenarioID, generationID, status, string(data), ts(createdAt))
	return err
}

// Hypothesis lê uma hipótese em v.
func (s *Store) Hypothesis(ctx context.Context, id string, v any) error {
	return s.readJSON(ctx, `SELECT data FROM hypotheses WHERE id = ?`, id, v)
}

// Hypotheses devolve o JSON das hipóteses mais recentes. Filtros vazios não filtram.
func (s *Store) Hypotheses(ctx context.Context, scenarioID, generationID, status string, limit int) ([]json.RawMessage, error) {
	q, args := `SELECT data FROM hypotheses WHERE 1=1`, []any{}
	if scenarioID != "" {
		q, args = q+` AND scenario_id = ?`, append(args, scenarioID)
	}
	if generationID != "" {
		q, args = q+` AND generation_id = ?`, append(args, generationID)
	}
	if status != "" {
		q, args = q+` AND status = ?`, append(args, status)
	}
	return s.listJSON(ctx, q+` ORDER BY created_at DESC, id LIMIT ?`, append(args, limit)...)
}

// SaveHypothesisGeneration grava (ou substitui) uma geração de hipóteses.
func (s *Store) SaveHypothesisGeneration(ctx context.Context, id, scenarioID, status string, createdAt time.Time, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO hypothesis_generations (id, scenario_id, status, data, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET status = excluded.status, data = excluded.data`,
		id, scenarioID, status, string(data), ts(createdAt))
	return err
}

// HypothesisGeneration lê uma geração em v.
func (s *Store) HypothesisGeneration(ctx context.Context, id string, v any) error {
	return s.readJSON(ctx, `SELECT data FROM hypothesis_generations WHERE id = ?`, id, v)
}

// HypothesisGenerations devolve o JSON das gerações mais recentes (filtros vazios não filtram).
func (s *Store) HypothesisGenerations(ctx context.Context, scenarioID, status string, limit int) ([]json.RawMessage, error) {
	q, args := `SELECT data FROM hypothesis_generations WHERE 1=1`, []any{}
	if scenarioID != "" {
		q, args = q+` AND scenario_id = ?`, append(args, scenarioID)
	}
	if status != "" {
		q, args = q+` AND status = ?`, append(args, status)
	}
	return s.listJSON(ctx, q+` ORDER BY created_at DESC LIMIT ?`, append(args, limit)...)
}

// TagHypothesisRun registra que a execução é de um experimento de hipótese.
func (s *Store) TagHypothesisRun(ctx context.Context, runID, hypothesisID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO run_hypothesis (run_id, hypothesis_id) VALUES (?, ?)`, runID, hypothesisID)
	return err
}

// HypothesisOfRun devolve a hipótese de uma execução ("" para as demais).
func (s *Store) HypothesisOfRun(ctx context.Context, runID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT hypothesis_id FROM run_hypothesis WHERE run_id = ?`, runID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Store) readJSON(ctx context.Context, q, id string, v any) error {
	var data string
	err := s.db.QueryRowContext(ctx, q, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(data), v)
}

func (s *Store) listJSON(ctx context.Context, q string, args ...any) ([]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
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
