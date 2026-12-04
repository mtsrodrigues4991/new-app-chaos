package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/abtest"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/auth"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ephemeral"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/gate"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ghpr"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

type nopBuilder struct{}

func (nopBuilder) BuildImage(context.Context, ghpr.Build, time.Duration) (ghpr.BuildRun, error) {
	return ghpr.BuildRun{}, context.Canceled
}

type nopEnvs struct{}

func (nopEnvs) Ready() string { return "" }
func (nopEnvs) Create(context.Context, string, scenario.Target, string, string) (ephemeral.Env, error) {
	return ephemeral.Env{}, context.Canceled
}
func (nopEnvs) Delete(context.Context, string) error { return nil }

// Um job de CI só pede e só enxerga gates do próprio repositório (o do token).
func TestGateCIIsolation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	exps := experiment.NewManager(noRuns{}, st)
	srv := &Server{Store: st, Experiments: exps,
		Gates: &gate.Manager{Store: st, Scenarios: st, Experiments: exps, Pipeline: &abtest.Pipeline{Builder: nopBuilder{}, Envs: nopEnvs{}, Experiments: exps}}}
	h := srv.Router()
	asCI := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(auth.WithCI(req.Context(), auth.CI{Repository: "dono/app"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := asCI("POST", "/api/gates", `{"repo":"dono/outro","base":"a","head":"b"}`); code != http.StatusForbidden || !strings.Contains(body, "próprio repositório") {
		t.Fatalf("outro repositório: %d %s", code, body)
	}
	// O próprio repositório passa da identidade e cai na validação (nenhum cenário marcado).
	if code, body := asCI("POST", "/api/gates", `{"repo":"Dono/App","base":"a","head":"b"}`); code != http.StatusBadRequest || !strings.Contains(body, "marcado para o gate") {
		t.Fatalf("próprio repositório: %d %s", code, body)
	}
	now := time.Now()
	for _, g := range []gate.Gate{{ID: "meu", Request: gate.Request{Repo: "dono/app"}, Status: gate.Done, CreatedAt: now},
		{ID: "alheio", Request: gate.Request{Repo: "dono/outro"}, Status: gate.Done, CreatedAt: now}} {
		if err := st.SaveGate(context.Background(), g.ID, g.Repo, string(g.Status), g.CreatedAt, g); err != nil {
			t.Fatal(err)
		}
	}
	if code, body := asCI("GET", "/api/gates/meu", ""); code != http.StatusOK || !strings.Contains(body, `"markdown"`) {
		t.Fatalf("o próprio gate: %d %s", code, body)
	}
	if code, _ := asCI("GET", "/api/gates/alheio", ""); code != http.StatusNotFound {
		t.Fatalf("gate de outro repositório: %d", code)
	}
	if code, _ := asCI("POST", "/api/gates/alheio/abort", ""); code != http.StatusNotFound {
		t.Fatalf("abortar gate de outro repositório: %d", code)
	}
}
