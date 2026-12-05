package gate

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/abtest"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ephemeral"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ghpr"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stats"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

const (
	base = "1111111111111111111111111111111111111111"
	head = "2222222222222222222222222222222222222222"
)

// run é uma execução válida de um lado, com os SLOs dados (nome → passou).
func run(arm string, checks map[string]bool) experiment.ArmRun {
	return experiment.ArmRun{Arm: arm, Valid: true, Checks: checks}
}

func exp(outcome stats.Outcome, runs ...experiment.ArmRun) experiment.Experiment {
	return experiment.Experiment{ID: "e", Spec: experiment.Spec{Metric: experiment.Metric{Name: experiment.MetricP95}}, Status: experiment.Completed, Runs: runs,
		Result: &experiment.Result{Outcome: outcome, Primary: stats.Comparison{MedianA: 30, MedianB: 61, DiffPct: 103, Outcome: outcome}, Notes: []string{"Métrica principal: x."}}}
}

func repeat(n int, r experiment.ArmRun) []experiment.ArmRun {
	out := make([]experiment.ArmRun, n)
	for i := range out {
		out[i] = r
	}
	return out
}

func TestJudge(t *testing.T) {
	ok := map[string]bool{"p95 da carga": true, "conferências aprovadas": true}
	brokenChecks := map[string]bool{"p95 da carga": true, "conferências aprovadas": false}
	slowBoth := map[string]bool{"p95 da carga": false, "conferências aprovadas": true}
	runs := func(a, b map[string]bool) []experiment.ArmRun {
		return append(repeat(5, run("A", a)), repeat(5, run("B", b))...)
	}
	for name, c := range map[string]struct {
		e      experiment.Experiment
		policy string
		want   Decision
		reason string
	}{
		"sem diferença aprova":                 {exp(stats.NoDifference, runs(ok, ok)...), InconclusiveBlock, Approved, "sem diferença"},
		"melhorou aprova":                      {exp(stats.Improved, runs(ok, ok)...), InconclusiveBlock, Approved, "melhorou"},
		"piorou barra":                         {exp(stats.Worsened, runs(ok, ok)...), InconclusiveBlock, Blocked, "piorou: p95 (ms) de 30.00 para 61.00"},
		"inconclusivo barra por padrão":        {exp(stats.Inconclusive, runs(ok, ok)...), InconclusiveBlock, Blocked, "inconclusivo"},
		"inconclusivo aprova com a política":   {exp(stats.Inconclusive, runs(ok, ok)...), InconclusivePass, Approved, "a política do gate aprova"},
		"SLO que quebra em B barra":            {exp(stats.NoDifference, runs(ok, brokenChecks)...), InconclusiveBlock, Blocked, "\"conferências aprovadas\" passa na referência (5 de 5"},
		"SLO que já reprovava em A não barra":  {exp(stats.NoDifference, runs(slowBoth, slowBoth)...), InconclusiveBlock, Approved, "sem diferença"},
		"experimento sem resultado não decide": {experiment.Experiment{}, InconclusiveBlock, NoResult, "não chegou"},
	} {
		got := Judge(c.e, c.policy)
		if got.Decision != c.want || !strings.Contains(strings.Join(got.Reasons, " | "), c.reason) {
			t.Errorf("%s: %s %v", name, got.Decision, got.Reasons)
		}
	}
	// O SLO que já reprovava aparece no relatório, sem barrar.
	got := Judge(exp(stats.NoDifference, runs(slowBoth, slowBoth)...), InconclusiveBlock)
	if len(got.Preexisting) != 1 || got.Preexisting[0].Name != "p95 da carga" || len(got.Regressions) != 0 {
		t.Fatalf("pré-existentes: %+v", got)
	}
	// Execuções inválidas (aquecimento, por exemplo) não contam para os SLOs.
	warm := run("B", brokenChecks)
	warm.Valid = false
	got = Judge(exp(stats.NoDifference, append(runs(ok, ok), repeat(3, warm)...)...), InconclusiveBlock)
	if got.Decision != Approved {
		t.Fatalf("aquecimento não conta: %+v", got)
	}
}

func TestCombine(t *testing.T) {
	r := func(d Decision) ScenarioResult { return ScenarioResult{Decision: d} }
	for _, c := range []struct {
		in   []ScenarioResult
		want Decision
	}{
		{[]ScenarioResult{r(Approved), r(Approved)}, Approved},
		{[]ScenarioResult{r(Approved), r(Blocked)}, Blocked},
		{[]ScenarioResult{r(NoResult), r(Blocked)}, Blocked},
		{[]ScenarioResult{r(Approved), r(NoResult)}, NoResult},
		{nil, NoResult},
	} {
		if got := Combine(c.in); got != c.want {
			t.Errorf("%v: %s", c.in, got)
		}
	}
	if Approved.ExitCode() != 0 || Blocked.ExitCode() != 1 || NoResult.ExitCode() != 2 {
		t.Fatal("códigos de saída")
	}
}

func TestRequestValidate(t *testing.T) {
	good := Request{Repo: "dono/app", Base: base, Head: head}
	good.Normalize()
	if err := good.Validate(); err != nil || good.Inconclusive != InconclusiveBlock {
		t.Fatalf("pedido bom: %v", err)
	}
	for name, r := range map[string]Request{
		"repo":      {Repo: "app", Base: base, Head: head},
		"ref":       {Repo: "dono/app", Base: "a..b", Head: head},
		"iguais":    {Repo: "dono/app", Base: base, Head: base},
		"política":  {Repo: "dono/app", Base: base, Head: head, Inconclusive: "talvez"},
		"cenários":  {Repo: "dono/app", Base: base, Head: head, Scenarios: []string{"1", "2", "3", "4", "5", "6"}},
		"sem head":  {Repo: "dono/app", Base: base},
		"PR errado": {Repo: "dono/app", Base: base, Head: head, PR: -1},
	} {
		r.Normalize()
		if r.Validate() == nil {
			t.Errorf("%s: deveria ser inválido", name)
		}
	}
}

// ---- Manager, com o pipeline de mentira ----

type builder struct {
	mu       sync.Mutex
	builds   []ghpr.Build
	fail     bool
	comments []string
}

func (f *builder) BuildImage(_ context.Context, b ghpr.Build, _ time.Duration) (ghpr.BuildRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.builds = append(f.builds, b)
	if f.fail {
		return ghpr.BuildRun{ID: 1}, ghpr.ErrBuildFailed
	}
	return ghpr.BuildRun{ID: 1, Status: "completed", Conclusion: "success"}, nil
}

func (f *builder) Comment(_ context.Context, repo string, n int, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, body)
	return nil
}

type envs struct {
	mu               sync.Mutex
	created, deleted []string
}

func (f *envs) Ready() string { return "" }
func (f *envs) Create(_ context.Context, id string, _ scenario.Target, a, b string) (ephemeral.Env, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, id+" "+a+" "+b)
	t := scenario.Target{Platform: scenario.PlatformKubernetes, Namespace: "efemero", Deployment: id, BaseURL: "http://" + id}
	return ephemeral.Env{ID: id, A: t, B: t}, nil
}
func (f *envs) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return nil
}

// exps devolve, para cada cenário (pelo nome), o resultado configurado.
type exps struct {
	mu      sync.Mutex
	results map[string]experiment.Experiment
	started []string
	block   chan struct{} // se não nil, o experimento só termina quando fechado
	aborted []string
}

func (f *exps) Start(_ context.Context, spec experiment.Spec, sc scenario.Scenario) (experiment.Experiment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, sc.Name)
	return experiment.Experiment{ID: "exp-" + sc.Name, Spec: spec, Status: experiment.Running}, nil
}
func (f *exps) Get(_ context.Context, id string) (experiment.Experiment, error) {
	if f.block != nil {
		select {
		case <-f.block:
		default:
			return experiment.Experiment{ID: id, Status: experiment.Running}, nil
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.results[strings.TrimPrefix(id, "exp-")]
	e.ID = id
	return e, nil
}
func (f *exps) Abort(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aborted = append(f.aborted, id)
	return nil
}

func gateScenario(id, name string, mark bool) scenario.Scenario {
	return scenario.Scenario{ID: id, Name: name, Mode: scenario.ModeLoad,
		Target:    scenario.Target{Platform: scenario.PlatformKubernetes, Namespace: "pix", Deployment: "pix-api", BaseURL: "http://pix-api.pix:8080"},
		Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/x", Weight: 1}},
		Profile:   scenario.Profile{Type: scenario.ProfilePlateau, VUs: 100, Rate: 100, DurationSeconds: 60, WarmupSeconds: 10},
		Code:      &scenario.CodeRepo{Repo: "dono/app", Branch: "master", BuildWorkflow: "nac-build.yml", Image: "ghcr.io/dono/app", BuildRepo: "dono/tool", Gate: mark}}
}

func setup(t *testing.T, scs ...scenario.Scenario) (*Manager, *builder, *envs, *exps) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, sc := range scs {
		if err := st.SaveScenario(context.Background(), sc); err != nil {
			t.Fatal(err)
		}
	}
	b, en, ex := &builder{}, &envs{}, &exps{results: map[string]experiment.Experiment{}}
	m := &Manager{Store: st, Scenarios: st, Experiments: ex, Commenter: b, AppURL: "https://app",
		Pipeline: &abtest.Pipeline{Builder: b, Envs: en, Experiments: ex, Poll: time.Millisecond}}
	return m, b, en, ex
}

func waitDone(t *testing.T, m *Manager, id string) Gate {
	t.Helper()
	for range 2000 {
		g, err := m.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if g.Status == Done && (g.PR == 0 || g.Commented) {
			return g
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("o gate não terminou")
	return Gate{}
}

func TestGateApprovesWhenNothingGotWorse(t *testing.T) {
	ok := map[string]bool{"conferências aprovadas": true}
	m, b, en, ex := setup(t, gateScenario("s1", "consulta", true), gateScenario("s2", "outro", false))
	ex.results["consulta"] = exp(stats.NoDifference, append(repeat(5, run("A", ok)), repeat(5, run("B", ok))...)...)
	g, err := m.Start(context.Background(), Request{Repo: "dono/app", PR: 7, Base: base, Head: head}, "ci:dono/app")
	if err != nil {
		t.Fatal(err)
	}
	// Sem cenários no pedido: só os marcados para o gate.
	if len(g.Results) != 1 || g.Results[0].ScenarioID != "s1" {
		t.Fatalf("cenários: %+v", g.Results)
	}
	g = waitDone(t, m, g.ID)
	if g.Decision != Approved || g.Decision.ExitCode() != 0 || !g.Commented || g.Summary != "aprovado" {
		t.Fatalf("gate: %+v", g)
	}
	// A referência e a candidata saem do mesmo pipeline, com o commit de cada uma.
	refs := map[string]string{}
	for _, x := range b.builds {
		refs[x.Tag] = x.Ref
		if x.Repo != "dono/tool" || x.Source != "dono/app" {
			t.Fatalf("build: %+v", x)
		}
	}
	if refs["nac-gate-"+g.ID+"-a"] != base || refs["nac-gate-"+g.ID+"-b"] != head {
		t.Fatalf("builds: %v", refs)
	}
	if len(en.created) != 1 || len(en.deleted) != 1 || !g.Results[0].CleanedUp {
		t.Fatalf("cópias: %v %v", en.created, en.deleted)
	}
	if !strings.Contains(b.comments[0], "Aprovado") || !strings.Contains(b.comments[0], "https://app/#/gates/"+g.ID) || !strings.Contains(b.comments[0], "sem IA") {
		t.Fatalf("comentário:\n%s", b.comments[0])
	}
}

func TestGateBlocksAndStopsAtTheFirstBlockingScenario(t *testing.T) {
	m, b, _, ex := setup(t, gateScenario("s1", "consulta", true), gateScenario("s2", "cadastro", true))
	ex.results["consulta"] = exp(stats.Worsened, repeat(5, run("A", nil))...)
	g, err := m.Start(context.Background(), Request{Repo: "dono/app", PR: 8, Base: base, Head: head, Scenarios: []string{"consulta", "s2"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	g = waitDone(t, m, g.ID)
	if g.Decision != Blocked || !strings.Contains(g.Summary, "consulta: piorou") {
		t.Fatalf("gate: %+v", g)
	}
	if len(ex.started) != 1 || g.Results[1].Stage != abtest.StageSkipped {
		t.Fatalf("o segundo cenário não precisa rodar: %v %+v", ex.started, g.Results[1])
	}
	if !strings.Contains(b.comments[0], "Barrado") || !strings.Contains(b.comments[0], "+103.0%") {
		t.Fatalf("comentário:\n%s", b.comments[0])
	}
}

func TestGateWithoutDecisionWhenTheBuildFails(t *testing.T) {
	m, b, en, _ := setup(t, gateScenario("s1", "consulta", true))
	b.fail = true
	g, err := m.Start(context.Background(), Request{Repo: "dono/app", Base: base, Head: head}, "")
	if err != nil {
		t.Fatal(err)
	}
	g = waitDone(t, m, g.ID)
	if g.Decision != NoResult || g.Decision.ExitCode() != 2 || !strings.Contains(g.Error, "build") || len(en.created) != 0 {
		t.Fatalf("gate: %+v", g)
	}
	if len(b.comments) != 0 {
		t.Fatal("sem PR, sem comentário")
	}
}

func TestGateAbortStopsTheExperiment(t *testing.T) {
	m, _, en, ex := setup(t, gateScenario("s1", "consulta", true))
	ex.block = make(chan struct{})
	g, err := m.Start(context.Background(), Request{Repo: "dono/app", Base: base, Head: head}, "")
	if err != nil {
		t.Fatal(err)
	}
	for range 2000 { // espera o experimento começar
		if got, _ := m.Get(context.Background(), g.ID); got.Results[0].ExperimentID != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := m.Abort(context.Background(), g.ID); err != nil {
		t.Fatal(err)
	}
	g = waitDone(t, m, g.ID)
	if g.Decision != NoResult || g.Error != "abortado" || len(ex.aborted) != 1 || len(en.deleted) != 1 {
		t.Fatalf("gate: %+v, abortados %v, apagados %v", g, ex.aborted, en.deleted)
	}
	if !errors.Is(m.Abort(context.Background(), g.ID), ErrNotRunning) {
		t.Fatal("abortar de novo")
	}
}

func TestGateRejectsBadRequests(t *testing.T) {
	other := gateScenario("s3", "alheio", true)
	other.Code.Repo = "dono/outro"
	docker := gateScenario("s4", "docker", true)
	docker.Target = scenario.Target{Container: "app", BaseURL: "http://app:8080"}
	docker.Code.Repo = "dono/docker"
	vus := gateScenario("s5", "vus", true)
	vus.Profile.Rate = 0
	vus.Code.Repo = "dono/vus"
	m, _, _, _ := setup(t, gateScenario("s1", "consulta", false), other, docker, vus)
	for name, c := range map[string]struct {
		req   Request
		wants string
	}{
		"nada marcado":    {Request{Repo: "dono/app", Base: base, Head: head}, "marcado para o gate"},
		"não existe":      {Request{Repo: "dono/app", Base: base, Head: head, Scenarios: []string{"nenhum"}}, "não existe"},
		"de outro repo":   {Request{Repo: "dono/app", Base: base, Head: head, Scenarios: []string{"alheio"}}, "não é do repositório"},
		"alvo no Docker":  {Request{Repo: "dono/docker", Base: base, Head: head}, "Kubernetes"},
		"carga em VUs":    {Request{Repo: "dono/vus", Base: base, Head: head}, "taxa de chegada"},
		"pedido inválido": {Request{Repo: "dono/app", Base: base}, "head inválido"},
	} {
		_, err := m.Start(context.Background(), c.req, "")
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.wants) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRecoverEndsInterruptedGates(t *testing.T) {
	m, _, _, _ := setup(t)
	g := Gate{ID: "g1", Request: Request{Repo: "dono/app"}, Status: Running, CreatedAt: time.Now()}
	m.save(&g)
	m.Recover(context.Background())
	got, _ := m.Get(context.Background(), "g1")
	if got.Status != Done || got.Decision != NoResult || !strings.Contains(got.Error, "reiniciou") {
		t.Fatalf("gate: %+v", got)
	}
}

type symptoms struct{ block bool }

func (s symptoms) Recheck(_ context.Context, scenarioID string, _ experiment.Experiment) (bool, bool, string, error) {
	if scenarioID != "s1" {
		return false, false, "", nil
	}
	return true, s.block, "o sintoma da hipótese \"pool pequeno\" voltou na candidata", nil
}

// Cenário de regressão de uma hipótese (Etapa 3): mesmo sem a métrica piorar, o sintoma voltar barra.
func TestGateBlocksWhenTheHypothesisSymptomReturns(t *testing.T) {
	ok := map[string]bool{"conferências aprovadas": true}
	m, _, _, ex := setup(t, gateScenario("s1", "regressão", true))
	m.Symptoms = symptoms{block: true}
	ex.results["regressão"] = exp(stats.NoDifference, append(repeat(5, run("A", ok)), repeat(5, run("B", ok))...)...)
	g, err := m.Start(context.Background(), Request{Repo: "dono/app", Base: base, Head: head}, "")
	if err != nil {
		t.Fatal(err)
	}
	g = waitDone(t, m, g.ID)
	if g.Decision != Blocked || !strings.Contains(strings.Join(g.Results[0].Reasons, " "), "voltou na candidata") {
		t.Fatalf("gate: %+v", g.Results[0])
	}
	m.Symptoms = symptoms{block: false}
	g, _ = m.Start(context.Background(), Request{Repo: "dono/app", Base: base, Head: head}, "")
	if g = waitDone(t, m, g.ID); g.Decision != Approved {
		t.Fatalf("sem o sintoma, aprova: %+v", g)
	}
}

// Candidata que satura o gerador: sem execução válida em B, a decisão vem da nota de saturação,
// e o relatório não pode mostrar "0.00 → 0.00 (+0%)".
func TestJudgeSaturated(t *testing.T) {
	var runs []experiment.ArmRun
	for i := 0; i < 5; i++ {
		runs = append(runs, experiment.ArmRun{Arm: "A", Valid: true, Values: map[string]float64{experiment.MetricP95: 92.6}})
		runs = append(runs, experiment.ArmRun{Arm: "B", Saturated: true, Values: map[string]float64{experiment.MetricP95: 1295.9}})
	}
	runs = append(runs, experiment.ArmRun{Arm: "B", Warmup: true, Values: map[string]float64{experiment.MetricP95: 9999}})
	e := experiment.Experiment{ID: "e", Spec: experiment.Spec{Metric: experiment.Metric{Name: experiment.MetricP95}}, Status: experiment.Completed, Runs: runs,
		Result: &experiment.Result{Outcome: stats.Worsened, Primary: stats.Comparison{NA: 5, Outcome: stats.Inconclusive},
			Notes: []string{"Métrica principal: x.", "Gerador saturado só em B: em 5 execuções, B prendeu todos os VUs."}}}
	got := Judge(e, InconclusiveBlock)
	why := strings.Join(got.Reasons, " | ")
	if got.Decision != Blocked || !strings.Contains(why, "piorou: Gerador saturado só em B") || !strings.Contains(why, "92.60 na referência e 1295.90 na candidata") {
		t.Fatalf("saturação: %s %v", got.Decision, got.Reasons)
	}
	if got.Primary.MedianA != 92.6 || got.Primary.NB != 0 {
		t.Fatalf("medianas: %+v", got.Primary)
	}
	md := Markdown(Gate{Status: Done, Decision: Blocked, Results: []ScenarioResult{got}}, "")
	if strings.Contains(md, "0.00") || !strings.Contains(md, "| 92.60 | — (nenhuma execução válida) | — |") {
		t.Fatalf("relatório:\n%s", md)
	}
}
