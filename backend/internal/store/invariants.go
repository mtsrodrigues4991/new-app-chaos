package store

import (
	"context"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stepexec"
)

const invariantSchema = `
CREATE TABLE IF NOT EXISTS run_invariants (
  run_id TEXT PRIMARY KEY,
  data   TEXT NOT NULL
);
`

// InvariantOutcome é o resultado de uma avaliação de invariante.
type InvariantOutcome string

const (
	InvariantHeld         InvariantOutcome = "held"         // todos os passos responderam e passaram
	InvariantViolated     InvariantOutcome = "violated"     // uma resposta reprovou uma conferência
	InvariantInconclusive InvariantOutcome = "inconclusive" // o alvo não respondeu, ou a preparação/login falhou
)

// InvariantEval é uma avaliação: o instante (segundos desde o início da execução, quando a
// resposta chegou) e o resultado. Final marca a avaliação do fim, depois das falhas e da carga.
type InvariantEval struct {
	T       float64          `json:"t"`
	Outcome InvariantOutcome `json:"outcome"`
	Final   bool             `json:"final,omitempty"`
}

// InvariantSample é a prova de uma avaliação que não foi aprovada: os passos executados, com
// requisição e resposta.
type InvariantSample struct {
	T       float64               `json:"t"`
	Outcome InvariantOutcome      `json:"outcome"`
	Final   bool                  `json:"final,omitempty"`
	Setup   bool                  `json:"setup,omitempty"` // falhou na preparação
	Steps   []stepexec.StepResult `json:"steps"`
}

// InvariantRun é o registro de uma invariante numa execução.
type InvariantRun struct {
	ID    string                 `json:"id"`
	Name  string                 `json:"name"`
	Kind  scenario.InvariantKind `json:"kind"`
	Evals []InvariantEval        `json:"evals"`
	// Samples guarda as primeiras violações e as primeiras inconclusivas (ver invariant.MaxSamples).
	Samples []InvariantSample `json:"samples"`
}

// SaveInvariants grava as avaliações das invariantes de uma execução.
func (s *Store) SaveInvariants(ctx context.Context, runID string, rs []InvariantRun) error {
	return s.saveJSON(ctx, "run_invariants", runID, rs)
}

// Invariants devolve as avaliações (nil se a execução não tinha invariantes).
func (s *Store) Invariants(ctx context.Context, runID string) ([]InvariantRun, error) {
	var rs []InvariantRun
	_, err := s.loadJSON(ctx, "run_invariants", runID, &rs)
	return rs, err
}
