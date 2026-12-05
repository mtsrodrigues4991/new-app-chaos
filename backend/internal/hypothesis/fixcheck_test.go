package hypothesis

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

func confirmedHypothesis(m *Manager) Hypothesis {
	h := Hypothesis{ID: "h1", ScenarioID: "sc", GenerationID: "g1", Priority: 1, Axis: Performance,
		Title: "Pool do banco pequeno", Suspicion: "Hikari com 10 conexões", Prediction: "p95 > 800 ms a 300 req/s",
		Evidence: []CodeRef{{File: "src/main/resources/application.yaml", Line: 4, Snippet: "maximum-pool-size: 10"}},
		Code:     &Code{Snapshot: coderepo.Snapshot{Repo: "dono/pix", Branch: "master", Commit: strings.Repeat("a", 40)}},
		Plan:     oracle.Plan{Criteria: []oracle.Criterion{{Metric: "p95", Scope: "steady", Request: "GET /pix-keys", Op: "gt", Value: 800}}},
		Status:   Confirmed, CreatedAt: time.Now().UTC()}
	m.save(&h)
	return h
}

// O re-teste de uma correção é julgado pelos critérios da hipótese, lado a lado: corrigida só se
// o sintoma aparece em A e some em B. As execuções de aquecimento não contam.
func TestJudgeAppliesTheOracleToBothArms(t *testing.T) {
	f := &fakeRuns{p95Of: func(sc scenario.Scenario, _ int) float64 {
		if sc.Target.Container == "b" {
			return 200
		}
		return 1500
	}}
	m := setup(t, f)
	confirmedHypothesis(m)
	run := func(target string) string {
		sc := baseScenario()
		sc.Target.Container = target
		r, err := f.Start(context.Background(), sc)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	e := experiment.Experiment{ID: "exp1"}
	// Aquecimento com o sintoma em B: não pode contar.
	e.Runs = append(e.Runs, experiment.ArmRun{Arm: experiment.ArmB, RunID: run("a"), Warmup: true})
	for i := 0; i < 3; i++ {
		e.Runs = append(e.Runs, experiment.ArmRun{Arm: experiment.ArmA, RunID: run("a")}, experiment.ArmRun{Arm: experiment.ArmB, RunID: run("b")})
	}
	o, why, err := m.Judge(context.Background(), "h1", "fix1", e)
	if err != nil || o != string(Fixed) || !strings.Contains(why, "sumiu") {
		t.Fatalf("julgamento: %v %s %s", err, o, why)
	}
	h, _ := m.Get(context.Background(), "h1")
	if len(h.FixChecks) != 1 || len(h.FixChecks[0].TrialsA) != 3 || len(h.FixChecks[0].TrialsB) != 3 || h.FixChecks[0].B.Outcome != oracle.Refuted {
		t.Fatalf("resultado guardado: %+v", h.FixChecks)
	}
	// Julgar de novo a mesma correção substitui, não acumula.
	if _, _, err := m.Judge(context.Background(), "h1", "fix1", e); err != nil {
		t.Fatal(err)
	}
	if h, _ := m.Get(context.Background(), "h1"); len(h.FixChecks) != 1 {
		t.Fatalf("re-julgamento acumulou: %d", len(h.FixChecks))
	}
}

func TestJudgeOutcomes(t *testing.T) {
	c, r := oracle.Decision{Outcome: oracle.Confirmed}, oracle.Decision{Outcome: oracle.Refuted}
	i := oracle.Decision{Outcome: oracle.Inconclusive}
	for _, tc := range []struct {
		a, b oracle.Decision
		want FixOutcome
	}{{c, r, Fixed}, {c, c, NotFixed}, {r, c, NotFixed}, {r, r, FixInconclusive}, {c, i, FixInconclusive}} {
		if got, _ := judge(tc.a, tc.b); got != tc.want {
			t.Errorf("A %s, B %s: %s, esperava %s", tc.a.Outcome, tc.b.Outcome, got, tc.want)
		}
	}
}

const fixAnswer = `{"title": "Pool do Hikari para 40", "detail": "O pool de 10 conexões esgota a 300 req/s.",
 "file": "src/main/resources/application.yaml", "line": 4, "code": "maximum-pool-size: 40",
 "diff": "--- a/src/main/resources/application.yaml\n+++ b/src/main/resources/application.yaml\n@@ -1,4 +1,4 @@\n spring:\n   datasource:\n     hikari:\n-      maximum-pool-size: 10\n+      maximum-pool-size: 40\n",
 "metric": "p95", "expected": "p95 de GET /pix-keys abaixo de 800 ms a 300 req/s"}`

// A correção de uma hipótese sai da evidência medida, e o patch é conferido contra o commit lido.
func TestProposeFix(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sem git")
	}
	m := setup(t, &fakeRuns{p95Of: func(scenario.Scenario, int) float64 { return 0 }})
	h := confirmedHypothesis(m)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src/main/resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src/main/resources/application.yaml"), []byte("spring:\n  datasource:\n    hikari:\n      maximum-pool-size: 10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	br := coderepo.NewBrowser(coderepo.Snapshot{Repo: "dono/pix", Branch: "master", Commit: h.Code.Commit, Root: dir})
	p := &fakeAI{text: fixAnswer}
	if _, _, err := ProposeFix(context.Background(), p, "m", h, br); err != ErrNotConfirmed {
		t.Fatalf("sem execução que reproduziu, não há o que corrigir: %v", err)
	}
	measured := 1500.0
	h.Trials = []oracle.Evaluation{{RunID: "r1", Valid: true, Reproduced: true,
		Results: []oracle.Result{{Criterion: h.Plan.Criteria[0], Text: "p95 de GET /pix-keys na janela estável > 800 ms", Measured: &measured, Holds: true}}}}
	f, _, err := ProposeFix(context.Background(), p, "m", h, br)
	if err != nil {
		t.Fatal(err)
	}
	if f.Applies == nil || !*f.Applies || f.URL == "" {
		t.Fatalf("o patch deveria aplicar no commit lido: %+v", f)
	}
	if !strings.Contains(p.req.Context, "medido 1500.00") || !strings.Contains(p.req.Context, "Pool do banco pequeno") || len(p.req.Tools) == 0 {
		t.Fatalf("o pedido não levou a hipótese e o que foi medido:\n%s", p.req.Context)
	}
	if ev, ok := h.LastReproduced(); !ok || ev.RunID != "r1" {
		t.Fatal("a evidência da correção é a execução que reproduziu")
	}
}

// No gate, o cenário de regressão de uma hipótese barra quando o sintoma volta só na candidata.
func TestRecheckForTheGate(t *testing.T) {
	slowB := true
	f := &fakeRuns{p95Of: func(sc scenario.Scenario, _ int) float64 {
		if (sc.Target.Container == "b") == slowB {
			return 1500
		}
		return 200
	}}
	m := setup(t, f)
	h := confirmedHypothesis(m)
	h.RegressionScenarioID = "reg"
	m.save(&h)
	exp := func() experiment.Experiment {
		e := experiment.Experiment{ID: "g1"}
		for i := 0; i < 2; i++ {
			for _, arm := range []string{experiment.ArmA, experiment.ArmB} {
				sc := baseScenario()
				sc.Target.Container = strings.ToLower(arm)
				r, _ := f.Start(context.Background(), sc)
				e.Runs = append(e.Runs, experiment.ArmRun{Arm: arm, RunID: r.ID})
			}
		}
		return e
	}
	if applies, _, _, err := m.Recheck(context.Background(), "outro", exp()); applies || err != nil {
		t.Fatal("cenário que não é de regressão não se aplica")
	}
	applies, block, why, err := m.Recheck(context.Background(), "reg", exp())
	if err != nil || !applies || !block || !strings.Contains(why, "voltou") {
		t.Fatalf("sintoma só na candidata: %v %v %v %s", err, applies, block, why)
	}
	slowB = false // o sintoma só na base: a candidata corrige, não barra
	if _, block, _, _ := m.Recheck(context.Background(), "reg", exp()); block {
		t.Fatal("sem sintoma na candidata não barra")
	}
}
