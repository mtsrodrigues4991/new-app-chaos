package oracle

import (
	"strings"
	"testing"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/load"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

func base() scenario.Scenario {
	return scenario.Scenario{
		ID: "sc", Name: "pix", Mode: scenario.ModeLoad,
		Target:    scenario.Target{Container: "pix-api", BaseURL: "http://pix-api:8080"},
		Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/pix-keys", Weight: 3}, {Method: "POST", Path: "/pix-keys", Weight: 1}},
		Profile:   scenario.Profile{Type: scenario.ProfilePlateau, VUs: 50, Rate: 100, DurationSeconds: 60, WarmupSeconds: 10},
	}
}

func f64(v float64) *float64 { return &v }

func TestApplyKeepsAndReplaces(t *testing.T) {
	b := base()
	p := Plan{
		Mode:    scenario.ModeBoth,
		Profile: &scenario.Profile{Type: scenario.ProfilePlateau, VUs: 100, Rate: 300, DurationSeconds: 90, WarmupSeconds: 10},
		Keep:    []string{"get  /pix-keys"},
		Faults:  []scenario.Fault{{Type: scenario.FaultLatency, StartSeconds: 30, DurationSeconds: 30, Params: map[string]string{"latency": "500"}}},
		Criteria: []Criterion{{Metric: MetricP95, Scope: ScopeFault, Fault: "f1", Op: OpGT, Value: 2000},
			{Metric: MetricP95, Scope: ScopeSteady, Request: "GET /pix-keys", Op: OpGT, Value: 800}},
	}
	sc, err := p.Apply(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Endpoints) != 1 || sc.Endpoints[0].Method != "GET" || sc.Profile.Rate != 300 || sc.Faults[0].ID != "f1" || sc.Mode != scenario.ModeBoth {
		t.Fatalf("cenário derivado errado: %+v", sc)
	}
	if len(b.Endpoints) != 2 || b.Mode != scenario.ModeLoad || len(b.Faults) != 0 {
		t.Fatal("o cenário base foi alterado")
	}

	p.Keep = []string{"DELETE /nada"}
	if _, err := p.Apply(b); err == nil || !strings.Contains(err.Error(), "não existe") {
		t.Fatalf("esperava erro de requisição inexistente, veio %v", err)
	}
}

func TestApplyAddsJourneyOverEndpoints(t *testing.T) {
	p := Plan{
		Keep: []string{"GET /pix-keys"},
		Journeys: []scenario.Journey{{Name: "Outro dono", Weight: 1, Steps: []scenario.Step{{
			Name: "ler chave de outro", Method: "GET", Path: "/pix-keys/1",
			Asserts: []scenario.Assertion{{Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: "403,404"}}}}}},
		Criteria: []Criterion{{Metric: MetricChecksFail, Scope: ScopeSteady, Request: "Outro dono", Op: OpGT, Value: 0}},
	}
	sc, err := p.Apply(base())
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Journeys) != 2 || sc.Journeys[0].Name != "GET /pix-keys" || sc.Journeys[0].Weight != 3 || len(sc.Endpoints) != 0 {
		t.Fatalf("jornadas erradas: %+v", sc.Journeys)
	}
}

func TestApplyRejectsBadCriteria(t *testing.T) {
	for name, c := range map[string]Criterion{
		"métrica":         {Metric: "latencia", Scope: ScopeSteady, Op: OpGT, Value: 1},
		"falha ausente":   {Metric: MetricP95, Scope: ScopeFault, Fault: "f9", Op: OpGT, Value: 1},
		"trecho":          {Metric: MetricRecovery, Scope: ScopeSteady, Op: OpGT, Value: 1},
		"op":              {Metric: MetricP95, Scope: ScopeSteady, Op: "~", Value: 1},
		"requisição":      {Metric: MetricP95, Scope: ScopeSteady, Request: "GET /x", Op: OpGT, Value: 1},
		"falha sem carga": {Metric: MetricP95, Scope: ScopeRun, Op: OpGT, Value: 1},
	} {
		if _, err := (Plan{Criteria: []Criterion{c}}).Apply(base()); err == nil {
			t.Errorf("%s: esperava erro", name)
		}
	}
	if _, err := (Plan{}).Apply(base()); err == nil {
		t.Error("plano sem critérios deveria falhar")
	}
}

// runData monta uma execução de 60 s com p95 = p em cada segundo, e during durante [20, 40).
func runData(sc scenario.Scenario, p, during float64, steadyP95 float64, dropped int) experiment.RunData {
	var ws []load.Window
	for t := int64(0); t < 60; t++ {
		v := p
		if t >= 20 && t < 40 {
			v = during
		}
		er := 0.0
		ws = append(ws, load.Window{T: t, P95: f64(v), RPS: 100, ErrorRate: &er})
	}
	var evs []store.FaultEvent
	for _, f := range sc.Faults {
		evs = append(evs, store.FaultEvent{FaultID: f.ID, Type: f.Type, State: store.FaultReverted, AppliedAt: f64(20), RevertedAt: f64(40)})
	}
	sum := &load.Summary{OpenModel: true, Steady: load.Segment{Requests: 5000, P95Ms: steadyP95, RPS: 100},
		Endpoints:         []load.EndpointSummary{{Method: "GET", Path: "/pix-keys", Segment: load.Segment{Requests: 5000, P95Ms: steadyP95}}},
		DroppedIterations: dropped}
	return experiment.RunData{Run: store.Run{ID: "r", Scenario: sc, Status: store.RunCompleted}, Windows: ws, Events: evs, Summary: sum}
}

func TestEvaluateFaultAndRecovery(t *testing.T) {
	p := Plan{
		Mode:   scenario.ModeBoth,
		Keep:   []string{"GET /pix-keys"},
		Faults: []scenario.Fault{{ID: "lat", Type: scenario.FaultLatency, StartSeconds: 20, DurationSeconds: 20, Params: map[string]string{"latency": "500"}}},
		Criteria: []Criterion{
			{Metric: MetricP95, Scope: ScopeFault, Fault: "lat", Op: OpGT, Value: 2000},
			{Metric: MetricRecovery, Scope: ScopeFault, Fault: "lat", Op: OpLTE, Value: 10},
		},
	}
	sc, err := p.Apply(base())
	if err != nil {
		t.Fatal(err)
	}
	ev := Evaluate(p.Criteria, runData(sc, 100, 3000, 400, 0))
	if !ev.Valid || !ev.Reproduced {
		t.Fatalf("esperava reproduzido: %+v", ev)
	}
	if *ev.Results[0].Measured != 3000 || *ev.Results[1].Measured != 0 {
		t.Fatalf("medidas erradas: %+v", ev.Results)
	}
	ev = Evaluate(p.Criteria, runData(sc, 100, 900, 400, 0))
	if !ev.Valid || ev.Reproduced || ev.Results[0].Holds {
		t.Fatalf("p95 de 900 ms não deveria reproduzir: %+v", ev)
	}
}

func TestEvaluateSaturationIsSymptom(t *testing.T) {
	p := Plan{Criteria: []Criterion{{Metric: MetricP95, Scope: ScopeSteady, Op: OpGT, Value: 800}}}
	sc, err := p.Apply(base())
	if err != nil {
		t.Fatal(err)
	}
	ev := Evaluate(p.Criteria, runData(sc, 100, 100, 300, 500))
	if !ev.Valid || !ev.Saturated || !ev.Reproduced {
		t.Fatalf("gerador saturado deveria contar como lentidão: %+v", ev)
	}
}

func TestEvaluateInvalidFault(t *testing.T) {
	p := Plan{Mode: scenario.ModeBoth, Faults: []scenario.Fault{{ID: "k", Type: scenario.FaultKillRestart, StartSeconds: 20, DurationSeconds: 20}},
		Criteria: []Criterion{{Metric: MetricRecovery, Scope: ScopeFault, Fault: "k", Op: OpGT, Value: 30}}}
	sc, err := p.Apply(base())
	if err != nil {
		t.Fatal(err)
	}
	d := runData(sc, 100, 100, 100, 0)
	d.Events[0].State = store.FaultFailed
	if ev := Evaluate(p.Criteria, d); ev.Valid || ev.Reproduced {
		t.Fatalf("falha não aplicada deveria invalidar: %+v", ev)
	}
}

func TestDecide(t *testing.T) {
	ok := Evaluation{Valid: true, Reproduced: true}
	no := Evaluation{Valid: true}
	bad := Evaluation{Invalid: "x"}
	cases := []struct {
		evals []Evaluation
		want  Outcome
		more  bool
	}{
		{[]Evaluation{ok, ok}, Confirmed, false},
		{[]Evaluation{no, no}, Refuted, false},
		{[]Evaluation{ok, no}, Inconclusive, false},
		{[]Evaluation{ok, bad}, Inconclusive, true},
		{[]Evaluation{ok, bad, bad, bad}, Inconclusive, false},
	}
	for i, c := range cases {
		if got := Decide(c.evals, 2); got.Outcome != c.want {
			t.Errorf("%d: %s, esperava %s (%s)", i, got.Outcome, c.want, got.Reason)
		}
		if got := NeedMore(c.evals, 2); got != c.more {
			t.Errorf("%d: NeedMore %v", i, got)
		}
	}
}

func TestApplyAddsVictimUser(t *testing.T) {
	p := Plan{Users: []scenario.Credential{{Username: "maria", Password: "maria123"}},
		Criteria: []Criterion{{Metric: MetricP95, Scope: ScopeSteady, Op: OpGT, Value: 1}}}
	if _, err := p.Apply(base()); err == nil {
		t.Fatal("usuário extra sem login no cenário deveria falhar")
	}
	b := base()
	b.Auth = &scenario.Auth{Users: []scenario.Credential{{Username: "carga0001", Password: "x"}},
		Login:  scenario.Step{Name: "login", Method: "POST", Path: "/login", Extract: []scenario.Extract{{Name: "token", From: scenario.FromJSON, Path: "token"}}},
		Header: "Authorization", Value: "Bearer {{token}}"}
	sc, err := p.Apply(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Auth.Users) != 2 || !sc.Auth.Users[1].OnlyAs || len(b.Auth.Users) != 1 {
		t.Fatalf("usuário extra errado: %+v (base %+v)", sc.Auth.Users, b.Auth.Users)
	}
}

// Invariantes no plano (Etapa 2): somam-se às do cenário e o critério conta as violações, na
// execução inteira ou só enquanto a falha esteve ativa.
func TestInvariantViolations(t *testing.T) {
	inv := scenario.Invariant{ID: "i1", Name: "sem token não passa", Kind: scenario.InvariantAuth,
		Check: []scenario.Step{{Name: "sem token", Method: "GET", Path: "/pix-keys", NoAuth: true,
			Asserts: []scenario.Assertion{{Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: "401"}}}}}
	p := Plan{
		Mode:       scenario.ModeBoth,
		Invariants: []scenario.Invariant{inv},
		Faults:     []scenario.Fault{{ID: "lat", Type: scenario.FaultLatency, StartSeconds: 20, DurationSeconds: 20, Params: map[string]string{"latency": "500"}}},
		Criteria: []Criterion{
			{Metric: MetricInvariants, Scope: ScopeFault, Fault: "lat", Request: "sem token não passa", Op: OpGT, Value: 0},
			{Metric: MetricInvariants, Scope: ScopeRun, Op: OpGT, Value: 0},
		},
	}
	b := base()
	sc, err := p.Apply(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Invariants) != 1 || len(b.Invariants) != 0 {
		t.Fatalf("invariantes: %+v / base %+v", sc.Invariants, b.Invariants)
	}
	d := runData(sc, 100, 300, 300, 0)
	d.Invariants = []store.InvariantRun{{ID: "i1", Evals: []store.InvariantEval{
		{T: 5, Outcome: store.InvariantHeld}, {T: 25, Outcome: store.InvariantViolated}, {T: 30, Outcome: store.InvariantViolated},
		{T: 50, Outcome: store.InvariantHeld}, {T: 61, Outcome: store.InvariantHeld, Final: true}}}}
	ev := Evaluate(p.Criteria, d)
	if !ev.Reproduced || *ev.Results[0].Measured != 2 || *ev.Results[1].Measured != 2 {
		t.Fatalf("violações: %+v", ev.Results)
	}
	// Só fora da falha: na falha a regra foi conferida e valeu, na execução não.
	d.Invariants[0].Evals[1].T, d.Invariants[0].Evals[2].T = 45, 50
	ev = Evaluate(p.Criteria, d)
	if ev.Reproduced || !ev.Results[0].Unknown || !ev.Results[1].Holds {
		t.Fatalf("sem avaliação durante a falha, o trecho não foi medido: %+v", ev.Results)
	}
	d.Invariants[0].Evals = append(d.Invariants[0].Evals, store.InvariantEval{T: 30, Outcome: store.InvariantHeld})
	ev = Evaluate(p.Criteria, d)
	if ev.Reproduced || ev.Results[0].Measured == nil || *ev.Results[0].Measured != 0 || !ev.Results[1].Holds {
		t.Fatalf("fora da falha: %+v", ev.Results)
	}
	// Sem avaliação conclusiva, não dá para medir.
	d.Invariants = nil
	if ev := Evaluate(p.Criteria, d); !ev.Results[1].Unknown || ev.Reproduced {
		t.Fatalf("sem avaliações: %+v", ev.Results)
	}
	// Critério de invariante sem invariante no cenário, ou com uma que não existe.
	if _, err := (Plan{Criteria: []Criterion{{Metric: MetricInvariants, Scope: ScopeRun, Op: OpGT}}}).Apply(base()); err == nil {
		t.Fatal("invariant_violations sem invariantes deveria ser recusado")
	}
	p.Criteria[0].Request = "outra"
	if _, err := p.Apply(base()); err == nil || !strings.Contains(err.Error(), "outra") {
		t.Fatalf("invariante inexistente: %v", err)
	}
}

func TestApplyUsersPerRun(t *testing.T) {
	p := Plan{UsersPerRun: 5, Users: []scenario.Credential{{Username: "maria", Password: "m"}}, Criteria: []Criterion{{Metric: MetricP95, Scope: ScopeSteady, Op: OpGT, Value: 800}}}
	if _, err := p.Apply(base()); err == nil {
		t.Fatal("usersPerRun sem login no cenário deveria ser recusado")
	}
	b := base()
	b.Auth = &scenario.Auth{Users: []scenario.Credential{{Username: "u1", Password: "x"}, {Username: "u2", Password: "x"}, {Username: "u3", Password: "x"}, {Username: "u4", Password: "x"}, {Username: "u5", Password: "x"}, {Username: "u6", Password: "x"}},
		Login:  scenario.Step{Name: "login", Method: "POST", Path: "/login", Extract: []scenario.Extract{{Name: "token", From: scenario.FromJSON, Path: "token"}}},
		Header: "Authorization", Value: "Bearer {{token}}"}
	sc, err := p.Apply(b)
	if err != nil {
		t.Fatal(err)
	}
	if sc.Auth.UsersPerRun != 5 || len(sc.Auth.Users) != 7 || b.Auth.UsersPerRun != 0 || len(b.Auth.Users) != 6 {
		t.Fatalf("login derivado %+v, base %+v", sc.Auth, b.Auth)
	}
}
