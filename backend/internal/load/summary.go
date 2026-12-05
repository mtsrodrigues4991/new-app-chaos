package load

import (
	"fmt"
	"math"
	"sort"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// Summary são os números da execução inteira, lidos do acumulado que o k6 publica. É o que
// serve para comparar duas execuções: os percentis são calculados pelo k6 sobre todas as
// requisições, e não sobre os percentis de cada segundo.
type Summary struct {
	// OpenModel indica carga por taxa de chegada. Só nesse modelo a vazão não depende da latência.
	OpenModel bool `json:"openModel"`
	// TargetRate é a taxa pedida no pico, em requisições por segundo (modelo aberto).
	TargetRate int `json:"targetRate,omitempty"`
	// Overall cobre todas as requisições, inclusive as do aquecimento.
	Overall Segment `json:"overall"`
	// WarmupSeconds é o aquecimento do cenário; Steady cobre só as requisições iniciadas depois dele.
	WarmupSeconds int     `json:"warmupSeconds"`
	Steady        Segment `json:"steady"`
	// Endpoints são os números da janela estável por endpoint, na ordem do cenário.
	Endpoints []EndpointSummary `json:"endpoints"`
	// UnmeasuredEndpoints são os endpoints além de MaxMeasuredEndpoints (só nos totais).
	UnmeasuredEndpoints int `json:"unmeasuredEndpoints,omitempty"`
	// Login são os logins dos usuários virtuais na execução inteira (nulo sem login).
	Login *LoginSummary `json:"login,omitempty"`
	// Checks são as conferências das jornadas na janela estável (nulo sem jornadas).
	Checks *ChecksSummary `json:"checks,omitempty"`
	// DroppedIterations são as requisições que o k6 deixou de disparar por falta de VU livre
	// (modelo aberto). Acima de zero, a carga entregue foi menor que a pedida.
	DroppedIterations int `json:"droppedIterations,omitempty"`
	// DroppedInWarmup são as descartadas ainda no aquecimento, que fica fora da janela estável.
	// Elas não mudam a carga medida (é comum no começo, com o alvo ainda frio).
	DroppedInWarmup int `json:"droppedInWarmup,omitempty"`
	// Warnings dizem por que a execução não serve para comparação (vazio = serve).
	Warnings []string `json:"warnings,omitempty"`
}

// Segment são os números de um trecho da execução. Latências em ms, contando todas as
// requisições do trecho (inclusive as que falharam), como o http_req_duration do k6.
type Segment struct {
	Seconds      float64 `json:"seconds"`
	Requests     int     `json:"requests"`
	RPS          float64 `json:"rps"`
	ErrorRatePct float64 `json:"errorRatePct"`
	AvgMs        float64 `json:"avgMs"`
	P50Ms        float64 `json:"p50Ms"`
	P90Ms        float64 `json:"p90Ms"`
	P95Ms        float64 `json:"p95Ms"`
	P99Ms        float64 `json:"p99Ms"`
	MaxMs        float64 `json:"maxMs"`
}

// EndpointSummary são os números de um endpoint (ou passo de jornada) na janela estável.
type EndpointSummary struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Journey string `json:"journey,omitempty"`
	Step    string `json:"step,omitempty"`
	Segment
}

// LoginSummary conta os logins dos usuários virtuais. Um login que falha é tentado de novo na
// iteração seguinte; enquanto isso as requisições vão sem token.
type LoginSummary struct {
	Requests int `json:"requests"`
	Failed   int `json:"failed"`
}

// ChecksSummary são as conferências das jornadas na janela estável.
type ChecksSummary struct {
	Total   int     `json:"total"`
	Failed  int     `json:"failed"`
	PassPct float64 `json:"passPct"`
	// Failing são as conferências que reprovaram pelo menos uma vez, da que mais reprovou para
	// a que menos (só as com contagem própria; ver MaxMeasuredAssertions).
	Failing []AssertionResult `json:"failing,omitempty"`
	// Unmeasured são as conferências além do limite, que entram só nos totais.
	Unmeasured int `json:"unmeasured,omitempty"`
}

// AssertionResult é uma conferência e quantas vezes reprovou.
type AssertionResult struct {
	Request int    `json:"request"` // índice em Endpoints
	Journey string `json:"journey"`
	Step    string `json:"step"`
	Name    string `json:"name"`
	// Rule descreve a conferência (ex.: "json valorChave igual a {{celular}}").
	Rule     string  `json:"rule"`
	Failed   int     `json:"failed"`
	Requests int     `json:"requests"` // vezes em que o passo rodou na janela estável
	FailPct  float64 `json:"failPct"`
}

// Totals é o último acumulado publicado pelo dashboard do k6 (evento "cumulative").
type Totals struct {
	by    map[string][]float64
	trend []string
	// ElapsedSeconds vai do início do teste no k6 até este acumulado.
	ElapsedSeconds float64
	// dropped é o acumulado de dropped_iterations a cada evento "cumulative", em ordem.
	dropped []droppedPoint
}

type droppedPoint struct {
	elapsed float64
	count   float64
}

// droppedUntil devolve quantas iterações o k6 tinha descartado até sec segundos de teste
// (o último acumulado publicado até lá). Um descarte entre esse acumulado e sec conta como
// depois de sec: na dúvida, a execução fica de fora da comparação.
func (t *Totals) droppedUntil(sec float64) float64 {
	n := 0.0
	for _, p := range t.dropped {
		if p.elapsed > sec {
			break
		}
		n = p.count
	}
	return n
}

// SteadyDropped são as descartadas depois do aquecimento, as que mudam a carga medida.
func (s Summary) SteadyDropped() int { return max(0, s.DroppedIterations-s.DroppedInWarmup) }

func (t *Totals) has(metric string) bool { _, ok := t.by[metric]; return ok }

func (t *Totals) at(metric string, i int) float64 {
	if v := t.by[metric]; i >= 0 && i < len(v) {
		return v[i]
	}
	return 0
}

func (t *Totals) stat(metric, stat string) float64 {
	for i, s := range t.trend {
		if s == stat {
			return round2(t.at(metric, i))
		}
	}
	return 0
}

// segment monta um trecho a partir de um trend de duração e dos contadores de requisições e erros.
func (t *Totals) segment(duration string, requests, errors, seconds float64) Segment {
	s := Segment{
		Seconds:  round1(seconds),
		Requests: int(math.Round(requests)),
		AvgMs:    t.stat(duration, "avg"),
		P50Ms:    t.stat(duration, "med"),
		P90Ms:    t.stat(duration, "p(90)"),
		P95Ms:    t.stat(duration, "p(95)"),
		P99Ms:    t.stat(duration, "p(99)"),
		MaxMs:    t.stat(duration, "max"),
	}
	if requests > 0 {
		s.ErrorRatePct = round2(errors / requests * 100)
		if seconds > 0 {
			s.RPS = round1(requests / seconds)
		}
	}
	return s
}

// Summary monta o resumo da execução do cenário sc.
func (t *Totals) Summary(sc scenario.Scenario) Summary {
	p := sc.Profile
	out := Summary{OpenModel: p.OpenModel(), WarmupSeconds: p.WarmupSeconds, Endpoints: []EndpointSummary{}}
	if out.OpenModel {
		out.TargetRate = p.Rate
	}
	reqs := t.at("http_reqs", 0)
	failedRate := "http_req_failed"
	if t.has(metricReqFailed) {
		failedRate = metricReqFailed // conta também as conferências reprovadas
	}
	out.Overall = t.segment("http_req_duration", reqs, reqs*t.at(failedRate, 0), t.ElapsedSeconds)

	steadySeconds := math.Max(0, t.ElapsedSeconds-float64(p.WarmupSeconds))
	out.Steady = t.segment(metricSteadyDuration, t.at(metricSteadyReqs, 0), t.at(metricSteadyErrs, 0), steadySeconds)
	reqList := sc.Requests()
	for i, e := range reqList {
		if i >= MaxMeasuredEndpoints {
			out.UnmeasuredEndpoints = len(reqList) - MaxMeasuredEndpoints
			break
		}
		seg := t.segment(endpointMetric(i, "duration"), t.at(endpointMetric(i, "reqs"), 0), t.at(endpointMetric(i, "errs"), 0), steadySeconds)
		out.Endpoints = append(out.Endpoints, EndpointSummary{Method: e.Method, Path: e.Path, Journey: e.Journey, Step: e.Step, Segment: seg})
	}
	if sc.UsesJourneys() {
		out.Checks = t.checks(sc, out.Endpoints)
	}
	if sc.Auth != nil {
		out.Login = &LoginSummary{Requests: int(math.Round(t.at("login_reqs", 0))), Failed: int(math.Round(t.at("login_fail", 0)))}
	}

	out.DroppedIterations = int(math.Round(t.at(metricDropped, 0)))
	if out.DroppedIterations > 0 && p.WarmupSeconds > 0 {
		out.DroppedInWarmup = min(out.DroppedIterations, int(math.Round(t.droppedUntil(float64(p.WarmupSeconds)))))
	}
	switch steady := out.SteadyDropped(); {
	case steady > 0:
		out.Warnings = append(out.Warnings, fmt.Sprintf(
			"o gerador não deu conta da taxa pedida: %d requisições deixaram de ser disparadas por falta de VU livre (%d depois do aquecimento). A carga entregue foi menor que a pedida; aumente os VUs pré-alocados (hoje %d) e rode de novo antes de comparar. Se o alvo trava durante uma falha, cada requisição presa segura um VU até o timeout: são precisos cerca de taxa × timeout VUs.",
			out.DroppedIterations, steady, p.VUs))
	case out.DroppedIterations > 0:
		out.Warnings = append(out.Warnings, fmt.Sprintf(
			"%d requisições deixaram de ser disparadas no aquecimento, com o alvo ainda frio; a janela estável recebeu a carga pedida e a execução serve para comparar.",
			out.DroppedIterations))
	}
	if !out.OpenModel {
		out.Warnings = append(out.Warnings, "carga em VUs (modelo fechado): a vazão muda quando a latência muda. Para comparar duas versões da aplicação, use a carga por taxa de chegada.")
	}
	if out.Steady.Requests == 0 {
		out.Warnings = append(out.Warnings, "nenhuma requisição na janela estável (a execução terminou antes do fim do aquecimento).")
	}
	return out
}

// checks monta o resumo das conferências da janela estável.
func (t *Totals) checks(sc scenario.Scenario, eps []EndpointSummary) *ChecksSummary {
	c := &ChecksSummary{Total: int(math.Round(t.at(metricSteadyChecks, 0))), Failed: int(math.Round(t.at(metricSteadyChecksFail, 0)))}
	c.PassPct = 100
	if c.Total > 0 {
		c.PassPct = round2(float64(c.Total-c.Failed) / float64(c.Total) * 100)
	}
	reqs := sc.Requests()
	for i, a := range sc.Assertions() {
		if i >= MaxMeasuredAssertions {
			c.Unmeasured = len(sc.Assertions()) - MaxMeasuredAssertions
			break
		}
		failed := int(math.Round(t.at(assertionMetric(i), 0)))
		if failed == 0 {
			continue
		}
		r := AssertionResult{Request: a.Request, Journey: reqs[a.Request].Journey, Step: reqs[a.Request].Step, Name: a.Name,
			Rule: a.Assertion.Describe(), Failed: failed}
		if a.Request < len(eps) {
			r.Requests = eps[a.Request].Requests
			if r.Requests > 0 {
				r.FailPct = round2(float64(failed) / float64(r.Requests) * 100)
			}
		}
		c.Failing = append(c.Failing, r)
	}
	sort.SliceStable(c.Failing, func(i, j int) bool { return c.Failing[i].Failed > c.Failing[j].Failed })
	return c
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
