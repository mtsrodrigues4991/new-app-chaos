package oracle

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/load"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/verdict"
)

// Scope é o trecho da execução em que a métrica é medida.
type Scope string

const (
	// ScopeSteady é a janela estável do k6 (requisições iniciadas depois do aquecimento),
	// calculada sobre todas as requisições do trecho. Pede carga.
	ScopeSteady Scope = "steady"
	// ScopeFault é o tempo real em que uma falha esteve ativa (e, em recovery_seconds, o depois).
	ScopeFault Scope = "fault"
	// ScopeRun é a execução inteira.
	ScopeRun Scope = "run"
)

// Métricas dos critérios.
const (
	MetricP50        = "p50"           // ms
	MetricP90        = "p90"           // ms
	MetricP95        = "p95"           // ms
	MetricP99        = "p99"           // ms
	MetricAvg        = "avg"           // ms
	MetricErrorRate  = "error_rate"    // % das requisições com erro (inclui conferência reprovada)
	MetricRPS        = "rps"           // requisições concluídas por segundo
	MetricChecksFail = "checks_failed" // conferências reprovadas (contagem)
	MetricChecksPct  = "checks_failed_pct"
	MetricStalled    = "stalled_seconds" // segundos com usuários ativos e nenhuma resposta
	MetricProbeFail  = "probe_failures"  // sondas sem resposta 2xx/3xx (modo só caos)
	MetricRecovery   = "recovery_seconds"
	MetricScore      = "score" // nota de resiliência (0-100)
	// MetricInvariants conta as violações de invariantes (Etapa 2): Request escolhe uma pelo id
	// ou pelo nome (vazio = todas). Na falha, as violações enquanto ela esteve ativa.
	MetricInvariants = "invariant_violations"
)

// Op é a comparação do critério.
type Op string

const (
	OpGT  Op = "gt"
	OpGTE Op = "gte"
	OpLT  Op = "lt"
	OpLTE Op = "lte"
)

var opText = map[Op]string{OpGT: ">", OpGTE: "≥", OpLT: "<", OpLTE: "≤"}

// Criterion é um número que descreve o sintoma: "p95 da janela estável > 800 ms".
type Criterion struct {
	Metric string `json:"metric"`
	Scope  Scope  `json:"scope"`
	// Fault é o id da falha do plano (ScopeFault).
	Fault string `json:"fault,omitempty"`
	// Request restringe a uma requisição (ScopeSteady): "MÉTODO /caminho", o nome de uma jornada
	// (só nas conferências) ou "Jornada › Passo". Vazio = todas.
	Request string  `json:"request,omitempty"`
	Op      Op      `json:"op"`
	Value   float64 `json:"value"`
}

// metricScopes diz em que trechos cada métrica existe.
var metricScopes = map[string][]Scope{
	MetricP50: {ScopeSteady}, MetricP90: {ScopeSteady}, MetricP99: {ScopeSteady}, MetricAvg: {ScopeSteady},
	MetricP95:        {ScopeSteady, ScopeFault},
	MetricErrorRate:  {ScopeSteady, ScopeFault},
	MetricRPS:        {ScopeSteady, ScopeFault},
	MetricChecksFail: {ScopeSteady, ScopeFault, ScopeRun},
	MetricChecksPct:  {ScopeSteady},
	MetricStalled:    {ScopeFault, ScopeRun},
	MetricProbeFail:  {ScopeFault},
	MetricRecovery:   {ScopeFault},
	MetricScore:      {ScopeRun},
	MetricInvariants: {ScopeFault, ScopeRun},
}

// Metrics lista as métricas aceitas e os trechos de cada uma (para o prompt e a tela).
func Metrics() map[string][]Scope { return metricScopes }

// String descreve o critério para pessoas: "p95 durante a falha f1 > 2000".
func (c Criterion) String() string {
	where := map[Scope]string{ScopeSteady: "na janela estável", ScopeFault: "durante a falha " + c.Fault, ScopeRun: "na execução"}[c.Scope]
	if c.Metric == MetricRecovery {
		where = "depois da falha " + c.Fault
	}
	if c.Request != "" {
		where += " em " + c.Request
	}
	return fmt.Sprintf("%s %s %s %s", c.Metric, where, opText[c.Op], trim(c.Value))
}

func trim(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

func (c Criterion) validate(sc scenario.Scenario) error {
	scopes, ok := metricScopes[c.Metric]
	if !ok {
		return fmt.Errorf("métrica desconhecida %q", c.Metric)
	}
	okScope := false
	for _, s := range scopes {
		okScope = okScope || s == c.Scope
	}
	if !okScope {
		return fmt.Errorf("a métrica %s não é medida no trecho %q", c.Metric, c.Scope)
	}
	if _, ok := opText[c.Op]; !ok {
		return fmt.Errorf("comparação desconhecida %q", c.Op)
	}
	if math.IsNaN(c.Value) || math.IsInf(c.Value, 0) || c.Value < 0 {
		return errors.New("valor inválido")
	}
	switch c.Scope {
	case ScopeSteady:
		if !sc.HasLoad() {
			return errors.New("a janela estável pede carga (modo load ou both)")
		}
	case ScopeFault:
		found := false
		for _, f := range sc.Faults {
			found = found || f.ID == c.Fault
		}
		if !found || !sc.HasChaos() {
			return fmt.Errorf("a falha %q não está no plano", c.Fault)
		}
		if (c.Metric == MetricP95 || c.Metric == MetricErrorRate || c.Metric == MetricRPS) && !sc.HasLoad() {
			return fmt.Errorf("%s durante a falha pede carga; no modo só caos use probe_failures", c.Metric)
		}
	}
	if c.Metric == MetricInvariants {
		if len(sc.Invariants) == 0 {
			return errors.New("invariant_violations pede invariantes no cenário ou no plano")
		}
		if c.Request != "" && len(matchInvariants(sc, c.Request)) == 0 {
			return fmt.Errorf("a invariante %q não está no cenário do experimento", c.Request)
		}
		return nil
	}
	if c.Request != "" {
		if c.Scope != ScopeSteady {
			return errors.New("só a janela estável tem números por requisição")
		}
		if _, err := matchRequests(sc, c.Request, c.Metric); err != nil {
			return err
		}
	}
	return nil
}

// matchInvariants devolve os ids das invariantes que o texto escolhe (id ou nome; vazio = todas).
func matchInvariants(sc scenario.Scenario, req string) map[string]bool {
	out := map[string]bool{}
	for _, inv := range sc.Invariants {
		if req == "" || normKey(inv.ID) == normKey(req) || normKey(inv.Title()) == normKey(req) {
			out[inv.ID] = true
		}
	}
	return out
}

// measureInvariants conta as violações das invariantes escolhidas entre from e to (segundos;
// to < 0 = a execução inteira, com a avaliação do fim). Sem avaliação no trecho, não dá para medir.
func measureInvariants(r *Result, c Criterion, d experiment.RunData, from, to float64, set func(float64)) {
	ids := matchInvariants(d.Run.Scenario, c.Request)
	evals, n := 0, 0
	for _, ir := range d.Invariants {
		if !ids[ir.ID] {
			continue
		}
		for _, e := range ir.Evals {
			if to >= 0 && (e.Final || e.T < from || e.T >= to) {
				continue
			}
			if e.Outcome == store.InvariantInconclusive {
				continue
			}
			evals++
			if e.Outcome == store.InvariantViolated {
				n++
			}
		}
	}
	if evals == 0 {
		r.Unknown, r.Note = true, "a invariante não teve avaliação conclusiva no trecho"
		return
	}
	set(float64(n))
	r.Note = fmt.Sprintf("violada em %d de %d avaliação(ões)", n, evals)
}

// matchRequests devolve os índices (em sc.Requests()) que o texto da requisição escolhe. Para
// latência e vazão precisa ser uma requisição só; nas conferências, o nome de uma jornada vale.
func matchRequests(sc scenario.Scenario, req, metric string) ([]int, error) {
	want := normKey(req)
	var out []int
	for i, r := range sc.Requests() {
		keys := []string{r.Method + " " + r.Path}
		if r.Journey != "" {
			keys = append(keys, r.Journey+" › "+r.Step, r.Journey+" > "+r.Step)
			if metric == MetricChecksFail || metric == MetricChecksPct {
				keys = append(keys, r.Journey)
			}
		}
		for _, k := range keys {
			if normKey(k) == want {
				out = append(out, i)
				break
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("a requisição %q não está no cenário do experimento", req)
	}
	if len(out) > 1 && metric != MetricChecksFail && metric != MetricChecksPct {
		return nil, fmt.Errorf("%q casa com %d requisições; use \"Jornada › Passo\"", req, len(out))
	}
	return out, nil
}

// Result é um critério avaliado numa execução.
type Result struct {
	Criterion Criterion `json:"criterion"`
	Text      string    `json:"text"`
	// Measured é o valor medido (nulo = não medido). Holds diz se o critério valeu.
	Measured *float64 `json:"measured,omitempty"`
	Holds    bool     `json:"holds"`
	// Unknown: não deu para dizer (ex.: a recuperação não terminou antes do fim da execução).
	Unknown bool   `json:"unknown,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Evaluation é uma execução do experimento à luz dos critérios.
type Evaluation struct {
	RunID string `json:"runId"`
	// Valid: a execução testou o que o plano pediu. Invalid diz por que não.
	Valid   bool   `json:"valid"`
	Invalid string `json:"invalid,omitempty"`
	// Saturated: o gerador não deu conta da carga pedida porque o alvo prendeu os VUs.
	Saturated bool `json:"saturated,omitempty"`
	// Reproduced: todos os critérios valeram (o sintoma apareceu). Só faz sentido se Valid.
	Reproduced bool     `json:"reproduced"`
	Results    []Result `json:"results"`
	Score      int      `json:"score"`
}

// Evaluate avalia uma execução terminada do cenário derivado contra os critérios.
func Evaluate(criteria []Criterion, d experiment.RunData) Evaluation {
	sc := d.Run.Scenario
	ev := Evaluation{RunID: d.Run.ID, Results: []Result{}}
	v := verdict.Evaluate(sc, d.Windows, d.Events, d.Invariants)
	ev.Score = v.Score
	ev.Invalid = invalidReason(d)
	if sc.HasLoad() && d.Summary != nil && d.Summary.SteadyDropped() > 0 {
		ev.Saturated = true
	}
	reproduced := true
	for _, c := range criteria {
		r := measure(c, d, v, ev.Saturated)
		r.Text = c.String()
		reproduced = reproduced && r.Holds && !r.Unknown
		ev.Results = append(ev.Results, r)
	}
	ev.Valid = ev.Invalid == ""
	ev.Reproduced = ev.Valid && reproduced && len(criteria) > 0
	return ev
}

// invalidReason diz por que a execução não testou o que o plano pediu ("" = testou). O gerador
// saturado não invalida: para uma suspeita de lentidão, o alvo não acompanhar a carga é o sintoma.
func invalidReason(d experiment.RunData) string {
	sc := d.Run.Scenario
	if d.Run.Status != store.RunCompleted {
		why := "a execução não terminou (" + string(d.Run.Status) + ")"
		if d.Run.Error != "" {
			why += ": " + d.Run.Error
		}
		return why
	}
	for _, ev := range d.Events {
		if ev.State != store.FaultReverted {
			return fmt.Sprintf("a falha %s não foi aplicada e revertida (%s)", ev.FaultID, ev.State)
		}
	}
	if sc.HasChaos() && len(d.Events) < len(sc.Faults) {
		return "nem todas as falhas do plano rodaram"
	}
	if sc.HasLoad() {
		if d.Summary == nil {
			return "a execução não tem o resumo do k6"
		}
		if d.Summary.Steady.Requests == 0 && d.Summary.SteadyDropped() == 0 {
			return "nenhuma requisição na janela estável"
		}
	}
	return ""
}

func compare(op Op, got, want float64) bool {
	switch op {
	case OpGT:
		return got > want
	case OpGTE:
		return got >= want
	case OpLT:
		return got < want
	case OpLTE:
		return got <= want
	}
	return false
}

// worseUp diz se o número maior é o pior (latência, erro, segundos travado...).
func worseUp(metric string) bool { return metric != MetricRPS && metric != MetricScore }

func measure(c Criterion, d experiment.RunData, v verdict.Verdict, saturated bool) Result {
	r := Result{Criterion: c}
	set := func(x float64) {
		x = math.Round(x*100) / 100
		r.Measured = &x
		r.Holds = compare(c.Op, x, c.Value)
	}
	switch c.Scope {
	case ScopeSteady:
		s := d.Summary
		if s == nil {
			r.Unknown, r.Note = true, "sem resumo do k6"
			return r
		}
		if c.Metric == MetricChecksFail || c.Metric == MetricChecksPct {
			measureChecks(&r, c, d, set)
			break
		}
		seg := s.Steady
		if c.Request != "" {
			idx, err := matchRequests(d.Run.Scenario, c.Request, c.Metric)
			if err != nil || idx[0] >= len(s.Endpoints) {
				r.Unknown, r.Note = true, "a requisição não tem números próprios nesta execução"
				return r
			}
			seg = s.Endpoints[idx[0]].Segment
		}
		if seg.Requests == 0 {
			r.Unknown, r.Note = true, "nenhuma requisição concluída no trecho"
			break
		}
		set(map[string]float64{MetricP50: seg.P50Ms, MetricP90: seg.P90Ms, MetricP95: seg.P95Ms, MetricP99: seg.P99Ms,
			MetricAvg: seg.AvgMs, MetricErrorRate: seg.ErrorRatePct, MetricRPS: seg.RPS}[c.Metric])
	case ScopeFault:
		measureFault(&r, c, d, v, set)
	case ScopeRun:
		switch c.Metric {
		case MetricInvariants:
			measureInvariants(&r, c, d, 0, -1, set)
		case MetricScore:
			set(float64(v.Score))
		case MetricStalled:
			n := 0
			for _, w := range d.Windows {
				if w.Stalled {
					n++
				}
			}
			set(float64(n))
		case MetricChecksFail:
			n := 0
			for _, w := range d.Windows {
				n += w.ChecksFailed
			}
			set(float64(n))
		}
	}
	// Gerador saturado: o alvo não acompanhou a carga, e os números das requisições concluídas
	// subestimam a lentidão. Para "ficou lento/errado demais", isso é o próprio sintoma.
	if saturated && !r.Holds && worseUp(c.Metric) && (c.Op == OpGT || c.Op == OpGTE) &&
		c.Metric != MetricChecksFail && c.Metric != MetricChecksPct && c.Metric != MetricRecovery && c.Metric != MetricInvariants {
		r.Holds, r.Unknown = true, false
		r.Note = "o gerador de carga saturou (requisições descartadas depois do aquecimento): o alvo não acompanhou a carga pedida"
	}
	return r
}

func measureChecks(r *Result, c Criterion, d experiment.RunData, set func(float64)) {
	cs := d.Summary.Checks
	if cs == nil {
		r.Unknown, r.Note = true, "a execução não tem conferências (o cenário do experimento não tem jornadas com conferências)"
		return
	}
	if c.Request == "" {
		if c.Metric == MetricChecksFail {
			set(float64(cs.Failed))
		} else {
			set(100 - cs.PassPct)
		}
		return
	}
	idx, _ := matchRequests(d.Run.Scenario, c.Request, c.Metric)
	in := map[int]bool{}
	for _, i := range idx {
		in[i] = true
	}
	failed := 0
	for _, a := range cs.Failing {
		if in[a.Request] {
			failed += a.Failed
		}
	}
	if c.Metric == MetricChecksFail {
		set(float64(failed))
		return
	}
	// Porcentagem por requisição: a conferência que mais reprovou entre as das requisições
	// escolhidas (% das vezes em que o passo rodou).
	worst := 0.0
	for _, a := range cs.Failing {
		if in[a.Request] && a.FailPct > worst {
			worst = a.FailPct
		}
	}
	set(worst)
}

func measureFault(r *Result, c Criterion, d experiment.RunData, v verdict.Verdict, set func(float64)) {
	var ev *store.FaultEvent
	for i := range d.Events {
		if d.Events[i].FaultID == c.Fault {
			ev = &d.Events[i]
		}
	}
	if ev == nil || ev.AppliedAt == nil {
		r.Unknown, r.Note = true, "a falha não foi aplicada"
		return
	}
	start := *ev.AppliedAt
	end := float64(len(d.Windows))
	if ev.RevertedAt != nil {
		end = *ev.RevertedAt
	}
	if c.Metric == MetricInvariants {
		measureInvariants(r, c, d, start, end, set)
		return
	}
	if c.Metric == MetricRecovery || c.Metric == MetricProbeFail {
		for _, f := range v.Faults {
			if f.FaultID != c.Fault {
				continue
			}
			if c.Metric == MetricProbeFail {
				set(float64(f.ProbeFailures))
				return
			}
			if f.RecoverySeconds != nil {
				set(float64(*f.RecoverySeconds))
				return
			}
			// Não recuperou até o fim: o que se sabe é um piso.
			last := 0.0
			if n := len(d.Windows); n > 0 {
				last = float64(d.Windows[n-1].T + 1)
			}
			floor := math.Max(0, last-end)
			set(floor)
			r.Note = fmt.Sprintf("não voltou aos SLOs até o fim da execução (pelo menos %s s)", trim(floor))
			if !r.Holds && (c.Op == OpGT || c.Op == OpGTE) {
				r.Unknown = true // o piso não passou do limite, mas a recuperação pode passar
			}
			if c.Op == OpGT || c.Op == OpGTE {
				return
			}
			r.Holds = false // "recupera em menos de N s" não vale sem recuperar
			return
		}
		r.Unknown, r.Note = true, "sem resultado da falha no veredito"
		return
	}
	var in []load.Window
	for _, w := range d.Windows {
		t := float64(w.T)
		if t+0.5 >= start && t+0.5 < end {
			in = append(in, w)
		}
	}
	if len(in) == 0 {
		r.Unknown, r.Note = true, "nenhum segundo medido durante a falha"
		return
	}
	switch c.Metric {
	case MetricP95:
		// Mediana dos p95 de cada segundo da falha: robusta a um segundo isolado.
		var ps []float64
		for _, w := range in {
			if w.P95 != nil {
				ps = append(ps, *w.P95)
			}
		}
		if len(ps) == 0 {
			r.Unknown, r.Note = true, "nenhuma resposta durante a falha"
			if stalled(in) > 0 {
				r.Unknown, r.Holds = false, c.Op == OpGT || c.Op == OpGTE
				r.Note = "nenhuma resposta durante a falha: as requisições ficaram presas"
			}
			return
		}
		sort.Float64s(ps)
		set(ps[len(ps)/2])
		r.Note = "mediana dos p95 de cada segundo da falha"
	case MetricErrorRate:
		var reqs, errs float64
		for _, w := range in {
			if w.ErrorRate != nil {
				reqs += w.RPS
				errs += w.RPS * *w.ErrorRate
			}
		}
		if reqs == 0 {
			r.Unknown, r.Note = true, "nenhuma resposta durante a falha"
			return
		}
		set(100 * errs / reqs)
	case MetricRPS:
		var sum float64
		for _, w := range in {
			sum += w.RPS
		}
		set(sum / float64(len(in)))
	case MetricStalled:
		set(float64(stalled(in)))
	case MetricChecksFail:
		n := 0
		for _, w := range in {
			n += w.ChecksFailed
		}
		set(float64(n))
	}
}

func stalled(ws []load.Window) int {
	n := 0
	for _, w := range ws {
		if w.Stalled {
			n++
		}
	}
	return n
}
