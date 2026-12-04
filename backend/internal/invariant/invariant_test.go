package invariant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

func TestCheckerDuringAndFinal(t *testing.T) {
	var leaking, down atomic.Bool
	var created atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(503)
			return
		}
		switch r.URL.Path {
		case "/recurso":
			created.Add(1)
			_, _ = w.Write([]byte(`{"id":"r1"}`))
		case "/recurso/r1":
			if leaking.Load() {
				_, _ = w.Write([]byte(`{"id":"r1"}`))
				return
			}
			w.WriteHeader(404)
		case "/lista":
			_, _ = w.Write([]byte(`[1,2,3]`))
		}
	}))
	defer srv.Close()
	sc := scenario.Scenario{Target: scenario.Target{BaseURL: srv.URL}, Invariants: []scenario.Invariant{
		{ID: "bola", Name: "não lê recurso alheio", Kind: scenario.InvariantAccess, EverySeconds: 1,
			Setup: []scenario.Step{{Name: "cria", Method: "POST", Path: "/recurso", Extract: []scenario.Extract{{Name: "id", From: "json", Path: "id"}}}},
			Check: []scenario.Step{{Name: "lê", Method: "GET", Path: "/recurso/{{id}}",
				Asserts: []scenario.Assertion{{Source: "status", Op: "not_equals", Value: "2xx"}}}}},
		{ID: "limite", Name: "no máximo 2", Kind: scenario.InvariantConsistency, When: scenario.WhenEnd,
			Check: []scenario.Step{{Name: "lista", Method: "GET", Path: "/lista",
				Asserts: []scenario.Assertion{{Source: "json", Path: "[*]", Op: "count_max", Value: "2"}}}}},
	}}
	c := New(sc, time.Now())
	var mu sync.Mutex
	var seen []store.InvariantOutcome
	c.OnEval = func(_ time.Time, o store.InvariantOutcome) { mu.Lock(); seen = append(seen, o); mu.Unlock() }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	time.Sleep(1200 * time.Millisecond) // 2 avaliações mantidas
	down.Store(true)
	time.Sleep(1000 * time.Millisecond) // 1 inconclusiva
	down.Store(false)
	leaking.Store(true)
	time.Sleep(1000 * time.Millisecond) // 1 violada
	cancel()
	<-done
	c.Final(context.Background(), time.Second)

	rs := c.Results()
	if created.Load() != 1 {
		t.Fatalf("a preparação roda uma vez: %d", created.Load())
	}
	count := map[store.InvariantOutcome]int{}
	for _, e := range rs[0].Evals {
		count[e.Outcome]++
	}
	if count[store.InvariantHeld] < 2 || count[store.InvariantInconclusive] < 1 || count[store.InvariantViolated] < 1 {
		t.Fatalf("avaliações durante: %v", count)
	}
	var violation *store.InvariantSample
	for i := range rs[0].Samples {
		if rs[0].Samples[i].Outcome == store.InvariantViolated {
			violation = &rs[0].Samples[i]
		}
	}
	if violation == nil || violation.Steps[0].Status != 200 || violation.Steps[0].Path != "/recurso/r1" {
		t.Fatalf("a violação guarda a prova: %+v", rs[0].Samples)
	}
	if len(rs[1].Evals) != 1 || !rs[1].Evals[0].Final || rs[1].Evals[0].Outcome != store.InvariantViolated {
		t.Fatalf("invariante só no fim: %+v", rs[1].Evals)
	}
	if len(seen) != len(rs[0].Evals) {
		t.Fatalf("OnEval só durante: %d x %d", len(seen), len(rs[0].Evals))
	}
}

func TestSetupFailureIsInconclusiveAndRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/prep" && calls.Add(1) == 1 {
			w.WriteHeader(422)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	sc := scenario.Scenario{Target: scenario.Target{BaseURL: srv.URL}, Invariants: []scenario.Invariant{{ID: "a", Name: "a", Kind: "custom",
		Setup: []scenario.Step{{Name: "prep", Method: "POST", Path: "/prep", Asserts: []scenario.Assertion{{Source: "status", Op: "equals", Value: "200"}}}},
		Check: []scenario.Step{{Name: "ok", Method: "GET", Path: "/x", Asserts: []scenario.Assertion{{Source: "status", Op: "equals", Value: "200"}}}}}}}
	c := New(sc, time.Now())
	o1, s1, _ := c.evaluate(context.Background(), 0, false)
	o2, _, _ := c.evaluate(context.Background(), 0, false)
	if o1 != store.InvariantInconclusive || s1 == nil || !s1.Setup || o2 != store.InvariantHeld {
		t.Fatalf("preparação falha, conta inconclusiva e é refeita: %v %+v %v", o1, s1, o2)
	}
}
