package hypothesis

import (
	"context"
	"fmt"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// FixOutcome diz o que o re-teste de uma correção mostrou sobre o sintoma da hipótese.
type FixOutcome string

const (
	// Fixed: o sintoma apareceu na versão atual (A) e sumiu na corrigida (B).
	Fixed FixOutcome = "fixed"
	// NotFixed: o sintoma continuou na versão corrigida.
	NotFixed FixOutcome = "not_fixed"
	// FixInconclusive: faltaram execuções válidas, o sintoma oscilou, ou não apareceu nem em A.
	FixInconclusive FixOutcome = "inconclusive"
)

// FixCheck é o oráculo da hipótese aplicado às duas versões do re-teste de uma correção: os
// mesmos critérios, nas execuções de A e de B do experimento A/B (sem as de aquecimento).
type FixCheck struct {
	FixID        string              `json:"fixId"`
	ExperimentID string              `json:"experimentId"`
	Outcome      FixOutcome          `json:"outcome"`
	Reason       string              `json:"reason"`
	A            oracle.Decision     `json:"a"`
	B            oracle.Decision     `json:"b"`
	TrialsA      []oracle.Evaluation `json:"trialsA"`
	TrialsB      []oracle.Evaluation `json:"trialsB"`
	CheckedAt    time.Time           `json:"checkedAt"`
}

// ScenarioFor devolve o cenário do experimento da hipótese (para o re-teste de uma correção).
func (m *Manager) ScenarioFor(ctx context.Context, id string) (scenario.Scenario, error) {
	h, err := m.Get(ctx, id)
	if err != nil {
		return scenario.Scenario{}, err
	}
	if len(h.Plan.Criteria) == 0 {
		return scenario.Scenario{}, fmt.Errorf("a hipótese não tem critérios")
	}
	return m.Derived(ctx, h)
}

// Judge aplica os critérios da hipótese às execuções do experimento A/B de uma correção,
// guarda o resultado na hipótese e devolve o desfecho e um resumo de uma linha.
func (m *Manager) Judge(ctx context.Context, id, fixID string, e experiment.Experiment) (string, string, error) {
	h, err := m.Get(ctx, id)
	if err != nil {
		return "", "", err
	}
	c := FixCheck{FixID: fixID, ExperimentID: e.ID, TrialsA: []oracle.Evaluation{}, TrialsB: []oracle.Evaluation{}, CheckedAt: time.Now().UTC()}
	for _, ar := range e.Runs {
		if ar.RunID == "" || ar.Warmup {
			continue
		}
		run, err := m.Store.GetRun(ctx, ar.RunID)
		if err != nil {
			return "", "", fmt.Errorf("lendo a execução %s: %w", ar.RunID, err)
		}
		d, err := LoadRun(ctx, m.Store, run)
		if err != nil {
			return "", "", fmt.Errorf("lendo a execução %s: %w", ar.RunID, err)
		}
		ev := oracle.Evaluate(h.Plan.Criteria, d)
		if ar.Arm == experiment.ArmB {
			c.TrialsB = append(c.TrialsB, ev)
		} else {
			c.TrialsA = append(c.TrialsA, ev)
		}
	}
	reps := h.Plan.Reps()
	c.A, c.B = oracle.Decide(c.TrialsA, reps), oracle.Decide(c.TrialsB, reps)
	c.Outcome, c.Reason = judge(c.A, c.B)
	replaced := false
	for i := range h.FixChecks {
		if h.FixChecks[i].FixID == fixID {
			h.FixChecks[i], replaced = c, true
		}
	}
	if !replaced {
		h.FixChecks = append(h.FixChecks, c)
	}
	m.save(&h)
	return string(c.Outcome), c.Reason, nil
}

// judge decide pelo sintoma: corrigida só se ele some em todas as execuções válidas de B.
// Se nem A reproduziu, a cópia nova não mostrou o problema e o re-teste não prova nada.
func judge(a, b oracle.Decision) (FixOutcome, string) {
	sides := fmt.Sprintf("versão atual (A): %s; versão corrigida (B): %s", a.Reason, b.Reason)
	switch {
	case b.Outcome == oracle.Confirmed:
		return NotFixed, "o sintoma continua na versão corrigida. " + sides
	case b.Outcome == oracle.Refuted && a.Outcome == oracle.Confirmed:
		return Fixed, "o sintoma apareceu na versão atual e sumiu na corrigida. " + sides
	case b.Outcome == oracle.Refuted:
		return FixInconclusive, "o sintoma não apareceu na versão corrigida, mas também não se repetiu na atual: o re-teste não mostra o problema. " + sides
	}
	return FixInconclusive, "o sintoma não teve um resultado firme na versão corrigida. " + sides
}
