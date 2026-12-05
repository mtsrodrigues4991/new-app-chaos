package hypothesis

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/load"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/runner"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

func baseScenario() scenario.Scenario {
	return scenario.Scenario{
		ID: "sc", Name: "pix", Mode: scenario.ModeLoad,
		Target:    scenario.Target{Container: "pix-api", BaseURL: "http://pix-api:8080"},
		Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/pix-keys", Weight: 1}},
		Profile:   scenario.Profile{Type: scenario.ProfilePlateau, VUs: 50, Rate: 100, DurationSeconds: 60, WarmupSeconds: 10},
		Code:      &scenario.CodeRepo{Repo: "dono/pix", Branch: "master"},
	}
}

// fakeRuns grava execuções já terminadas com o p95 que p95Of devolver para a taxa pedida.
type fakeRuns struct {
	st    *store.Store
	p95Of func(sc scenario.Scenario, n int) float64
	busy  int

	mu sync.Mutex
	n  int
}

func (f *fakeRuns) Start(ctx context.Context, sc scenario.Scenario) (store.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy > 0 {
		f.busy--
		return store.Run{}, runner.ErrBusy
	}
	now := time.Now().UTC()
	run := store.Run{ID: runner.NewID(), ScenarioID: sc.ID, Scenario: sc, Status: store.RunPending, CreatedAt: now}
	if err := f.st.CreateRun(ctx, run); err != nil {
		return run, err
	}
	p95 := f.p95Of(sc, f.n)
	f.n++
	seg := load.Segment{Requests: 4000, RPS: float64(sc.Profile.Rate), P95Ms: p95}
	_ = f.st.SaveSummary(ctx, run.ID, load.Summary{OpenModel: true, Steady: seg,
		Endpoints: []load.EndpointSummary{{Method: "GET", Path: "/pix-keys", Segment: seg}}})
	_ = f.st.SetRunStatus(ctx, run.ID, store.RunCompleted, "", &now, &now)
	return run, nil
}

func (f *fakeRuns) Abort(context.Context, string) error { return nil }

type scenarios map[string]scenario.Scenario

func (s scenarios) GetScenario(_ context.Context, id string) (scenario.Scenario, error) {
	sc, ok := s[id]
	if !ok {
		return sc, store.ErrNotFound
	}
	return sc, nil
}

func setup(t *testing.T, f *fakeRuns) *Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.st = st
	m := NewManager(st, f, scenarios{"sc": baseScenario()})
	m.Poll = time.Millisecond
	return m
}

func waitDone(t *testing.T, m *Manager, id string) Hypothesis {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		h, err := m.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if h.Status.Done() {
			return h
		}
	}
	t.Fatal("a hipótese não terminou")
	return Hypothesis{}
}

// fakeAI devolve sempre o mesmo texto e guarda o pedido.
type fakeAI struct {
	text string
	req  ai.Request
}

func (f *fakeAI) Info() ai.ProviderInfo { return ai.ProviderInfo{ID: "fake"} }
func (f *fakeAI) Generate(_ context.Context, r ai.Request) (ai.Response, error) {
	f.req = r
	return ai.Response{Text: f.text, Model: "fake-1"}, nil
}

const aiAnswer = `{"overview": "API Spring Boot com Postgres.", "hypotheses": [
 {"axis": "performance", "title": "Pool do banco pequeno", "suspicion": "Hikari com 10 conexões",
  "prediction": "p95 acima de 800 ms a 300 req/s",
  "evidence": [{"file": "src/main/resources/application.yml", "line": 3, "snippet": "maximum-pool-size: 10"}],
  "plan": {"mode": "load", "profile": {"type": "plateau", "rate": 300, "vus": 200, "durationSeconds": 90, "warmupSeconds": 15},
   "keep": [], "journeys": [], "faults": [], "probePath": "",
   "criteria": [{"metric": "p95", "scope": "steady", "fault": "", "request": "GET /pix-keys", "op": "gt", "value": 800}], "repetitions": 2}},
 {"axis": "resilience", "title": "Sem timeout no banco", "suspicion": "x", "prediction": "y",
  "evidence": [{"file": "nao/existe.java", "line": 9, "snippet": ""}],
  "plan": {"mode": "both", "profile": {"type": "plateau", "rate": 100, "vus": 50, "durationSeconds": 60, "warmupSeconds": 10},
   "keep": [], "journeys": [], "faults": [], "probePath": "",
   "criteria": [{"metric": "p95", "scope": "fault", "fault": "f1", "request": "", "op": "gt", "value": 2000}], "repetitions": 2}}
]}`

func TestGenerateAndRun(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src/main/resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src/main/resources/application.yaml"), []byte("spring:\n  datasource:\n    hikari:\n      maximum-pool-size: 10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	br := coderepo.NewBrowser(coderepo.Snapshot{Repo: "dono/pix", Branch: "master", Commit: "abc", Root: dir})
	f := &fakeRuns{busy: 2, p95Of: func(sc scenario.Scenario, _ int) float64 {
		if sc.Profile.Rate >= 300 {
			return 1500 // o pool satura na taxa da hipótese
		}
		return 120
	}}
	m := setup(t, f)
	p := &fakeAI{text: aiAnswer}
	g, err := m.Generate(baseScenario(), "mateus", func(ctx context.Context, sc scenario.Scenario) (GenResult, error) {
		return Generate(ctx, p, "m", GenInput{Scenario: sc, Code: br})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Generate(baseScenario(), "mateus", nil); err != ErrGenBusy {
		t.Fatalf("segunda geração simultânea deveria ser recusada, veio %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); g.Status == GenRunning && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		g, _ = m.GetGeneration(context.Background(), g.ID)
	}
	if g.Status != GenDone || g.Count != 2 || g.Overview == "" {
		t.Fatalf("geração: %+v", g)
	}
	if !strings.Contains(p.req.Context, "Plataforma do alvo: docker") || p.req.Schema == nil || len(p.req.Tools) == 0 {
		t.Fatal("o pedido à IA não levou o cenário, o formato ou as ferramentas")
	}
	hs, err := m.List(context.Background(), "sc", g.ID, 10)
	if err != nil || len(hs) != 2 {
		t.Fatalf("hipóteses: %v %d", err, len(hs))
	}
	perf, res := hs[0], hs[1]
	if perf.Priority != 1 || perf.Status != Proposed {
		t.Fatalf("a primeira hipótese deveria estar pronta: %+v", perf)
	}
	if ev := perf.Evidence[0]; ev.File != "src/main/resources/application.yaml" || ev.Missing || !strings.Contains(ev.URL, "#L3") {
		t.Fatalf("evidência não foi conferida no código: %+v", ev)
	}
	if res.Status != NotRunnable || !strings.Contains(res.Invalid, "f1") || !res.Evidence[0].Missing {
		t.Fatalf("a segunda hipótese cita uma falha que não existe e um arquivo que não existe: %+v", res)
	}

	if _, err := m.Run(context.Background(), res.ID, "mateus"); err == nil {
		t.Fatal("plano inválido não deveria rodar")
	}
	if _, err := m.Run(context.Background(), perf.ID, "mateus"); err != nil {
		t.Fatal(err)
	}
	got := waitDone(t, m, perf.ID)
	if got.Status != Confirmed || len(got.Trials) != 2 || got.Decision == nil || got.RunBy != "mateus" {
		t.Fatalf("esperava confirmada em 2 execuções: %+v", got)
	}
	if hid, _ := m.Store.HypothesisOfRun(context.Background(), got.Trials[0].RunID); hid != perf.ID {
		t.Fatal("a execução não foi marcada com a hipótese")
	}
	run, _ := m.Store.GetRun(context.Background(), got.Trials[0].RunID)
	if run.Scenario.Profile.Rate != 300 || !strings.Contains(run.Scenario.Name, "hipótese") {
		t.Fatalf("a execução não rodou o cenário derivado: %+v", run.Scenario.Profile)
	}

	// Plano editado com taxa baixa: o sintoma não aparece.
	pl := got.Plan
	prof := *pl.Profile
	prof.Rate = 100
	pl.Profile = &prof
	edited, err := m.UpdatePlan(context.Background(), perf.ID, pl, "ana")
	if err != nil || edited.PlanEditedBy != "ana" || len(edited.Trials) != 0 || edited.Status != Proposed {
		t.Fatalf("plano editado: %v %+v", err, edited)
	}
	if _, err := m.Run(context.Background(), perf.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := waitDone(t, m, perf.ID); got.Status != Refuted {
		t.Fatalf("esperava refutada: %s %+v", got.Status, got.Decision)
	}
}

func TestRecoverMarksInterrupted(t *testing.T) {
	m := setup(t, &fakeRuns{p95Of: func(scenario.Scenario, int) float64 { return 1 }})
	h := Hypothesis{ID: "h1", ScenarioID: "sc", GenerationID: "g", Status: Running, CreatedAt: time.Now(), Trials: []oracle.Evaluation{}}
	m.save(&h)
	g := Generation{ID: "g", ScenarioID: "sc", Status: GenRunning, CreatedAt: time.Now()}
	m.saveGen(&g)
	m.Recover(context.Background())
	got, _ := m.Get(context.Background(), "h1")
	gg, _ := m.GetGeneration(context.Background(), "g")
	if got.Status != Failed || gg.Status != GenFailed {
		t.Fatalf("esperava interrompidas: %s %s", got.Status, gg.Status)
	}
}

func TestSchemaIsStrict(t *testing.T) {
	// Todo objeto do formato pede additionalProperties false e todos os campos obrigatórios.
	var walk func(v any)
	walk = func(v any) {
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		if m["type"] == "object" {
			props := m["properties"].(map[string]any)
			if m["additionalProperties"] != false || len(m["required"].([]string)) != len(props) {
				b, _ := json.Marshal(m)
				t.Fatalf("objeto não estrito: %s", b)
			}
			for _, p := range props {
				walk(p)
			}
		}
		if it, ok := m["items"]; ok {
			walk(it)
		}
	}
	walk(genSchema(baseScenario()))
}

// grammarAI recusa o esquema forçado como a API faz com um esquema grande demais e responde em
// texto, com um bloco de código em volta, quando o pedido vem sem esquema.
type grammarAI struct{ reqs []ai.Request }

func (g *grammarAI) Info() ai.ProviderInfo { return ai.ProviderInfo{ID: "fake"} }
func (g *grammarAI) Generate(_ context.Context, r ai.Request) (ai.Response, error) {
	g.reqs = append(g.reqs, r)
	if r.Schema != nil {
		return ai.Response{}, errors.New("API da Anthropic respondeu 400: The compiled grammar is too large, which would cause performance issues. Simplify your tool schemas or reduce the number of strict tools.")
	}
	return ai.Response{Text: "Aqui está:\n```json\n" + aiAnswer + "\n```", Model: "fake-1"}, nil
}

func TestGenerateSchemaTooLarge(t *testing.T) {
	br := coderepo.NewBrowser(coderepo.Snapshot{Repo: "dono/pix", Branch: "master", Commit: "abc", Root: t.TempDir()})
	p := &grammarAI{}
	res, err := Generate(context.Background(), p, "m", GenInput{Scenario: baseScenario(), Code: br})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Drafts) != 2 || len(p.reqs) != 2 || p.reqs[1].Schema != nil || !strings.Contains(p.reqs[1].System, "JSON Schema") {
		t.Fatalf("deveria repetir sem esquema forçado e ler o JSON do texto: %d rascunhos, %d pedidos", len(res.Drafts), len(p.reqs))
	}
}

// Critério por requisição com scope "run" vira janela estável; invariantes e critérios sem
// requisição ficam como vieram.
func TestSteadyPerRequest(t *testing.T) {
	got := steadyPerRequest([]oracle.Criterion{
		{Metric: oracle.MetricChecksFail, Scope: oracle.ScopeRun, Request: "Corrida no limite"},
		{Metric: oracle.MetricChecksFail, Scope: oracle.ScopeRun},
		{Metric: oracle.MetricInvariants, Scope: oracle.ScopeRun, Request: "i1"},
	})
	if got[0].Scope != oracle.ScopeSteady || got[1].Scope != oracle.ScopeRun || got[2].Scope != oracle.ScopeRun {
		t.Fatalf("escopos: %+v", got)
	}
}
