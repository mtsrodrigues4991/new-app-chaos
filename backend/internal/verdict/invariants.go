package verdict

import (
	"fmt"
	"math"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

// MaxScoreWithViolation é o teto da nota quando alguma invariante foi violada: uma regra de
// segurança ou de consistência quebrada não é "resiliente" nem "atenção", qualquer que seja a
// latência.
const MaxScoreWithViolation = 69

// MinConclusive é o mínimo de avaliações aprovadas para uma invariante conferida durante a
// execução, sem violação, ser dada como mantida. Abaixo disso ela fica inconclusiva.
const MinConclusive = scenario.MinInvariantEvaluations

// InvariantStatus resume a invariante na execução.
type InvariantStatus string

const (
	InvariantKept         InvariantStatus = "mantida"
	InvariantBroken       InvariantStatus = "violada"
	InvariantInconclusive InvariantStatus = "inconclusiva"
)

// Fases de uma avaliação de invariante.
const (
	PhaseBaseline = "linha de base" // sem falha ativa nem recuperação em andamento
	PhaseFault    = "durante a falha"
	PhaseRecovery = "recuperação"
	PhaseFinal    = "fim" // avaliação do fim, com as falhas revertidas e a carga parada
)

// PhaseCount conta as avaliações de uma fase.
type PhaseCount struct {
	Phase        string `json:"phase"`
	Evaluations  int    `json:"evaluations"`
	Violations   int    `json:"violations"`
	Inconclusive int    `json:"inconclusive"`
}

// InvariantSample é uma prova, com a fase e a falha ativa no instante.
type InvariantSample struct {
	store.InvariantSample
	Phase string `json:"phase"`
	// Fault é a falha ativa ou em recuperação no instante (ex.: "kill_restart"), vazia na linha de base.
	Fault string `json:"fault,omitempty"`
}

// InvariantResult é uma invariante avaliada na execução.
type InvariantResult struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Kind         scenario.InvariantKind `json:"kind"`
	KindLabel    string                 `json:"kindLabel"`
	Description  string                 `json:"description,omitempty"`
	Status       InvariantStatus        `json:"status"`
	Evaluations  int                    `json:"evaluations"`
	Held         int                    `json:"held"`
	Violations   int                    `json:"violations"`
	Inconclusive int                    `json:"inconclusive"`
	// FirstViolationAt é o instante da primeira violação, em segundos desde o início.
	FirstViolationAt *float64 `json:"firstViolationAt,omitempty"`
	// Final é o resultado da avaliação do fim (ausente se a invariante não é conferida no fim).
	Final  *store.InvariantOutcome `json:"final,omitempty"`
	Phases []PhaseCount            `json:"phases"`
	// Violations por segundo, para marcar na linha do tempo (instantes das violações).
	ViolationTimes []float64         `json:"violationTimes,omitempty"`
	Samples        []InvariantSample `json:"samples"`
}

// span é um trecho de falha ou de recuperação.
type span struct {
	from, to float64
	phase    string
	fault    string
	idx      int // índice em Verdict.Faults
}

// spans monta os trechos de falha e recuperação a partir das falhas avaliadas.
func spans(faults []FaultResult) []span {
	var out []span
	for i, f := range faults {
		out = append(out, span{from: f.Start, to: f.End, phase: PhaseFault, fault: string(f.Type), idx: i})
		limit := math.Inf(1)
		if i+1 < len(faults) {
			limit = faults[i+1].Start
		}
		end := limit
		if f.Recovered && f.RecoverySeconds != nil {
			end = math.Min(limit, f.End+float64(*f.RecoverySeconds+RecoveryStreak))
		}
		out = append(out, span{from: f.End, to: end, phase: PhaseRecovery, fault: string(f.Type), idx: i})
	}
	return out
}

func phaseOf(sp []span, t float64, final bool) (string, string, int) {
	if final {
		return PhaseFinal, "", -1
	}
	for _, s := range sp {
		if t >= s.from && t < s.to {
			return s.phase, s.fault, s.idx
		}
	}
	return PhaseBaseline, "", -1
}

// addInvariants resume as invariantes, acrescenta uma conferência por invariante e limita a
// nota se alguma foi violada.
func addInvariants(v *Verdict, sc scenario.Scenario, runs []store.InvariantRun) {
	if len(sc.Invariants) == 0 {
		return
	}
	byID := map[string]store.InvariantRun{}
	for _, r := range runs {
		byID[r.ID] = r
	}
	sp := spans(v.Faults)
	broken := 0
	for _, inv := range sc.Invariants {
		r := byID[inv.ID]
		res := InvariantResult{ID: inv.ID, Name: inv.Title(), Kind: inv.Kind, KindLabel: inv.Kind.Label(),
			Description: inv.Description, Samples: []InvariantSample{}}
		phases := map[string]*PhaseCount{}
		order := []string{PhaseBaseline, PhaseFault, PhaseRecovery, PhaseFinal}
		for _, p := range order {
			phases[p] = &PhaseCount{Phase: p}
		}
		for _, e := range r.Evals {
			res.Evaluations++
			phase, _, fi := phaseOf(sp, e.T, e.Final)
			pc := phases[phase]
			pc.Evaluations++
			switch e.Outcome {
			case store.InvariantHeld:
				res.Held++
			case store.InvariantViolated:
				res.Violations++
				pc.Violations++
				if res.FirstViolationAt == nil {
					t := e.T
					res.FirstViolationAt = &t
				}
				if !e.Final {
					res.ViolationTimes = append(res.ViolationTimes, e.T)
				}
				if fi >= 0 {
					v.Faults[fi].InvariantViolations++
				}
			default:
				res.Inconclusive++
				pc.Inconclusive++
			}
			if e.Final {
				o := e.Outcome
				res.Final = &o
			}
		}
		for _, p := range order {
			if phases[p].Evaluations > 0 {
				res.Phases = append(res.Phases, *phases[p])
			}
		}
		if res.Phases == nil {
			res.Phases = []PhaseCount{}
		}
		for _, s := range r.Samples {
			phase, fault, _ := phaseOf(sp, s.T, s.Final)
			res.Samples = append(res.Samples, InvariantSample{InvariantSample: s, Phase: phase, Fault: fault})
		}
		switch {
		case res.Violations > 0:
			res.Status = InvariantBroken
			broken++
		// Só no fim, uma avaliação aprovada basta: é o estado final que se quer provar.
		case res.Held >= MinConclusive || (!inv.During() && res.Final != nil && *res.Final == store.InvariantHeld):
			res.Status = InvariantKept
		default:
			res.Status = InvariantInconclusive
		}
		v.Invariants = append(v.Invariants, res)
		v.Checks = append(v.Checks, invariantCheck(res))
	}
	if broken > 0 && v.Grade != GradeNoData && v.Score > MaxScoreWithViolation {
		v.Score = MaxScoreWithViolation
		v.Grade = GradeFragile
		v.Notes = append(v.Notes, fmt.Sprintf("%d invariante(s) violada(s): a nota fica limitada a %d (frágil), qualquer que seja a latência", broken, MaxScoreWithViolation))
	}
}

func invariantCheck(r InvariantResult) Check {
	c := Check{Name: "invariante: " + r.Name, Target: "nenhuma violação", Pass: r.Status == InvariantKept}
	switch r.Status {
	case InvariantBroken:
		c.Actual = fmt.Sprintf("violada em %d de %d avaliações", r.Violations, r.Evaluations)
		if r.FirstViolationAt != nil {
			c.Actual += fmt.Sprintf(" (primeira aos %s s", pt(*r.FirstViolationAt, 1))
			for _, s := range r.Samples {
				if s.Outcome == store.InvariantViolated {
					c.Actual += ", " + s.Phase
					if s.Fault != "" {
						c.Actual += " " + s.Fault
					}
					break
				}
			}
			c.Actual += ")"
		}
	case InvariantKept:
		c.Actual = fmt.Sprintf("mantida em %d avaliações", r.Held)
		if r.Inconclusive > 0 {
			c.Actual += fmt.Sprintf(" (%d sem resposta do alvo)", r.Inconclusive)
		}
	default:
		switch {
		case r.Evaluations == 0:
			c.Actual = "inconclusiva: nenhuma avaliação (a execução terminou antes)"
		case r.Inconclusive == 0:
			c.Actual = fmt.Sprintf("inconclusiva: só %d avaliação(ões) aprovada(s); são precisas %d (aumente a duração ou diminua o intervalo)", r.Held, MinConclusive)
		default:
			c.Actual = fmt.Sprintf("inconclusiva: %d aprovada(s) e %d sem prova de %d avaliações (o alvo não respondeu ou a preparação falhou)", r.Held, r.Inconclusive, r.Evaluations)
		}
	}
	return c
}
