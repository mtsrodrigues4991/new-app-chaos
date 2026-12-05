// Package gate é o gate de release: antes de um PR (ou release) entrar, a versão candidata é
// comparada com a de referência nos cenários do repositório, num experimento A/B com as duas
// construídas pelo mesmo pipeline. O gate aprova ou barra com uma regra fixa, sem IA:
//
//   - barra se a métrica principal ou uma de guarda "piorou" (a regra do experimento A/B, com o
//     limite prático e o piso de ruído do cenário);
//   - barra se um SLO do veredito passa na referência e reprova na candidata (latência, erro,
//     conferências das jornadas, invariantes): uma regressão de comportamento, não só de tempo;
//   - "inconclusivo" barra por padrão (a política pode aprovar);
//   - um SLO que já reprovava na referência não barra: não é culpa da mudança (fica no relatório).
//
// Quem chama o gate é o CI (CLI `nac gate`, que sai com 0 aprovado, 1 barrado, 2 sem decisão).
package gate

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/abtest"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stats"
)

// Status é o andamento do gate.
type Status string

const (
	Queued  Status = "queued"  // esperando outro gate terminar
	Running Status = "running" // construindo, subindo as cópias ou medindo
	Done    Status = "done"    // terminou: Decision diz o resultado
)

// Decision é o resultado do gate.
type Decision string

const (
	Approved Decision = "approved" // pode seguir
	Blocked  Decision = "blocked"  // a candidata piorou ou quebrou um SLO
	NoResult Decision = "error"    // o gate não chegou a uma decisão (build, cluster, abortado...)
)

// Políticas para "inconclusivo".
const (
	InconclusiveBlock = "block"
	InconclusivePass  = "pass"
)

// Request é o que o CI pede.
type Request struct {
	// Repo é o repositório da aplicação (dono/repo).
	Repo string `json:"repo"`
	// PR é o número do pull request (0 = sem PR, por exemplo um release a partir de um branch).
	PR int `json:"pr,omitempty"`
	// Base é a referência (A): o commit em que o PR se baseia. Head é a candidata (B).
	Base string `json:"base"`
	Head string `json:"head"`
	// Scenarios são ids ou nomes de cenários; vazio = os cenários do repositório marcados para o gate.
	Scenarios []string `json:"scenarios,omitempty"`
	// Inconclusive é a política para um resultado inconclusivo: "block" (padrão) ou "pass".
	Inconclusive string `json:"inconclusive,omitempty"`
	// RunURL é a execução do CI que pediu o gate (só para o histórico).
	RunURL string `json:"runUrl,omitempty"`
}

var (
	repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	refRe  = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,200}$`)
)

// Normalize preenche os padrões.
func (r *Request) Normalize() {
	r.Repo = strings.TrimSpace(r.Repo)
	r.Base, r.Head = strings.TrimSpace(r.Base), strings.TrimSpace(r.Head)
	if r.Inconclusive == "" {
		r.Inconclusive = InconclusiveBlock
	}
	var scs []string
	for _, s := range r.Scenarios {
		if s = strings.TrimSpace(s); s != "" {
			scs = append(scs, s)
		}
	}
	r.Scenarios = scs
}

// Validate confere o pedido.
func (r Request) Validate() error {
	var errs []string
	if !repoRe.MatchString(r.Repo) {
		errs = append(errs, fmt.Sprintf("repositório inválido: %q (esperado dono/repo)", r.Repo))
	}
	for _, ref := range []struct{ name, v string }{{"base", r.Base}, {"head", r.Head}} {
		if !refRe.MatchString(ref.v) || strings.Contains(ref.v, "..") {
			errs = append(errs, fmt.Sprintf("%s inválido: %q (esperado um commit ou branch)", ref.name, ref.v))
		}
	}
	if r.Base != "" && r.Base == r.Head {
		errs = append(errs, "base e head são o mesmo commit: não há o que comparar")
	}
	if r.PR < 0 {
		errs = append(errs, "número de PR inválido")
	}
	if r.Inconclusive != InconclusiveBlock && r.Inconclusive != InconclusivePass {
		errs = append(errs, `a política para "inconclusivo" deve ser "block" ou "pass"`)
	}
	if len(r.Scenarios) > MaxScenarios {
		errs = append(errs, fmt.Sprintf("no máximo %d cenários por gate", MaxScenarios))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// MaxScenarios limita o tempo de um gate: cada cenário é um experimento A/B inteiro.
const MaxScenarios = 5

// CheckCount é um SLO do veredito contado nas execuções válidas de cada lado.
type CheckCount struct {
	Name  string `json:"name"`
	PassA int    `json:"passA"`
	RunsA int    `json:"runsA"`
	PassB int    `json:"passB"`
	RunsB int    `json:"runsB"`
}

// ScenarioResult é o resultado do gate num cenário.
type ScenarioResult struct {
	ScenarioID string       `json:"scenarioId"`
	Name       string       `json:"name"`
	Metric     string       `json:"metric"`
	Stage      abtest.Stage `json:"stage"`
	// EnvID identifica as cópias deste cenário no cluster.
	EnvID        string        `json:"envId"`
	ExperimentID string        `json:"experimentId,omitempty"`
	Outcome      stats.Outcome `json:"outcome,omitempty"`
	Decision     Decision      `json:"decision,omitempty"`
	// Reasons explicam a decisão; Regressions são os SLOs que passam em A e reprovam em B;
	// Preexisting, os que já reprovavam em A (não barram).
	Reasons     []string     `json:"reasons"`
	Regressions []CheckCount `json:"regressions,omitempty"`
	Preexisting []CheckCount `json:"preexisting,omitempty"`
	// Primary é a comparação da métrica principal (para o relatório).
	Primary   *stats.Comparison `json:"primary,omitempty"`
	CleanedUp bool              `json:"cleanedUp"`
	Note      string            `json:"note,omitempty"`
}

// Gate é um pedido e o seu andamento.
type Gate struct {
	ID string `json:"id"`
	Request
	Status   Status   `json:"status"`
	Decision Decision `json:"decision,omitempty"`
	// Summary é uma linha com a decisão; Error, por que o gate não decidiu.
	Summary string `json:"summary,omitempty"`
	Error   string `json:"error,omitempty"`
	// Stage é a etapa atual (do cenário em andamento, durante a medição).
	Stage abtest.Stage `json:"stage,omitempty"`
	abtest.Images
	Results     []ScenarioResult `json:"results"`
	RequestedBy string           `json:"requestedBy,omitempty"`
	CreatedAt   time.Time        `json:"createdAt"`
	StartedAt   *time.Time       `json:"startedAt,omitempty"`
	EndedAt     *time.Time       `json:"endedAt,omitempty"`
	// Commented diz que o resultado foi escrito no PR.
	Commented bool `json:"commented"`
}

// ExitCode é o código de saída do CLI para a decisão.
func (d Decision) ExitCode() int {
	switch d {
	case Approved:
		return 0
	case Blocked:
		return 1
	}
	return 2
}

// countChecks conta, por SLO, as execuções válidas (fora do aquecimento) que passaram em cada lado.
func countChecks(runs []experiment.ArmRun) []CheckCount {
	by := map[string]*CheckCount{}
	for _, r := range runs {
		if !r.Valid {
			continue
		}
		for name, pass := range r.Checks {
			c := by[name]
			if c == nil {
				c = &CheckCount{Name: name}
				by[name] = c
			}
			p := 0
			if pass {
				p = 1
			}
			if r.Arm == experiment.ArmA {
				c.RunsA++
				c.PassA += p
			} else {
				c.RunsB++
				c.PassB += p
			}
		}
	}
	out := make([]CheckCount, 0, len(by))
	for _, c := range by {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Judge decide um cenário a partir do experimento terminado.
func Judge(e experiment.Experiment, inconclusive string) ScenarioResult {
	var res ScenarioResult
	res.Reasons = []string{}
	if e.Result == nil {
		res.Decision = NoResult
		res.Reasons = append(res.Reasons, "o experimento não chegou a uma decisão")
		return res
	}
	r := e.Result
	res.Outcome = r.Outcome
	p := r.Primary
	fillMedians(&p, e)
	res.Primary = &p
	blocked := false

	metric := MetricLabel(e.Metric.Name)
	switch r.Outcome {
	case stats.Worsened:
		blocked = true
		switch {
		case p.Outcome == stats.Worsened:
			res.Reasons = append(res.Reasons, fmt.Sprintf("piorou: %s de %.2f para %.2f (%+.1f%%)", metric, p.MedianA, p.MedianB, p.DiffPct))
		case saturationNote(r.Notes) != "":
			// A candidata não aguentou a carga: as execuções dela saem da conta e a métrica
			// principal fica sem valor do lado B. O motivo é a saturação, não a mediana.
			why := "piorou: " + saturationNote(r.Notes)
			if a, b, ok := saturatedMedians(e); ok {
				why += fmt.Sprintf(" (%s: %.2f na referência e %.2f na candidata, contando as execuções saturadas)", metric, a, b)
			}
			res.Reasons = append(res.Reasons, why)
		}
		for _, g := range r.Guards {
			if g.Outcome == stats.Worsened {
				res.Reasons = append(res.Reasons, fmt.Sprintf("guarda %s piorou: de %.2f para %.2f (%+.1f%%)", MetricLabel(g.Metric), g.MedianA, g.MedianB, g.DiffPct))
			}
		}
	case stats.Inconclusive:
		why := "inconclusivo: os dados não permitem afirmar que a candidata não piorou"
		if len(r.Notes) > 0 {
			why += " (" + strings.TrimSuffix(r.Notes[len(r.Notes)-1], ".") + ")"
		}
		if inconclusive == InconclusivePass {
			res.Reasons = append(res.Reasons, why+"; a política do gate aprova inconclusivos")
		} else {
			blocked = true
			res.Reasons = append(res.Reasons, why)
		}
	case stats.Improved:
		res.Reasons = append(res.Reasons, fmt.Sprintf("melhorou: %s de %.2f para %.2f (%+.1f%%)", metric, p.MedianA, p.MedianB, p.DiffPct))
	default:
		res.Reasons = append(res.Reasons, fmt.Sprintf("sem diferença em %s (%.2f e %.2f, intervalo de %+.1f%% a %+.1f%%)", metric, p.MedianA, p.MedianB, p.LoPct, p.HiPct))
	}

	// SLOs do veredito: maioria das execuções válidas de cada lado.
	for _, c := range countChecks(e.Runs) {
		if c.RunsA == 0 || c.RunsB == 0 {
			continue
		}
		passA, failB := 2*c.PassA > c.RunsA, 2*(c.RunsB-c.PassB) > c.RunsB
		switch {
		case passA && failB:
			res.Regressions = append(res.Regressions, c)
			blocked = true
			res.Reasons = append(res.Reasons, fmt.Sprintf("o SLO \"%s\" passa na referência (%d de %d execuções) e reprova na candidata (%d de %d)", c.Name, c.PassA, c.RunsA, c.RunsB-c.PassB, c.RunsB))
		case !passA && failB:
			res.Preexisting = append(res.Preexisting, c)
		}
	}
	res.Decision = Approved
	if blocked {
		res.Decision = Blocked
	}
	return res
}

// Combine junta os cenários: barra se algum barrou; sem decisão se algum não decidiu e nenhum barrou.
func Combine(results []ScenarioResult) Decision {
	d := Approved
	for _, r := range results {
		switch r.Decision {
		case Blocked:
			return Blocked
		case Approved:
		default:
			d = NoResult
		}
	}
	if len(results) == 0 {
		return NoResult
	}
	return d
}

var metricLabels = map[string]string{
	experiment.MetricP50: "p50 (ms)", experiment.MetricP90: "p90 (ms)", experiment.MetricP95: "p95 (ms)", experiment.MetricP99: "p99 (ms)", experiment.MetricAvg: "latência média (ms)",
	experiment.MetricErrorRate: "taxa de erro (%)", experiment.MetricScore: "nota de resiliência", experiment.MetricCPUPerRequest: "CPU por requisição",
}

// MetricLabel é o nome de uma métrica para pessoas.
func MetricLabel(m string) string {
	if l, ok := metricLabels[m]; ok {
		return l
	}
	return m
}

// fillMedians completa as medianas de uma comparação que não chegou a ser feita (um lado sem
// execuções válidas): stats.Compare deixa as duas em zero, e o relatório mostraria "0 → 0".
func fillMedians(p *stats.Comparison, e experiment.Experiment) {
	if p.NA > 0 && p.NB > 0 {
		return
	}
	for _, arm := range []string{experiment.ArmA, experiment.ArmB} {
		var v []float64
		for _, run := range e.Runs {
			if run.Arm == arm && run.Valid {
				if x, ok := run.Values[e.Metric.Name]; ok {
					v = append(v, x)
				}
			}
		}
		if len(v) == 0 {
			continue
		}
		if arm == experiment.ArmA {
			p.NA, p.MedianA = len(v), stats.Median(v)
		} else {
			p.NB, p.MedianB = len(v), stats.Median(v)
		}
	}
}

// saturationNote é a nota do experimento que decidiu pelo gerador saturado (vazio se não houve).
func saturationNote(notes []string) string {
	for _, n := range notes {
		if strings.HasPrefix(n, "Gerador saturado") {
			return strings.TrimSuffix(n, ".")
		}
	}
	return ""
}

// saturatedMedians são as medianas da métrica principal de cada lado contando também as
// execuções que saturaram o gerador (fora da conta da decisão), só para dar a ordem de grandeza.
func saturatedMedians(e experiment.Experiment) (a, b float64, ok bool) {
	vals := map[string][]float64{}
	for _, run := range e.Runs {
		if (run.Valid || run.Saturated) && !run.Warmup {
			if x, has := run.Values[e.Metric.Name]; has {
				vals[run.Arm] = append(vals[run.Arm], x)
			}
		}
	}
	if len(vals[experiment.ArmA]) == 0 || len(vals[experiment.ArmB]) == 0 {
		return 0, 0, false
	}
	return stats.Median(vals[experiment.ArmA]), stats.Median(vals[experiment.ArmB]), true
}
