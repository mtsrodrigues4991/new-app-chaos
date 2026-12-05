package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/fix"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/hypothesis"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/runner"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

func (s *Server) hypothesesOn(w http.ResponseWriter) bool {
	if s.Hypotheses == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("hipóteses indisponíveis neste ambiente"))
		return false
	}
	return true
}

func hypothesisErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeStoreErr(w, err)
	case errors.Is(err, hypothesis.ErrBusy), errors.Is(err, hypothesis.ErrNotDone), errors.Is(err, hypothesis.ErrGenBusy):
		writeErr(w, http.StatusConflict, err)
	default:
		writeErr(w, http.StatusBadRequest, err)
	}
}

// POST /api/scenarios/{id}/hypotheses: a IA lê o código e levanta hipóteses (em segundo plano).
func (s *Server) generateHypotheses(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	sc, err := s.Store.GetScenario(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if sc.Code == nil || sc.Code.Repo == "" {
		writeErr(w, http.StatusConflict, errors.New("configure o repositório em \"Código da aplicação\" no cenário: as hipóteses saem do código"))
		return
	}
	p, model, err := s.aiConfig(r.Context())
	if err != nil {
		writeErr(w, aiStatus(err), err)
		return
	}
	if !s.aiAllowed(w) {
		return
	}
	g, err := s.Hypotheses.Generate(sc, who(r), func(ctx context.Context, sc scenario.Scenario) (hypothesis.GenResult, error) {
		in, err := s.genInput(ctx, sc)
		if err != nil {
			return hypothesis.GenResult{}, err
		}
		return hypothesis.Generate(ctx, p, model, in)
	})
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, g)
}

// genInput junta o código, as dependências e uma execução de referência do cenário.
func (s *Server) genInput(ctx context.Context, sc scenario.Scenario) (hypothesis.GenInput, error) {
	in := hypothesis.GenInput{Scenario: sc}
	base, err := s.baselineRun(ctx, sc.ID)
	if err != nil {
		return in, err
	}
	var versions []store.Version
	run := store.Run{ID: "", ScenarioID: sc.ID, Scenario: sc}
	if base != nil {
		in.Baseline, versions, run = base, base.Versions, base.Run
	}
	if in.Code, err = s.codeBrowser(ctx, run, versions); err != nil {
		return in, err
	}
	if sc.Target.EffectivePlatform() == scenario.PlatformKubernetes && s.Kube != nil {
		if deps, err := s.Kube.ListDeployments(ctx); err == nil {
			for _, d := range deps {
				ns, name := d.Metadata.Namespace, d.Metadata.Name
				if ns != sc.Target.Namespace || name == sc.Target.Deployment || protectedNamespace(ns, s.Kube.Namespace()) {
					continue
				}
				in.Dependencies = append(in.Dependencies, scenario.Dependency{Namespace: ns, Deployment: name})
			}
		} else {
			log.Printf("hipóteses: listando Deployments: %v", err)
		}
	}
	if prev, err := s.Hypotheses.List(ctx, sc.ID, "", 50); err == nil {
		in.Previous = prev
	}
	return in, nil
}

// baselineRun é a execução que calibra os limites: a referência (☆) do cenário ou, sem ela,
// a última execução concluída que não seja de experimento nem de hipótese.
func (s *Server) baselineRun(ctx context.Context, scenarioID string) (*experiment.RunData, error) {
	load := func(r store.Run) (*experiment.RunData, error) {
		d, err := hypothesis.LoadRun(ctx, s.Store, r)
		if err != nil {
			return nil, err
		}
		return &d, nil
	}
	if ref, err := s.Store.Baseline(ctx, scenarioID); err == nil && ref != "" {
		if r, err := s.Store.GetRun(ctx, ref); err == nil && r.Status == store.RunCompleted {
			return load(r)
		}
	}
	runs, err := s.Store.ListRuns(ctx, scenarioID, 30)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if r.Status != store.RunCompleted {
			continue
		}
		if tag, _ := s.Store.RunTagOf(ctx, r.ID); tag != nil {
			continue
		}
		if h, _ := s.Store.HypothesisOfRun(ctx, r.ID); h != "" {
			continue
		}
		return load(r)
	}
	return nil, nil
}

// GET /api/hypotheses?scenarioId=&generationId=
func (s *Server) listHypotheses(w http.ResponseWriter, r *http.Request) {
	if s.Hypotheses == nil {
		writeJSON(w, http.StatusOK, []hypothesis.Hypothesis{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := r.URL.Query()
	list, err := s.Hypotheses.List(r.Context(), q.Get("scenarioId"), q.Get("generationId"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /api/hypothesis-generations?scenarioId=
func (s *Server) listGenerations(w http.ResponseWriter, r *http.Request) {
	if s.Hypotheses == nil {
		writeJSON(w, http.StatusOK, []hypothesis.Generation{})
		return
	}
	list, err := s.Hypotheses.Generations(r.Context(), r.URL.Query().Get("scenarioId"), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /api/hypothesis-generations/{id}
func (s *Server) getGeneration(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	g, err := s.Hypotheses.GetGeneration(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// HypothesisView é a hipótese com o cenário que o experimento roda (para a tela mostrar o plano
// já aplicado: carga, falhas e jornadas).
type HypothesisView struct {
	hypothesis.Hypothesis
	Derived *scenario.Scenario `json:"derived,omitempty"`
	// Queue diz a posição na fila (0 = rodando agora; -1 = fora da fila).
	Queue int `json:"queue"`
}

// GET /api/hypotheses/{id}
func (s *Server) getHypothesis(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	h, err := s.Hypotheses.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	v := HypothesisView{Hypothesis: h, Queue: -1}
	if d, err := s.Hypotheses.Derived(r.Context(), h); err == nil {
		d = d.Redacted()
		v.Derived = &d
	}
	active, queued := s.Hypotheses.Busy()
	if active == h.ID {
		v.Queue = 0
	}
	for i, q := range queued {
		if q == h.ID {
			v.Queue = i + 1
		}
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /api/hypotheses/{id}/plan: troca o plano do experimento.
func (s *Server) updateHypothesisPlan(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	var p oracle.Plan
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("JSON inválido: %w", err))
		return
	}
	h, err := s.Hypotheses.UpdatePlan(r.Context(), chi.URLParam(r, "id"), p, who(r))
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// POST /api/hypotheses/{id}/run: põe o experimento na fila.
func (s *Server) runHypothesis(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	h, err := s.Hypotheses.Run(r.Context(), chi.URLParam(r, "id"), who(r))
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, h)
}

// POST /api/hypotheses/{id}/abort
func (s *Server) abortHypothesis(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	if err := s.Hypotheses.Abort(r.Context(), chi.URLParam(r, "id")); err != nil {
		hypothesisErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/hypotheses/{id}/dismiss {"dismiss": true|false}
func (s *Server) dismissHypothesis(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	body := struct {
		Dismiss *bool `json:"dismiss"`
	}{}
	_ = json.NewDecoder(r.Body).Decode(&body)
	dismiss := body.Dismiss == nil || *body.Dismiss
	h, err := s.Hypotheses.Dismiss(r.Context(), chi.URLParam(r, "id"), dismiss)
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// POST /api/hypotheses/{id}/regression-scenario: salva o experimento como cenário normal, para
// rodar de novo à mão, num experimento A/B ou no gate de release.
func (s *Server) hypothesisRegression(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) {
		return
	}
	h, err := s.Hypotheses.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	if h.RegressionScenarioID != "" {
		if sc, err := s.Store.GetScenario(r.Context(), h.RegressionScenarioID); err == nil {
			writeJSON(w, http.StatusOK, sc)
			return
		}
	}
	sc, err := s.Hypotheses.Derived(r.Context(), h)
	if err != nil {
		writeErr(w, http.StatusConflict, fmt.Errorf("o plano não roda no cenário atual: %w", err))
		return
	}
	sc.ID = runner.NewID()
	sc.Name = "Regressão: " + h.Title
	if err := s.Store.SaveScenario(r.Context(), sc); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := s.Hypotheses.Link(r.Context(), h.ID, "", sc.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, sc)
}

// POST /api/hypotheses/{id}/fix: a IA escreve a correção de uma hipótese confirmada, lendo o
// commit em que ela foi levantada. Vira uma tentativa de correção, esperando aprovação como as
// da análise; o re-teste dela roda o experimento da hipótese e o oráculo dela decide.
func (s *Server) hypothesisFix(w http.ResponseWriter, r *http.Request) {
	if !s.hypothesesOn(w) || !s.fixesOn(w) {
		return
	}
	h, err := s.Hypotheses.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		hypothesisErr(w, err)
		return
	}
	ev, ok := h.LastReproduced()
	if h.Status != hypothesis.Confirmed || !ok {
		writeErr(w, http.StatusConflict, hypothesis.ErrNotConfirmed)
		return
	}
	if h.Code == nil || h.Code.Repo == "" || s.Code == nil {
		writeErr(w, http.StatusConflict, errors.New("a hipótese não guardou o código que a IA leu; gere as hipóteses de novo com o repositório configurado"))
		return
	}
	sc, err := s.Store.GetScenario(r.Context(), h.ScenarioID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	p, model, err := s.aiConfig(r.Context())
	if err != nil {
		writeErr(w, aiStatus(err), err)
		return
	}
	if !s.aiAllowed(w) {
		return
	}
	snap, err := s.Code.FetchAt(r.Context(), h.Code.Repo, h.Code.Branch, h.Code.Commit, h.Code.Path)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("não consegui baixar o commit %s de %s: %w", h.Code.Commit, h.Code.Repo, err))
		return
	}
	f, usage, err := hypothesis.ProposeFix(r.Context(), p, model, h, coderepo.NewBrowser(snap))
	if err != nil {
		writeErr(w, aiStatus(err), err)
		return
	}
	if f.Applies != nil && !*f.Applies {
		writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("o patch que a IA escreveu não se aplica ao código (%s); peça de novo", f.ApplyError))
		return
	}
	a := fix.Attempt{
		ID: runner.NewID(), RunID: ev.RunID, ScenarioID: h.ScenarioID, HypothesisID: h.ID,
		Title: f.Title, Detail: f.Detail, Metric: f.Metric, Expected: f.Expected, Proposed: f.Diff,
		Repo: snap.Repo, BaseBranch: snap.Branch, Commit: snap.Commit, Path: snap.Path,
		Model: usage.Model, CreatedBy: who(r), CreatedAt: time.Now().UTC(),
	}
	if a.Model == "" {
		a.Model = model
	}
	if sc.Code != nil {
		a.TestImage, a.TestCommand = sc.Code.TestImage, sc.Code.TestCommand
	}
	a, err = s.Fixes.Create(r.Context(), a)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := s.Hypotheses.Link(r.Context(), h.ID, a.ID, ""); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}
