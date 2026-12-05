package verdict

import (
	"strings"
	"testing"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/load"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stepexec"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

func invScenario() scenario.Scenario {
	return scenario.Scenario{Mode: scenario.ModeBoth,
		Faults: []scenario.Fault{{ID: "k", Type: scenario.FaultKillRestart}},
		Invariants: []scenario.Invariant{
			{ID: "bola", Name: "joão não lê chave da maria", Kind: scenario.InvariantAccess},
			{ID: "auth", Name: "sem token nunca 2xx", Kind: scenario.InvariantAuth},
			{ID: "lim", Name: "limite de chaves", Kind: scenario.InvariantConsistency, When: scenario.WhenEnd},
			{ID: "nada", Name: "sem respostas", Kind: scenario.InvariantCustom},
		}}
}

func TestInvariantsPhasesChecksAndCap(t *testing.T) {
	sc := invScenario()
	var ws []load.Window
	for i := int64(0); i < 60; i++ {
		w := win(i, 100, 0)
		if i == 25 {
			w.InvViolations = 1
		}
		ws = append(ws, w)
	}
	ev := []store.FaultEvent{{FaultID: "k", Type: scenario.FaultKillRestart, State: store.FaultReverted, AppliedAt: f(20), RevertedAt: f(30)}}
	held := func(ts ...float64) []store.InvariantEval {
		var out []store.InvariantEval
		for _, t := range ts {
			out = append(out, store.InvariantEval{T: t, Outcome: store.InvariantHeld})
		}
		return out
	}
	bola := held(2, 4, 6)
	bola = append(bola, store.InvariantEval{T: 25.4, Outcome: store.InvariantViolated}, store.InvariantEval{T: 27, Outcome: store.InvariantInconclusive})
	runs := []store.InvariantRun{
		{ID: "bola", Evals: bola, Samples: []store.InvariantSample{{T: 25.4, Outcome: store.InvariantViolated,
			Steps: []stepexec.StepResult{{Step: "lê", Status: 200, Outcome: stepexec.Failed}}}}},
		{ID: "auth", Evals: held(2, 4, 6, 8)},
		{ID: "lim", Evals: []store.InvariantEval{{T: 65, Outcome: store.InvariantHeld, Final: true}}},
		{ID: "nada", Evals: []store.InvariantEval{{T: 2, Outcome: store.InvariantInconclusive}}},
	}
	v := Evaluate(sc, ws, ev, runs)
	if len(v.Invariants) != 4 {
		t.Fatalf("invariantes: %+v", v.Invariants)
	}
	b := v.Invariants[0]
	if b.Status != InvariantBroken || b.Violations != 1 || *b.FirstViolationAt != 25.4 || b.Samples[0].Phase != PhaseFault || b.Samples[0].Fault != "kill_restart" {
		t.Fatalf("BOLA: %+v", b)
	}
	if v.Invariants[1].Status != InvariantKept || v.Invariants[2].Status != InvariantKept || v.Invariants[3].Status != InvariantInconclusive {
		t.Fatalf("status: %s %s %s", v.Invariants[1].Status, v.Invariants[2].Status, v.Invariants[3].Status)
	}
	if v.Invariants[2].Final == nil || v.Invariants[2].Phases[0].Phase != PhaseFinal {
		t.Fatalf("só no fim: %+v", v.Invariants[2])
	}
	if v.Faults[0].InvariantViolations != 1 {
		t.Fatalf("violação atribuída à falha: %+v", v.Faults[0])
	}
	if v.Score > MaxScoreWithViolation || v.Grade != GradeFragile || !strings.Contains(strings.Join(v.Notes, " "), "limitada") {
		t.Fatalf("nota limitada: %d %s %v", v.Score, v.Grade, v.Notes)
	}
	var names []string
	for _, c := range v.Checks {
		if strings.HasPrefix(c.Name, "invariante: ") {
			names = append(names, c.Name)
			if (c.Name == "invariante: sem token nunca 2xx") != c.Pass && c.Name != "invariante: limite de chaves" {
				t.Errorf("conferência %s: %+v", c.Name, c)
			}
		}
	}
	if len(names) != 4 {
		t.Fatalf("uma conferência por invariante: %v", names)
	}
}

func TestInvariantViolationSecondIsOutOfSLO(t *testing.T) {
	sc := scenario.Scenario{Mode: scenario.ModeLoad}
	w := win(0, 100, 0)
	w.InvViolations = 2
	if s := classify(sc, scenario.DefaultSLO, w); !s.evaluated || s.ok {
		t.Fatalf("segundo com violação: %+v", s)
	}
	w = load.Window{T: 1, InvChecks: 1, InvViolations: 1} // sem carga no segundo
	if s := classify(sc, scenario.DefaultSLO, w); !s.evaluated || s.ok {
		t.Fatalf("violação sem carga no segundo: %+v", s)
	}
}
