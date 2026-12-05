package hypothesis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/runner"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

// Draft é uma hipótese como a IA devolveu, antes de virar registro.
type Draft struct {
	Axis       Axis
	Title      string
	Suspicion  string
	Prediction string
	Evidence   []CodeRef
	Plan       oracle.Plan
}

// GenResult é o que a geração devolve (internal/hypothesis/generate.go, com a IA).
type GenResult struct {
	Overview  string
	Drafts    []Draft
	Code      *Code
	Provider  string
	Usage     ai.Response
	BaseRunID string
}

// GenFunc lê o código e devolve as hipóteses. Quem chama já escolheu o provedor e baixou o código.
type GenFunc func(ctx context.Context, sc scenario.Scenario) (GenResult, error)

// Erros do gerenciador.
var (
	ErrBusy     = errors.New("a hipótese já está na fila ou rodando")
	ErrNotDone  = errors.New("espere o experimento da hipótese terminar (ou aborte)")
	ErrGenBusy  = errors.New("já há uma geração de hipóteses em andamento para este cenário")
	ErrNotFound = store.ErrNotFound
)

// GenTimeout limita uma geração (a IA lê o código com ferramentas, o que leva alguns minutos).
const GenTimeout = 15 * time.Minute

// Manager guarda as hipóteses, gera novas com a IA e roda os experimentos, um por vez.
type Manager struct {
	Store     *store.Store
	Runs      experiment.Runs
	Scenarios interface {
		GetScenario(ctx context.Context, id string) (scenario.Scenario, error)
	}
	// Check aplica as travas do ambiente (alvos e namespaces permitidos) ao cenário derivado.
	Check func(scenario.Scenario) error
	// Poll é o intervalo das consultas; BusyWait, quanto esperar o app ficar livre.
	Poll     time.Duration
	BusyWait time.Duration

	mu      sync.Mutex
	queue   []string
	working bool
	active  string
	cancel  context.CancelFunc
	runID   string
	gens    map[string]bool // cenários com geração em andamento
}

// NewManager cria o gerenciador.
func NewManager(s *store.Store, r experiment.Runs, sc interface {
	GetScenario(ctx context.Context, id string) (scenario.Scenario, error)
}) *Manager {
	return &Manager{Store: s, Runs: r, Scenarios: sc, Poll: time.Second, BusyWait: 3 * time.Hour, gens: map[string]bool{}}
}

func (m *Manager) save(h *Hypothesis) {
	if err := m.Store.SaveHypothesis(context.Background(), h.ID, h.ScenarioID, h.GenerationID, string(h.Status), h.CreatedAt, h); err != nil {
		log.Printf("hipótese %s: salvando: %v", h.ID, err)
	}
}

func (m *Manager) saveGen(g *Generation) {
	if err := m.Store.SaveHypothesisGeneration(context.Background(), g.ID, g.ScenarioID, string(g.Status), g.CreatedAt, g); err != nil {
		log.Printf("geração %s: salvando: %v", g.ID, err)
	}
}

// Get lê uma hipótese.
func (m *Manager) Get(ctx context.Context, id string) (Hypothesis, error) {
	var h Hypothesis
	return h, m.Store.Hypothesis(ctx, id, &h)
}

// List devolve as hipóteses (filtros vazios não filtram), da mais recente para a mais antiga
// e, dentro de uma geração, pela prioridade.
func (m *Manager) List(ctx context.Context, scenarioID, generationID string, limit int) ([]Hypothesis, error) {
	raw, err := m.Store.Hypotheses(ctx, scenarioID, generationID, "", limit)
	if err != nil {
		return nil, err
	}
	out := make([]Hypothesis, 0, len(raw))
	for _, r := range raw {
		var h Hypothesis
		if err := json.Unmarshal(r, &h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// GetGeneration lê uma geração.
func (m *Manager) GetGeneration(ctx context.Context, id string) (Generation, error) {
	var g Generation
	return g, m.Store.HypothesisGeneration(ctx, id, &g)
}

// Generations devolve as gerações de um cenário, da mais recente para a mais antiga.
func (m *Manager) Generations(ctx context.Context, scenarioID string, limit int) ([]Generation, error) {
	raw, err := m.Store.HypothesisGenerations(ctx, scenarioID, "", limit)
	if err != nil {
		return nil, err
	}
	out := make([]Generation, 0, len(raw))
	for _, r := range raw {
		var g Generation
		if err := json.Unmarshal(r, &g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// Recover marca como interrompido o que estava em andamento quando o backend caiu: uma
// execução pela metade não serve de evidência.
func (m *Manager) Recover(ctx context.Context) {
	for _, st := range []Status{Queued, Running} {
		raw, err := m.Store.Hypotheses(ctx, "", "", string(st), 500)
		if err != nil {
			log.Printf("hipóteses: recuperando: %v", err)
			return
		}
		for _, r := range raw {
			var h Hypothesis
			if json.Unmarshal(r, &h) != nil {
				continue
			}
			h.Status, h.Error = Failed, "interrompida: o backend reiniciou no meio do experimento"
			now := time.Now().UTC()
			h.EndedAt = &now
			m.save(&h)
		}
	}
	raw, err := m.Store.HypothesisGenerations(ctx, "", string(GenRunning), 500)
	if err != nil {
		return
	}
	for _, r := range raw {
		var g Generation
		if json.Unmarshal(r, &g) != nil {
			continue
		}
		g.Status, g.Error = GenFailed, "interrompida: o backend reiniciou durante a geração"
		now := time.Now().UTC()
		g.EndedAt = &now
		m.saveGen(&g)
	}
}

// Generate registra uma geração e roda gen em segundo plano. Devolve a geração em andamento;
// as hipóteses aparecem quando ela termina.
func (m *Manager) Generate(sc scenario.Scenario, by string, gen GenFunc) (Generation, error) {
	m.mu.Lock()
	if m.gens[sc.ID] {
		m.mu.Unlock()
		return Generation{}, ErrGenBusy
	}
	m.gens[sc.ID] = true
	m.mu.Unlock()
	g := Generation{ID: runner.NewID(), ScenarioID: sc.ID, Status: GenRunning, CreatedBy: by, CreatedAt: time.Now().UTC()}
	m.saveGen(&g)
	run := g // a goroutine mexe na própria cópia; quem chamou recebe o estado inicial
	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.gens, sc.ID)
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), GenTimeout)
		defer cancel()
		res, err := gen(ctx, sc)
		m.finishGen(&run, sc, res, err)
	}()
	return g, nil
}

func (m *Manager) finishGen(g *Generation, sc scenario.Scenario, res GenResult, err error) {
	now := time.Now().UTC()
	g.EndedAt = &now
	if err != nil {
		g.Status, g.Error = GenFailed, err.Error()
		m.saveGen(g)
		return
	}
	g.Overview, g.Code, g.Provider, g.BaseRunID = res.Overview, res.Code, res.Provider, res.BaseRunID
	usage := res.Usage
	g.Usage = &usage
	for i, d := range res.Drafts {
		h := Hypothesis{
			ID: runner.NewID(), ScenarioID: sc.ID, GenerationID: g.ID, Priority: i + 1,
			Axis: d.Axis, Title: d.Title, Suspicion: d.Suspicion, Prediction: d.Prediction, Evidence: d.Evidence,
			Code: res.Code, Plan: d.Plan, Trials: []oracle.Evaluation{},
			// A ordem de criação segue a prioridade: a lista sai ordenada sem outro campo.
			CreatedAt: now.Add(-time.Duration(i) * time.Millisecond),
		}
		m.validate(&h, sc)
		m.save(&h)
		g.Count++
	}
	g.Status = GenDone
	m.saveGen(g)
}

// validate confere o plano contra o cenário: Proposed se roda, NotRunnable se não.
func (m *Manager) validate(h *Hypothesis, sc scenario.Scenario) {
	h.Invalid = ""
	derived, err := h.Plan.Apply(sc)
	if err == nil && m.Check != nil {
		err = m.Check(derived)
	}
	if err != nil {
		h.Invalid, h.Status = err.Error(), NotRunnable
		return
	}
	h.Status = Proposed
}

// Derived devolve o cenário que o experimento da hipótese roda, a partir do cenário atual.
func (m *Manager) Derived(ctx context.Context, h Hypothesis) (scenario.Scenario, error) {
	sc, err := m.Scenarios.GetScenario(ctx, h.ScenarioID)
	if err != nil {
		return sc, err
	}
	derived, err := h.Plan.Apply(sc)
	if err != nil {
		return derived, err
	}
	derived.Name = sc.Name + " · hipótese: " + h.Title
	if m.Check != nil {
		if err := m.Check(derived); err != nil {
			return derived, err
		}
	}
	return derived, nil
}

// UpdatePlan troca o plano (uma pessoa ajustou o que a IA propôs). As execuções anteriores
// eram de outro plano e saem da conta.
func (m *Manager) UpdatePlan(ctx context.Context, id string, p oracle.Plan, by string) (Hypothesis, error) {
	h, err := m.Get(ctx, id)
	if err != nil {
		return h, err
	}
	if !h.Status.Done() {
		return h, ErrNotDone
	}
	sc, err := m.Scenarios.GetScenario(ctx, h.ScenarioID)
	if err != nil {
		return h, err
	}
	h.Plan, h.PlanEditedBy = p, by
	h.Trials, h.Decision, h.Error, h.StartedAt, h.EndedAt = []oracle.Evaluation{}, nil, "", nil, nil
	m.validate(&h, sc)
	m.save(&h)
	return h, nil
}

// Dismiss descarta a hipótese (ou a traz de volta, com dismiss=false).
func (m *Manager) Dismiss(ctx context.Context, id string, dismiss bool) (Hypothesis, error) {
	h, err := m.Get(ctx, id)
	if err != nil {
		return h, err
	}
	if !h.Status.Done() {
		return h, ErrNotDone
	}
	if dismiss {
		h.Status = Dismissed
	} else {
		sc, err := m.Scenarios.GetScenario(ctx, h.ScenarioID)
		if err != nil {
			return h, err
		}
		m.validate(&h, sc)
		if h.Decision != nil && h.Invalid == "" {
			h.Status = statusOf(h.Decision.Outcome)
		}
	}
	m.save(&h)
	return h, nil
}

// Link registra uma tentativa de correção ou o cenário de regressão da hipótese.
func (m *Manager) Link(ctx context.Context, id, fixID, regressionScenarioID string) (Hypothesis, error) {
	h, err := m.Get(ctx, id)
	if err != nil {
		return h, err
	}
	if fixID != "" {
		h.FixIDs = append(h.FixIDs, fixID)
	}
	if regressionScenarioID != "" {
		h.RegressionScenarioID = regressionScenarioID
	}
	m.save(&h)
	return h, nil
}

// Run põe o experimento da hipótese na fila. Rodar de novo recomeça a conta.
func (m *Manager) Run(ctx context.Context, id, by string) (Hypothesis, error) {
	h, err := m.Get(ctx, id)
	if err != nil {
		return h, err
	}
	if !h.Status.Done() {
		return h, ErrBusy
	}
	if h.Status == Dismissed {
		return h, errors.New("a hipótese foi descartada; traga-a de volta antes de rodar")
	}
	if _, err := m.Derived(ctx, h); err != nil {
		h.Invalid, h.Status = err.Error(), NotRunnable
		m.save(&h)
		return h, fmt.Errorf("o plano não roda no cenário atual: %w", err)
	}
	h.Invalid, h.Status, h.Error, h.RunBy = "", Queued, "", by
	h.Trials, h.Decision, h.StartedAt, h.EndedAt = []oracle.Evaluation{}, nil, nil, nil
	m.save(&h)
	m.mu.Lock()
	m.queue = append(m.queue, h.ID)
	if !m.working {
		m.working = true
		go m.work()
	}
	m.mu.Unlock()
	return h, nil
}

// Abort tira da fila ou interrompe o experimento em andamento.
func (m *Manager) Abort(ctx context.Context, id string) error {
	m.mu.Lock()
	for i, q := range m.queue {
		if q == id {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			m.mu.Unlock()
			h, err := m.Get(ctx, id)
			if err != nil {
				return err
			}
			h.Status = Proposed
			m.save(&h)
			return nil
		}
	}
	if m.active != id {
		m.mu.Unlock()
		return errors.New("a hipótese não está rodando")
	}
	cancel, runID := m.cancel, m.runID
	m.mu.Unlock()
	cancel()
	if runID != "" {
		_ = m.Runs.Abort(ctx, runID)
	}
	return nil
}

func (m *Manager) work() {
	for {
		m.mu.Lock()
		if len(m.queue) == 0 {
			m.working = false
			m.mu.Unlock()
			return
		}
		id := m.queue[0]
		m.queue = m.queue[1:]
		ctx, cancel := context.WithCancel(context.Background())
		m.active, m.cancel = id, cancel
		m.mu.Unlock()
		m.execute(ctx, id)
		cancel()
		m.mu.Lock()
		m.active, m.cancel, m.runID = "", nil, ""
		m.mu.Unlock()
	}
}

func statusOf(o oracle.Outcome) Status {
	switch o {
	case oracle.Confirmed:
		return Confirmed
	case oracle.Refuted:
		return Refuted
	}
	return Inconclusive
}

func (m *Manager) execute(ctx context.Context, id string) {
	h, err := m.Get(context.Background(), id)
	if err != nil || h.Status != Queued {
		return
	}
	now := time.Now().UTC()
	h.Status, h.StartedAt = Running, &now
	m.save(&h)
	end := func(st Status, msg string) {
		t := time.Now().UTC()
		h.Status, h.Error, h.EndedAt = st, msg, &t
		m.save(&h)
	}
	// O cenário é lido uma vez: todas as execuções rodam o mesmo experimento.
	sc, err := m.Derived(ctx, h)
	if err != nil {
		end(Failed, "o plano não roda no cenário atual: "+err.Error())
		return
	}
	reps := h.Plan.Reps()
	for oracle.NeedMore(h.Trials, reps) {
		d, err := m.runOne(ctx, h.ID, sc)
		if ctx.Err() != nil {
			end(Failed, "abortada")
			return
		}
		if err != nil {
			end(Failed, err.Error())
			return
		}
		h.Trials = append(h.Trials, oracle.Evaluate(h.Plan.Criteria, d))
		m.save(&h)
	}
	dec := oracle.Decide(h.Trials, reps)
	h.Decision = &dec
	end(statusOf(dec.Outcome), "")
}

// runOne dispara uma execução (esperando a vez, se o app estiver ocupado) e devolve o resultado.
func (m *Manager) runOne(ctx context.Context, hypID string, sc scenario.Scenario) (experiment.RunData, error) {
	var run store.Run
	deadline := time.Now().Add(m.BusyWait)
	for {
		var err error
		run, err = m.Runs.Start(ctx, sc)
		if err == nil {
			break
		}
		if !errors.Is(err, runner.ErrBusy) {
			return experiment.RunData{}, fmt.Errorf("a execução não iniciou: %w", err)
		}
		if time.Now().After(deadline) {
			return experiment.RunData{}, errors.New("o app ficou ocupado com outras execuções por tempo demais")
		}
		select {
		case <-ctx.Done():
			return experiment.RunData{}, ctx.Err()
		case <-time.After(2 * m.Poll):
		}
	}
	m.mu.Lock()
	m.runID = run.ID
	m.mu.Unlock()
	if ctx.Err() != nil {
		_ = m.Runs.Abort(context.Background(), run.ID)
	}
	bg := context.Background()
	if err := m.Store.TagHypothesisRun(bg, run.ID, hypID); err != nil {
		log.Printf("hipótese %s: marcando a execução %s: %v", hypID, run.ID, err)
	}
	for {
		got, err := m.Store.GetRun(bg, run.ID)
		if err != nil {
			return experiment.RunData{}, err
		}
		if got.Status != store.RunPending && got.Status != store.RunRunning {
			run = got
			break
		}
		time.Sleep(m.Poll)
	}
	m.mu.Lock()
	m.runID = ""
	m.mu.Unlock()
	return LoadRun(bg, m.Store, run)
}

// LoadRun lê o que o oráculo precisa de uma execução terminada.
func LoadRun(ctx context.Context, st *store.Store, run store.Run) (experiment.RunData, error) {
	d := experiment.RunData{Run: run}
	var err error
	if d.Windows, err = st.Windows(ctx, run.ID); err != nil {
		return d, err
	}
	if d.Events, err = st.FaultEvents(ctx, run.ID); err != nil {
		return d, err
	}
	if d.Summary, err = st.Summary(ctx, run.ID); err != nil {
		return d, err
	}
	if d.Versions, err = st.Versions(ctx, run.ID); err != nil {
		return d, err
	}
	d.Invariants, err = st.Invariants(ctx, run.ID)
	return d, err
}

// Busy diz se há experimento de hipótese rodando ou na fila (para a tela).
func (m *Manager) Busy() (active string, queued []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active, append([]string(nil), m.queue...)
}
