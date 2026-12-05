package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/abtest"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/runner"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

// Store é o que o Manager precisa do banco.
type Store interface {
	SaveGate(ctx context.Context, id, repo, status string, createdAt time.Time, v any) error
	Gate(ctx context.Context, id string, v any) error
	Gates(ctx context.Context, repo, status string, limit int) ([]json.RawMessage, error)
}

// Scenarios lê os cenários (o store.Store).
type Scenarios interface {
	GetScenario(ctx context.Context, id string) (scenario.Scenario, error)
	ListScenarios(ctx context.Context) ([]scenario.Scenario, error)
}

// Commenter escreve no PR (o ghpr.Client; nil = não comenta).
type Commenter interface {
	Comment(ctx context.Context, repo string, number int, body string) error
}

// ExperimentAborter interrompe o experimento em andamento (o experiment.Manager).
type ExperimentAborter interface {
	Abort(ctx context.Context, id string) error
}

// ErrInvalid marca um pedido que não pode virar gate (o erro diz por quê).
var ErrInvalid = errors.New("pedido de gate inválido")

// ErrNotRunning indica um abort de um gate que já terminou.
var ErrNotRunning = errors.New("o gate não está em andamento")

// Manager roda um gate por vez, em fila: cada um ocupa o ambiente efêmero e a fila de experimentos.
type Manager struct {
	Store       Store
	Scenarios   Scenarios
	Pipeline    *abtest.Pipeline
	Experiments ExperimentAborter
	Commenter   Commenter
	// Check aplica as travas do ambiente ao cenário (alvos permitidos); nil = sem travas.
	Check func(scenario.Scenario) error
	// AppURL é o endereço público do app, para os links do relatório ("" = sem links).
	AppURL string
	// Symptoms aplica o oráculo de uma hipótese quando o cenário é o de regressão dela (Etapa 3);
	// nil = só a estatística e os SLOs.
	Symptoms Symptoms

	mu      sync.Mutex
	queue   []string
	running bool
	cancels map[string]context.CancelFunc
	expOf   map[string]string // gate → experimento em andamento
}

// Symptoms julga se o sintoma de uma hipótese voltou na candidata (o hypothesis.Manager).
type Symptoms interface {
	Recheck(ctx context.Context, scenarioID string, e experiment.Experiment) (applies, block bool, reason string, err error)
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Ready diz por que o gate não pode rodar neste ambiente ("" = pode).
func (m *Manager) Ready() string {
	if m == nil || m.Pipeline == nil || m.Store == nil || m.Scenarios == nil {
		return "o gate de release não está configurado neste ambiente"
	}
	if m.Pipeline.Builder == nil || m.Pipeline.Envs == nil || m.Pipeline.Experiments == nil {
		return "o gate de release precisa do build pelo CI (PR_GITHUB_TOKEN) e do ambiente efêmero no Kubernetes"
	}
	return m.Pipeline.Envs.Ready()
}

func (m *Manager) save(g *Gate) {
	if err := m.Store.SaveGate(context.Background(), g.ID, g.Repo, string(g.Status), g.CreatedAt, g); err != nil {
		log.Printf("gate %s: salvando: %v", g.ID, err)
	}
}

// Get lê um gate.
func (m *Manager) Get(ctx context.Context, id string) (Gate, error) {
	var g Gate
	return g, m.Store.Gate(ctx, id, &g)
}

// List devolve os gates mais recentes (repo vazio = todos).
func (m *Manager) List(ctx context.Context, repo string, limit int) ([]Gate, error) {
	raw, err := m.Store.Gates(ctx, repo, "", limit)
	if err != nil {
		return nil, err
	}
	out := make([]Gate, 0, len(raw))
	for _, r := range raw {
		var g Gate
		if err := json.Unmarshal(r, &g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// specFor é o experimento do gate num cenário: a métrica dos SLOs (p95) com carga, a nota sem
// ela. As cópias são recém-criadas, e um Deployment novo mede diferente nas duas primeiras
// execuções com falha (Etapa 0b): elas não contam.
func specFor(sc scenario.Scenario, req Request) experiment.Spec {
	m := experiment.Metric{Name: experiment.MetricP95}
	if !sc.HasLoad() {
		m.Name = experiment.MetricScore
	}
	name := "Gate: " + req.Repo
	if req.PR > 0 {
		name += fmt.Sprintf("#%d", req.PR)
	}
	s := experiment.Spec{ScenarioID: sc.ID, Name: name + " · " + sc.Name, Metric: m, WarmupRuns: 2}
	s.Normalize()
	return s
}

// resolve acha os cenários do pedido e confere que todos servem para o gate.
func (m *Manager) resolve(ctx context.Context, req Request) ([]scenario.Scenario, error) {
	all, err := m.Scenarios.ListScenarios(ctx)
	if err != nil {
		return nil, err
	}
	sameRepo := func(sc scenario.Scenario) bool {
		return sc.Code != nil && strings.EqualFold(sc.Code.Repo, req.Repo)
	}
	var out []scenario.Scenario
	if len(req.Scenarios) == 0 {
		for _, sc := range all {
			if sameRepo(sc) && sc.Code.Gate {
				out = append(out, sc)
			}
		}
		if len(out) == 0 {
			return nil, invalid("nenhum cenário do repositório %s está marcado para o gate (em \"Código da aplicação\", marque \"Usar no gate de release\") e o pedido não disse quais rodar", req.Repo)
		}
		if len(out) > MaxScenarios {
			return nil, invalid("%d cenários marcados para o gate de %s; o máximo é %d", len(out), req.Repo, MaxScenarios)
		}
	} else {
		seen := map[string]bool{}
		for _, want := range req.Scenarios {
			var found *scenario.Scenario
			for i := range all { // pelo id; senão, pelo nome exato
				if all[i].ID == want {
					found = &all[i]
					break
				}
			}
			if found == nil {
				for i := range all {
					if all[i].Name == want {
						if found != nil {
							return nil, invalid("há mais de um cenário com o nome %q; use o id", want)
						}
						found = &all[i]
					}
				}
			}
			if found == nil {
				return nil, invalid("o cenário %q não existe", want)
			}
			if !sameRepo(*found) {
				return nil, invalid("o cenário %q não é do repositório %s (veja \"Código da aplicação\")", found.Name, req.Repo)
			}
			if !seen[found.ID] {
				seen[found.ID] = true
				out = append(out, *found)
			}
		}
	}
	first := out[0].Code
	for _, sc := range out {
		if err := sc.Validate(); err != nil {
			return nil, invalid("cenário %q: %v", sc.Name, err)
		}
		if why := m.Pipeline.Ready(sc); why != "" {
			return nil, invalid("cenário %q: %s", sc.Name, why)
		}
		if err := specFor(sc, req).Validate(sc); err != nil {
			return nil, invalid("cenário %q não serve para um experimento A/B: %v", sc.Name, err)
		}
		if m.Check != nil {
			if err := m.Check(sc); err != nil {
				return nil, invalid("cenário %q: %v", sc.Name, err)
			}
		}
		// As imagens são construídas uma vez e usadas em todos os cenários.
		if c := sc.Code; c.Image != first.Image || c.BuildWorkflow != first.BuildWorkflow || c.BuildRepo != first.BuildRepo || c.BuildBranch != first.BuildBranch {
			return nil, invalid("os cenários %q e %q constroem a aplicação de jeitos diferentes (workflow, imagem ou repositório do build); um gate usa um build só", out[0].Name, sc.Name)
		}
	}
	return out, nil
}

// Start valida o pedido e põe o gate na fila. by é quem pediu (usuário ou identidade do CI).
func (m *Manager) Start(ctx context.Context, req Request, by string) (Gate, error) {
	if why := m.Ready(); why != "" {
		return Gate{}, errors.New(why)
	}
	req.Normalize()
	if err := req.Validate(); err != nil {
		return Gate{}, invalid("%v", err)
	}
	scs, err := m.resolve(ctx, req)
	if err != nil {
		return Gate{}, err
	}
	g := Gate{ID: runner.NewID(), Request: req, Status: Queued, RequestedBy: by, CreatedAt: time.Now().UTC(), Results: []ScenarioResult{}}
	for i, sc := range scs {
		g.Results = append(g.Results, ScenarioResult{ScenarioID: sc.ID, Name: sc.Name, Metric: specFor(sc, req).Metric.Name,
			EnvID: fmt.Sprintf("%s%02d", g.ID[:12], i), Reasons: []string{}, CleanedUp: true})
	}
	g.Summary = "na fila"
	if err := m.Store.SaveGate(ctx, g.ID, g.Repo, string(g.Status), g.CreatedAt, g); err != nil {
		return Gate{}, err
	}
	m.mu.Lock()
	m.queue = append(m.queue, g.ID)
	if !m.running {
		m.running = true
		go m.work()
	}
	m.mu.Unlock()
	return g, nil
}

func (m *Manager) work() {
	for {
		m.mu.Lock()
		if len(m.queue) == 0 {
			m.running = false
			m.mu.Unlock()
			return
		}
		id := m.queue[0]
		m.queue = m.queue[1:]
		ctx, cancel := context.WithCancel(context.Background())
		if m.cancels == nil {
			m.cancels, m.expOf = map[string]context.CancelFunc{}, map[string]string{}
		}
		m.cancels[id] = cancel
		m.mu.Unlock()

		if g, err := m.Get(context.Background(), id); err == nil && g.Status == Queued {
			m.execute(ctx, &g)
		}
		cancel()
		m.mu.Lock()
		delete(m.cancels, id)
		delete(m.expOf, id)
		m.mu.Unlock()
	}
}

// Abort interrompe um gate na fila ou em andamento (e o experimento dele).
func (m *Manager) Abort(ctx context.Context, id string) error {
	g, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if g.Status == Done {
		return ErrNotRunning
	}
	m.mu.Lock()
	cancel, exp := m.cancels[id], m.expOf[id]
	for i, q := range m.queue {
		if q == id {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
	if cancel == nil { // ainda na fila: termina aqui
		m.finish(&g, NoResult, "abortado antes de começar")
		return nil
	}
	cancel()
	if exp != "" && m.Experiments != nil {
		if err := m.Experiments.Abort(ctx, exp); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// Recover encerra os gates que estavam na fila ou rodando quando o backend parou. As cópias no
// cluster são apagadas pela limpeza do ambiente efêmero na subida.
func (m *Manager) Recover(ctx context.Context) {
	for _, st := range []Status{Queued, Running} {
		raw, err := m.Store.Gates(ctx, "", string(st), 100)
		if err != nil {
			log.Printf("recover: gates: %v", err)
			return
		}
		for _, r := range raw {
			var g Gate
			if json.Unmarshal(r, &g) != nil {
				continue
			}
			m.finish(&g, NoResult, "interrompido: o backend reiniciou durante o gate")
			log.Printf("recover: gate %s marcado como interrompido", g.ID)
		}
	}
}

// finish encerra o gate com a decisão e escreve no PR.
func (m *Manager) finish(g *Gate, d Decision, errMsg string) {
	now := time.Now().UTC()
	g.Status, g.Decision, g.Error, g.EndedAt = Done, d, errMsg, &now
	switch d {
	case Approved:
		g.Summary = "aprovado"
	case Blocked:
		var why []string
		for _, r := range g.Results {
			if r.Decision == Blocked && len(r.Reasons) > 0 {
				why = append(why, r.Name+": "+r.Reasons[0])
			}
		}
		g.Summary = "barrado: " + strings.Join(why, "; ")
	default:
		g.Summary = "sem decisão: " + errMsg
	}
	m.save(g)
	if m.Commenter != nil && g.PR > 0 {
		if err := m.Commenter.Comment(context.Background(), g.Repo, g.PR, Markdown(*g, m.AppURL)); err != nil {
			log.Printf("gate %s: comentando no PR: %v", g.ID, err)
		} else {
			g.Commented = true
			m.save(g)
		}
	}
}

func (m *Manager) execute(ctx context.Context, g *Gate) {
	now := time.Now().UTC()
	g.Status, g.StartedAt, g.Stage, g.Summary = Running, &now, abtest.StageBuilding, "construindo as imagens"
	m.save(g)
	var mu sync.Mutex // os builds correm em paralelo e avisam progresso
	saveLocked := func() { mu.Lock(); m.save(g); mu.Unlock() }

	// Os cenários são relidos: podem ter mudado enquanto o gate esperava na fila.
	scs := make([]scenario.Scenario, len(g.Results))
	for i, r := range g.Results {
		sc, err := m.Scenarios.GetScenario(ctx, r.ScenarioID)
		if err != nil {
			m.finish(g, NoResult, fmt.Sprintf("o cenário %q não existe mais", r.Name))
			return
		}
		scs[i] = sc
	}
	code := *scs[0].Code
	tag := "nac-gate-" + g.ID
	err := m.Pipeline.Build(ctx, code, g.Repo, abtest.Version{Ref: g.Base, Tag: tag + "-a"}, abtest.Version{Ref: g.Head, Tag: tag + "-b"}, &g.Images, saveLocked)
	if err != nil {
		m.finish(g, NoResult, abortedOr(ctx, err.Error()))
		return
	}

	for i, sc := range scs {
		r := &g.Results[i]
		r.CleanedUp = false
		spec := specFor(sc, g.Request)
		res, err := m.Pipeline.Compare(ctx, r.EnvID, sc, spec, g.ImageA, g.ImageB, func(s abtest.Stage, expID string) {
			g.Stage, r.Stage = s, s
			g.Summary = fmt.Sprintf("%s: %s", sc.Name, stageText[string(s)])
			if expID != "" {
				r.ExperimentID = expID
				m.mu.Lock()
				if m.expOf != nil {
					m.expOf[g.ID] = expID
				}
				m.mu.Unlock()
			}
			m.save(g)
		})
		r.CleanedUp = res.CleanedUp
		if res.CleanupError != "" {
			r.Note = "As cópias não foram apagadas do cluster: " + res.CleanupError
		}
		if err != nil {
			r.Stage, r.Decision = abtest.StageFailed, NoResult
			r.Reasons = append(r.Reasons, abortedOr(ctx, err.Error()))
			m.save(g)
			m.finish(g, NoResult, abortedOr(ctx, fmt.Sprintf("cenário %q: %v", sc.Name, err)))
			return
		}
		j := Judge(res.Experiment, g.Inconclusive)
		if m.Symptoms != nil && j.Decision != NoResult {
			// Cenário de regressão de uma hipótese: o sintoma voltar barra, como um SLO que reprova.
			applies, block, why, err := m.Symptoms.Recheck(ctx, sc.ID, res.Experiment)
			switch {
			case err != nil:
				j.Reasons = append(j.Reasons, "o oráculo da hipótese não avaliou este cenário: "+err.Error())
			case applies:
				j.Reasons = append(j.Reasons, why)
				if block {
					j.Decision = Blocked
				}
			}
		}
		r.Stage, r.Outcome, r.Decision, r.Reasons, r.Regressions, r.Preexisting, r.Primary = abtest.StageDone, j.Outcome, j.Decision, j.Reasons, j.Regressions, j.Preexisting, j.Primary
		m.save(g)
		// Um cenário que barra já decide o gate: os outros só gastariam tempo de cluster.
		if r.Decision == Blocked && i < len(scs)-1 {
			for k := i + 1; k < len(scs); k++ {
				g.Results[k].Stage, g.Results[k].Note = abtest.StageSkipped, "não rodou: um cenário anterior já barrou a candidata"
			}
			break
		}
	}
	g.Stage = abtest.StageDone
	d := Combine(ranResults(g.Results))
	m.finish(g, d, "")
}

func ranResults(rs []ScenarioResult) []ScenarioResult {
	var out []ScenarioResult
	for _, r := range rs {
		if r.Stage != abtest.StageSkipped {
			out = append(out, r)
		}
	}
	return out
}

func abortedOr(ctx context.Context, msg string) string {
	if ctx.Err() != nil {
		return "abortado"
	}
	return msg
}
