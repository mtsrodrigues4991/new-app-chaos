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
	c := FixCheck{FixID: fixID, ExperimentID: e.ID, CheckedAt: time.Now().UTC()}
	if c.TrialsA, c.TrialsB, err = m.evaluateArms(ctx, h.Plan.Criteria, e); err != nil {
		return "", "", err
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

// evaluateArms aplica os critérios às execuções de A e de B de um experimento (sem as de aquecimento).
func (m *Manager) evaluateArms(ctx context.Context, criteria []oracle.Criterion, e experiment.Experiment) (a, b []oracle.Evaluation, err error) {
	a, b = []oracle.Evaluation{}, []oracle.Evaluation{}
	for _, ar := range e.Runs {
		if ar.RunID == "" || ar.Warmup {
			continue
		}
		run, err := m.Store.GetRun(ctx, ar.RunID)
		if err != nil {
			return a, b, fmt.Errorf("lendo a execução %s: %w", ar.RunID, err)
		}
		d, err := LoadRun(ctx, m.Store, run)
		if err != nil {
			return a, b, fmt.Errorf("lendo a execução %s: %w", ar.RunID, err)
		}
		ev := oracle.Evaluate(criteria, d)
		if ar.Arm == experiment.ArmB {
			b = append(b, ev)
		} else {
			a = append(a, ev)
		}
	}
	return a, b, nil
}

// Recheck é o oráculo de uma hipótese no gate de release: se o cenário é o de regressão de uma
// hipótese, aplica os critérios dela às duas versões. Barra quando o sintoma aparece na candidata
// (B) e não na base (A): o problema voltou. Se aparece nos dois, já existia e não é deste PR.
// applies=false: o cenário não é de regressão de nenhuma hipótese.
func (m *Manager) Recheck(ctx context.Context, scenarioID string, e experiment.Experiment) (applies, block bool, reason string, err error) {
	hs, err := m.List(ctx, "", "", 500)
	if err != nil {
		return false, false, "", err
	}
	var h *Hypothesis
	for i := range hs {
		if hs[i].RegressionScenarioID == scenarioID {
			h = &hs[i]
			break
		}
	}
	if h == nil || len(h.Plan.Criteria) == 0 {
		return false, false, "", nil
	}
	ta, tb, err := m.evaluateArms(ctx, h.Plan.Criteria, e)
	if err != nil {
		return true, false, "", err
	}
	reps := h.Plan.Reps()
	da, db := oracle.Decide(ta, reps), oracle.Decide(tb, reps)
	name := fmt.Sprintf("hipótese %q", h.Title)
	switch {
	case db.Outcome == oracle.Confirmed && da.Outcome != oracle.Confirmed:
		return true, true, fmt.Sprintf("o sintoma da %s voltou na candidata (%s; na base: %s)", name, db.Reason, da.Reason), nil
	case db.Outcome == oracle.Confirmed:
		return true, false, fmt.Sprintf("o sintoma da %s aparece na base e na candidata: já existia, não é regressão deste PR", name), nil
	case db.Outcome == oracle.Refuted:
		return true, false, fmt.Sprintf("o sintoma da %s não apareceu na candidata (%s)", name, db.Reason), nil
	}
	return true, false, fmt.Sprintf("o sintoma da %s não teve resultado firme na candidata (%s)", name, db.Reason), nil
}
