package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/hypothesis"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/kube"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

func TestHypothesesAPI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := &Server{Store: st, Kube: kube.NewStatic("http://127.0.0.1:1", "", "new-app-chaos"), Guard: &Guard{AllowedNamespaces: []string{"demo"}}}
	srv.Hypotheses = hypothesis.NewManager(st, noRuns{}, st)
	srv.Hypotheses.Check = srv.CheckScenario
	h := srv.Router()
	do := func(method, path string, body any) (int, string) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
		return rec.Code, rec.Body.String()
	}
	sc := scenario.Scenario{
		ID: "sc", Name: "demo", Mode: scenario.ModeLoad,
		Target:    scenario.Target{Platform: scenario.PlatformKubernetes, Namespace: "demo", Deployment: "api", BaseURL: "http://api.demo:8080"},
		Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/items", Weight: 1}},
		Profile:   scenario.Profile{Type: scenario.ProfilePlateau, VUs: 20, Rate: 50, DurationSeconds: 60},
	}
	st.SaveScenario(context.Background(), sc)

	if code, body := do(http.MethodPost, "/api/scenarios/sc/hypotheses", nil); code != http.StatusConflict || !strings.Contains(body, "Código da aplicação") {
		t.Fatalf("sem repositório deveria dar 409: %d %s", code, body)
	}

	hyp := hypothesis.Hypothesis{ID: "h1", ScenarioID: "sc", GenerationID: "g", Title: "Pool pequeno", Status: hypothesis.Proposed, CreatedAt: time.Now(),
		Plan: oracle.Plan{Criteria: []oracle.Criterion{{Metric: oracle.MetricP95, Scope: oracle.ScopeSteady, Op: oracle.OpGT, Value: 800}}}}
	st.SaveHypothesis(context.Background(), hyp.ID, hyp.ScenarioID, hyp.GenerationID, string(hyp.Status), hyp.CreatedAt, hyp)

	// Um plano com falha num namespace de sistema não roda: a trava do ambiente vale também aqui.
	bad := hyp.Plan
	bad.Mode = scenario.ModeBoth
	bad.Faults = []scenario.Fault{{ID: "f1", Type: scenario.FaultKillRestart, StartSeconds: 20, DurationSeconds: 20,
		Dependency: &scenario.Dependency{Namespace: "kube-system", Deployment: "coredns"}}}
	code, body := do(http.MethodPut, "/api/hypotheses/h1/plan", bad)
	if code != http.StatusOK || !strings.Contains(body, `"status":"not_runnable"`) {
		t.Fatalf("plano em namespace de sistema deveria ficar não executável: %d %s", code, body)
	}
	if code, _ := do(http.MethodPost, "/api/hypotheses/h1/run", nil); code != http.StatusBadRequest {
		t.Fatalf("plano não executável não pode rodar: %d", code)
	}

	if code, body := do(http.MethodPut, "/api/hypotheses/h1/plan", hyp.Plan); code != http.StatusOK || !strings.Contains(body, `"status":"proposed"`) {
		t.Fatalf("plano válido: %d %s", code, body)
	}
	code, body = do(http.MethodGet, "/api/hypotheses/h1", nil)
	if code != http.StatusOK || !strings.Contains(body, `"derived"`) || !strings.Contains(body, `"queue":-1`) {
		t.Fatalf("detalhe: %d %s", code, body)
	}
	code, body = do(http.MethodPost, "/api/hypotheses/h1/regression-scenario", nil)
	if code != http.StatusCreated || !strings.Contains(body, "Regressão: Pool pequeno") {
		t.Fatalf("cenário de regressão: %d %s", code, body)
	}
	if list, _ := st.ListScenarios(context.Background()); len(list) != 2 {
		t.Fatalf("esperava o cenário de regressão salvo: %d", len(list))
	}
	if code, body := do(http.MethodGet, "/api/hypotheses?scenarioId=sc", nil); code != http.StatusOK || !strings.Contains(body, `"regressionScenarioId"`) {
		t.Fatalf("lista: %d %s", code, body)
	}
}
