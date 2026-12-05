// Package invariant confere as invariantes do cenário durante a execução (e, se pedido, no fim)
// e guarda cada avaliação com o instante e, para as que não foram aprovadas, a prova: as
// requisições e respostas. O veredito (internal/verdict) cruza essas avaliações com as falhas.
package invariant

import (
	"context"
	"sync"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stepexec"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

// Quantas provas guardar por invariante: as primeiras violações e as primeiras inconclusivas.
const (
	MaxViolationSamples    = 5
	MaxInconclusiveSamples = 3
)

// FinalSettle é quanto a avaliação do fim espera o alvo voltar a responder (depois de uma
// falha revertida o alvo pode ainda estar subindo).
const FinalSettle = 60 * time.Second

// Checker avalia as invariantes de uma execução.
type Checker struct {
	exec  *stepexec.Executor
	invs  []scenario.Invariant
	start time.Time
	// OnEval recebe cada avaliação durante a execução (não as do fim), para a linha do tempo.
	OnEval func(at time.Time, outcome store.InvariantOutcome)

	mu     sync.Mutex
	runs   []store.InvariantRun
	states []*state
}

type state struct {
	mu        sync.Mutex // uma avaliação por vez por invariante
	setupDone bool
	vars      map[string]string // o que a preparação guardou
	iter      int
}

// New prepara o verificador. start é o início da execução (referência dos instantes).
func New(sc scenario.Scenario, start time.Time) *Checker {
	timeout := time.Duration(sc.RequestTimeout()) * time.Second
	c := &Checker{exec: stepexec.New(sc.Target.BaseURL, sc.Auth, timeout), invs: sc.Invariants, start: start}
	for _, inv := range sc.Invariants {
		c.runs = append(c.runs, store.InvariantRun{ID: inv.ID, Name: inv.Title(), Kind: inv.Kind,
			Evals: []store.InvariantEval{}, Samples: []store.InvariantSample{}})
		c.states = append(c.states, &state{})
	}
	return c
}

// HasDuring diz se alguma invariante é conferida durante a execução.
func (c *Checker) HasDuring() bool {
	for _, inv := range c.invs {
		if inv.During() {
			return true
		}
	}
	return false
}

// Run avalia as invariantes "durante" até ctx acabar, cada uma no seu intervalo. Uma avaliação
// que demora mais que o intervalo faz a seguinte esperar (não se acumulam).
func (c *Checker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for i, inv := range c.invs {
		if !inv.During() {
			continue
		}
		wg.Add(1)
		go func(i int, every time.Duration) {
			defer wg.Done()
			// Espalha as invariantes no primeiro intervalo, para não chegarem todas juntas.
			offset := time.Duration(i) * every / time.Duration(max(1, len(c.invs)))
			select {
			case <-ctx.Done():
				return
			case <-time.After(offset):
			}
			t := time.NewTicker(every)
			defer t.Stop()
			for {
				outcome, sample, at := c.evaluate(ctx, i, false)
				if ctx.Err() == nil { // avaliação cortada pelo fim da execução não é resultado
					c.record(i, at, outcome, sample, false)
					if c.OnEval != nil {
						c.OnEval(at, outcome)
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}(i, time.Duration(inv.Every())*time.Second)
	}
	wg.Wait()
}

// Final faz a avaliação do fim das invariantes "no fim": com as falhas revertidas e a carga
// parada, o estado tem que estar coerente. Se o alvo ainda não responde, tenta de novo por até
// settle; se não responder, a avaliação fica inconclusiva.
func (c *Checker) Final(ctx context.Context, settle time.Duration) {
	var wg sync.WaitGroup
	for i, inv := range c.invs {
		if !inv.AtEnd() {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			deadline := time.Now().Add(settle)
			for {
				outcome, sample, at := c.evaluate(ctx, i, true)
				if outcome != store.InvariantInconclusive || time.Now().After(deadline) || ctx.Err() != nil {
					c.record(i, at, outcome, sample, true)
					return
				}
				select {
				case <-ctx.Done():
					c.record(i, at, outcome, sample, true)
					return
				case <-time.After(2 * time.Second):
				}
			}
		}(i)
	}
	wg.Wait()
}

// Results devolve as avaliações registradas até agora.
func (c *Checker) Results() []store.InvariantRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]store.InvariantRun, len(c.runs))
	for i, r := range c.runs {
		r.Evals = append([]store.InvariantEval{}, r.Evals...)
		r.Samples = append([]store.InvariantSample{}, r.Samples...)
		out[i] = r
	}
	return out
}

// evaluate faz uma avaliação: a preparação (se ainda não deu certo) e os passos de avaliação.
func (c *Checker) evaluate(ctx context.Context, i int, final bool) (store.InvariantOutcome, *store.InvariantSample, time.Time) {
	inv, st := c.invs[i], c.states[i]
	st.mu.Lock()
	defer st.mu.Unlock()
	st.iter++
	ec := stepexec.Context{VU: 0, Iter: st.iter}
	if !st.setupDone {
		vars := map[string]string{}
		res := c.exec.Run(ctx, inv.Setup, vars, ec)
		if n := len(res); n > 0 && res[n-1].Outcome != stepexec.Passed || n < len(inv.Setup) {
			return store.InvariantInconclusive, &store.InvariantSample{Setup: true, Steps: res, Final: final}, time.Now()
		}
		st.vars, st.setupDone = vars, true
	}
	vars := make(map[string]string, len(st.vars))
	for k, v := range st.vars {
		vars[k] = v
	}
	res := c.exec.Run(ctx, inv.Check, vars, ec)
	at := time.Now()
	outcome := store.InvariantHeld
	if n := len(res); n == 0 {
		outcome = store.InvariantInconclusive
	} else {
		switch res[n-1].Outcome {
		case stepexec.Passed:
			if n < len(inv.Check) {
				outcome = store.InvariantInconclusive
			}
		case stepexec.Failed:
			outcome = store.InvariantViolated
		default:
			outcome = store.InvariantInconclusive
		}
	}
	if outcome == store.InvariantHeld {
		return outcome, nil, at
	}
	return outcome, &store.InvariantSample{Outcome: outcome, Steps: res, Final: final}, at
}

func (c *Checker) record(i int, at time.Time, outcome store.InvariantOutcome, sample *store.InvariantSample, final bool) {
	t := float64(at.Sub(c.start).Milliseconds()) / 1000
	c.mu.Lock()
	defer c.mu.Unlock()
	r := &c.runs[i]
	r.Evals = append(r.Evals, store.InvariantEval{T: t, Outcome: outcome, Final: final})
	if sample == nil {
		return
	}
	limit := MaxViolationSamples
	if outcome == store.InvariantInconclusive {
		limit = MaxInconclusiveSamples
	}
	n := 0
	for _, s := range r.Samples {
		if s.Outcome == outcome {
			n++
		}
	}
	// A avaliação do fim sempre guarda a prova: é ela que diz como o estado ficou.
	if n < limit || final {
		sample.T, sample.Outcome, sample.Final = t, outcome, final
		r.Samples = append(r.Samples, *sample)
	}
}
