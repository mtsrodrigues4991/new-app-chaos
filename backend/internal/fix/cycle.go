package fix

import (
	"context"
	"fmt"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/abtest"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stats"
)

// Etapas do ciclo depois do PR (as do abtest).
const (
	StageBuilding  = abtest.StageBuilding
	StageDeploying = abtest.StageDeploying
	StageTesting   = abtest.StageTesting
	StageDone      = abtest.StageDone
	StageFailed    = abtest.StageFailed  // o ciclo não chegou a um resultado (o PR continua aberto)
	StageSkipped   = abtest.StageSkipped // o ciclo não se aplica a esta tentativa (Note diz por quê)
)

// Cycle é o que acontece depois que a correção virou PR: provar (ou não) o ganho.
type Cycle struct {
	Stage abtest.Stage `json:"stage"`
	Note  string       `json:"note,omitempty"`
	// Imagens construídas pelo CI do repositório: A é o commit testado, B é o branch da correção.
	abtest.Images
	// O experimento e a decisão dele.
	ExperimentID string        `json:"experimentId,omitempty"`
	Outcome      stats.Outcome `json:"outcome,omitempty"`
	// Commented: o resultado foi escrito no PR. CleanedUp: as cópias foram apagadas do cluster.
	Commented bool `json:"commented"`
	// Oracle é o que os critérios da hipótese disseram nas duas versões (só com HypothesisID).
	Oracle    *OracleCheck `json:"oracle,omitempty"`
	CleanedUp bool         `json:"cleanedUp"`
}

// OracleCheck resume o oráculo da hipótese no re-teste: Outcome é "fixed", "not_fixed" ou
// "inconclusive"; o detalhe por execução fica na hipótese.
type OracleCheck struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// Hypotheses dá o experimento de uma hipótese e julga o re-teste pelos critérios dela (o
// hypothesis.Manager).
type Hypotheses interface {
	ScenarioFor(ctx context.Context, id string) (scenario.Scenario, error)
	Judge(ctx context.Context, id, fixID string, e experiment.Experiment) (outcome, reason string, err error)
}

// Builder constrói imagens no CI do repositório alvo e comenta no PR (o ghpr.Client).
type Builder interface {
	abtest.Builder
	Comment(ctx context.Context, repo string, number int, body string) error
}

// Envs sobe e apaga as cópias A e B (o ephemeral.Kube).
type Envs = abtest.Envs

// Experiments roda o experimento (o experiment.Manager).
type Experiments = abtest.Experiments

// Scenarios lê o cenário atual (o store.Store).
type Scenarios interface {
	GetScenario(ctx context.Context, id string) (scenario.Scenario, error)
}

// MetricFor traduz o texto "o que deve melhorar" da correção para a métrica do experimento.
// Na dúvida, p95: é a métrica dos SLOs.
func MetricFor(text string, sc scenario.Scenario) experiment.Metric {
	t := strings.ToLower(text)
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(t, p) {
				return true
			}
		}
		return false
	}
	if !sc.HasLoad() {
		return experiment.Metric{Name: experiment.MetricScore}
	}
	switch {
	case has("p99"):
		return experiment.Metric{Name: experiment.MetricP99}
	case has("p90"):
		// Etapa 0b, ciclo 3: a IA disse "p90" e, sem essa métrica, o re-teste decidiu pelo p95.
		return experiment.Metric{Name: experiment.MetricP90}
	case has("p50", "mediana"):
		return experiment.Metric{Name: experiment.MetricP50}
	case has("error_rate", "taxa de erro", "erros", "5xx"):
		return experiment.Metric{Name: experiment.MetricErrorRate}
	case has("score", "nota") && sc.HasChaos():
		return experiment.Metric{Name: experiment.MetricScore}
	case has("avg", "média", "media"):
		return experiment.Metric{Name: experiment.MetricAvg}
	}
	return experiment.Metric{Name: experiment.MetricP95}
}

func (m *Manager) pipeline() *abtest.Pipeline {
	if m.Builder == nil || m.Envs == nil || m.Experiments == nil {
		return nil
	}
	return &abtest.Pipeline{Builder: m.Builder, Envs: m.Envs, Experiments: m.Experiments, Poll: m.CyclePoll}
}

// cycle roda depois do PR aberto. Nada aqui muda o estado da tentativa (o PR existe e continua
// existindo): o que acontece fica em a.Cycle. As cópias são apagadas em qualquer desfecho.
func (m *Manager) cycle(ctx context.Context, a *Attempt) {
	skip := func(why string) {
		a.Cycle = &Cycle{Stage: StageSkipped, Note: why, CleanedUp: true}
		m.save(a)
	}
	p := m.pipeline()
	if p == nil || m.Scenarios == nil {
		skip("o ciclo de re-teste não está configurado neste ambiente")
		return
	}
	sc, err := m.Scenarios.GetScenario(ctx, a.ScenarioID)
	if err != nil {
		skip("o cenário da execução não existe mais")
		return
	}
	hyp := a.HypothesisID != "" && m.Hypotheses != nil
	if hyp {
		// O re-teste roda o experimento da hipótese (o mesmo que a confirmou), não o cenário base.
		if sc, err = m.Hypotheses.ScenarioFor(ctx, a.HypothesisID); err != nil {
			skip("o experimento da hipótese não roda no cenário atual: " + err.Error())
			return
		}
	}
	if why := p.Ready(sc); why != "" {
		if sc.Code == nil || sc.Code.BuildWorkflow == "" || sc.Code.Image == "" {
			why += ": o ciclo para no PR"
		}
		skip(why)
		return
	}
	// As cópias A e B são sempre recém-criadas, e um Deployment novo mede diferente nas primeiras
	// execuções com falha (Etapa 0b): as duas primeiras de cada lado não contam.
	spec := experiment.Spec{ScenarioID: sc.ID, Name: "Correção: " + a.Title, Metric: MetricFor(a.Metric, sc), WarmupRuns: 2}
	if hyp {
		// Quem decide é o oráculo da hipótese; a métrica do A/B é complemento. O mínimo da
		// estatística basta e o teto fica perto dele, para o re-teste caber numa demonstração.
		spec.Name = "Correção da hipótese: " + a.Title
		spec.MinRuns, spec.MaxRuns = stats.MinRuns, stats.MinRuns+1
		// O sintoma decide: uma correção que serializa (lock) e satura o gerador na taxa do
		// plano não pode sumir da conta (visto no pix em 05/12: B sem o sintoma em 5 de 5, mas
		// todas as execuções descartadas por saturação e o re-teste sem decisão).
		spec.KeepSaturated = true
	}
	spec.Normalize()
	if err := spec.Validate(sc); err != nil {
		skip("o cenário não serve para um experimento A/B: " + err.Error())
		return
	}

	c := &Cycle{Stage: StageBuilding, CleanedUp: true} // nada no cluster ainda
	a.Cycle = c
	m.save(a)
	fail := func(err error) {
		c.Stage, c.Note = StageFailed, err.Error()
		m.save(a)
		// O PR fica sabendo que o re-teste não aconteceu: silêncio pareceria "sem diferença".
		body := fmt.Sprintf("**new-app-chaos:** o re-teste automático desta correção não chegou a um resultado.\n\n%s\n\nO ganho desta mudança **não foi medido**.", err.Error())
		if m.Builder.Comment(ctx, a.Repo, a.PR.Number, body) == nil {
			c.Commented = true
			m.save(a)
		}
	}

	// A é o commit testado, B é o branch da correção. A tag de A leva a tentativa: o mesmo commit
	// reconstruído não sai com o mesmo digest, e um nó que já tinha a tag (IfNotPresent) rodaria a
	// imagem antiga ao lado da nova (Etapa 0, ciclo 2).
	code := *sc.Code
	code.Branch = a.BaseBranch
	err = p.Build(ctx, code, a.Repo,
		abtest.Version{Ref: a.Commit, Tag: fmt.Sprintf("nac-base-%s-%s", a.Commit[:12], a.ID)},
		abtest.Version{Ref: a.PR.Branch, Tag: "nac-fix-" + a.ID},
		&c.Images, func() { m.save(a) })
	if err != nil {
		fail(err)
		return
	}

	c.CleanedUp = false
	res, err := p.Compare(ctx, a.ID, sc, spec, c.ImageA, c.ImageB, func(s abtest.Stage, id string) {
		c.Stage = s
		if id != "" {
			c.ExperimentID = id
		}
		m.save(a)
	})
	c.CleanedUp = res.CleanedUp
	if res.CleanupError != "" {
		c.Note = "As cópias A e B não foram apagadas do cluster: " + res.CleanupError
	}
	if err != nil {
		if c.Note != "" {
			err = fmt.Errorf("%w. %s", err, c.Note)
		}
		fail(err)
		return
	}
	e := res.Experiment
	c.Outcome = e.Result.Outcome
	if hyp {
		if o, why, err := m.Hypotheses.Judge(ctx, a.HypothesisID, a.ID, e); err != nil {
			c.Oracle = &OracleCheck{Outcome: "inconclusive", Reason: "o oráculo da hipótese não avaliou o re-teste: " + err.Error()}
		} else {
			c.Oracle = &OracleCheck{Outcome: o, Reason: why}
		}
		m.save(a)
	}
	if err := m.Builder.Comment(ctx, a.Repo, a.PR.Number, resultComment(*a, e, m.AppURL)); err != nil {
		c.Stage, c.Note = StageFailed, strings.TrimSpace("o experimento decidiu, mas o comentário no PR falhou: "+err.Error()+" "+c.Note)
		m.save(a)
		return
	}
	c.Stage, c.Commented = StageDone, true
	m.save(a)
}

var outcomeText = map[stats.Outcome]string{
	stats.Improved:     "✅ **Melhorou**",
	stats.Worsened:     "❌ **Piorou**",
	stats.NoDifference: "➖ **Sem diferença**",
	stats.Inconclusive: "❔ **Inconclusivo**",
}

var oracleText = map[string]string{
	"fixed":        "✅ **Corrigida**",
	"not_fixed":    "❌ **Não corrigida**",
	"inconclusive": "❔ **Inconclusivo**",
}

var metricText = map[string]string{
	experiment.MetricP50: "p50 (ms)", experiment.MetricP90: "p90 (ms)", experiment.MetricP95: "p95 (ms)", experiment.MetricP99: "p99 (ms)", experiment.MetricAvg: "latência média (ms)",
	experiment.MetricErrorRate: "taxa de erro (%)", experiment.MetricScore: "nota de resiliência", experiment.MetricCPUPerRequest: "CPU por requisição",
}

// resultComment é o comentário do resultado no PR: a decisão, os números e o que a limita.
func resultComment(a Attempt, e experiment.Experiment, appURL string) string {
	r := e.Result
	var b strings.Builder
	fmt.Fprintf(&b, "## Resultado do experimento A/B: %s\n\n", outcomeText[r.Outcome])
	b.WriteString("O new-app-chaos rodou o mesmo teste contra a versão atual (A) e contra este PR (B), em execuções repetidas e intercaladas. A decisão é uma regra estatística, **sem IA**.\n\n")
	b.WriteString("| Métrica | A (mediana) | B (mediana) | Diferença | Intervalo de 95% | Decisão |\n|---|---|---|---|---|---|\n")
	row := func(name string, c stats.Comparison) {
		fmt.Fprintf(&b, "| %s | %.2f | %.2f | %+.2f (%+.1f%%) | %+.2f a %+.2f | %s |\n", name, c.MedianA, c.MedianB, c.Diff, c.DiffPct, c.Lo, c.Hi, outcomeText[c.Outcome])
	}
	row("**"+metricText[e.Metric.Name]+"** (principal)", r.Primary)
	for _, g := range r.Guards {
		row("guarda: "+metricText[g.Metric], g.Comparison)
	}
	if a.Cycle != nil && a.Cycle.Oracle != nil {
		o := a.Cycle.Oracle
		fmt.Fprintf(&b, "\n### Sintoma da hipótese: %s\n\nOs critérios da hipótese que esta correção quer resolver, nas mesmas execuções: %s\n", oracleText[o.Outcome], o.Reason)
		if appURL != "" {
			fmt.Fprintf(&b, "\nHipótese: %s/#/hipoteses/%s\n", strings.TrimRight(appURL, "/"), a.HypothesisID)
		}
	}
	fmt.Fprintf(&b, "\n- Execuções válidas: %d de A e %d de B (%d no total).\n", r.Primary.NA, r.Primary.NB, len(e.Runs))
	if a.Expected != "" {
		fmt.Fprintf(&b, "- Hipótese da correção: %s.\n", strings.TrimRight(a.Expected, "."))
	}
	if r.NoisePct != nil {
		fmt.Fprintf(&b, "- Piso de ruído do cenário (último teste A/A): %.1f%%.\n", *r.NoisePct)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "- %s\n", n)
	}
	if appURL != "" {
		fmt.Fprintf(&b, "\nDetalhes: %s/#/experimentos/%s\n", strings.TrimRight(appURL, "/"), e.ID)
	}
	b.WriteString("\nAs cópias usadas no teste foram apagadas do cluster. O merge continua sendo uma decisão sua.\n")
	return b.String()
}
