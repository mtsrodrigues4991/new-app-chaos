// Package api expõe a API REST e o stream ao vivo (Server-Sent Events) consumidos pelo frontend.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/analysis"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/auth"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/dockerx"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/fix"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/gate"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/hypothesis"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/kube"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/load"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/runner"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/verdict"
)

type Server struct {
	Docker *dockerx.Client // nil se o Docker não estiver acessível
	Kube   *kube.Client    // nil fora de um cluster Kubernetes
	Store  *store.Store
	Runner *runner.Manager
	// Experiments roda os experimentos A/B (a fila de execuções intercaladas).
	Experiments *experiment.Manager
	// Gates é o gate de release (nil = indisponível).
	Gates *gate.Manager
	// Fixes leva uma correção sugerida até um PR em rascunho (nil = indisponível).
	Fixes *fix.Manager
	AI    *ai.Registry
	Code  *coderepo.Fetcher // baixa o código da aplicação alvo para a IA
	// Grafana repassa /grafana/ para o Grafana do cluster (nil = sem proxy).
	Grafana http.Handler
	// Auth é o login do modo nuvem (nil ou desligado = tudo aberto, como no modo local).
	Auth *auth.Service
	// Guard limita alvos e uso da IA no modo nuvem (zero = sem limites).
	Guard *Guard
	// Hypotheses levanta suspeitas a partir do código e roda os experimentos delas (nil = indisponível).
	Hypotheses *hypothesis.Manager
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	if s.Auth != nil {
		r.Use(s.Auth.Middleware)
		s.Auth.Routes(r)
	}

	r.Get("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		h := map[string]any{"status": "ok", "docker": s.Docker != nil, "kubernetes": s.Kube != nil, "observability": s.Runner != nil && s.Runner.Obs != nil,
			"authEnabled": s.Auth != nil && s.Auth.Enabled}
		if s.Kube != nil {
			h["namespace"] = s.Kube.Namespace()
		}
		if s.Runner != nil && s.Runner.Obs != nil && s.Runner.Obs.Grafana != "" {
			h["grafanaUrl"] = s.Runner.Obs.Grafana
		}
		writeJSON(w, http.StatusOK, h)
	})
	if s.Grafana != nil {
		r.Handle("/grafana", s.Grafana)
		r.Handle("/grafana/*", s.Grafana)
	}
	r.Get("/api/containers", s.listContainers)
	r.Get("/api/deployments", s.listDeployments)

	r.Get("/api/scenarios", s.listScenarios)
	r.Post("/api/scenarios", s.createScenario)
	r.Get("/api/scenarios/{id}", s.getScenario)
	r.Put("/api/scenarios/{id}", s.updateScenario)
	r.Delete("/api/scenarios/{id}", s.deleteScenario)
	r.Post("/api/scenarios/{id}/runs", s.startRun)
	r.Put("/api/scenarios/{id}/reference", s.setReference)
	r.Post("/api/import/postman", s.importPostman)
	r.Post("/api/import/openapi", s.importOpenAPI)
	r.Post("/api/import/openapi/fetch", s.fetchOpenAPI)
	r.Post("/api/coverage", s.coverage)

	r.Get("/api/runs", s.listRuns)
	r.Get("/api/runs/{id}", s.getRun)
	r.Get("/api/runs/{id}/stream", s.streamRun)
	r.Get("/api/runs/{id}/diagnostics", s.getDiagnostics)
	r.Post("/api/runs/{id}/abort", s.abortRun)
	r.Post("/api/runs/{id}/analysis", s.analyzeRun)
	r.Get("/api/runs/{id}/chat", s.getChat)
	r.Post("/api/runs/{id}/chat", s.postChat)
	r.Delete("/api/runs/{id}/chat", s.clearChat)

	r.Post("/api/runs/{id}/fixes", s.createFix)
	r.Get("/api/fixes", s.listFixes)
	r.Get("/api/fixes/{id}", s.getFix)
	r.Post("/api/fixes/{id}/approve", s.decideFix(true))
	r.Post("/api/fixes/{id}/reject", s.decideFix(false))

	r.Get("/api/experiments", s.listExperiments)
	r.Post("/api/experiments", s.createExperiment)
	r.Get("/api/experiments/{id}", s.getExperiment)
	r.Post("/api/experiments/{id}/abort", s.abortExperiment)

	r.Get("/api/gates", s.listGates)
	r.Post("/api/gates", s.createGate)
	r.Get("/api/gates/{id}", s.getGate)
	r.Post("/api/gates/{id}/abort", s.abortGate)
	r.Post("/api/scenarios/{id}/hypotheses", s.generateHypotheses)
	r.Get("/api/hypotheses", s.listHypotheses)
	r.Get("/api/hypotheses/{id}", s.getHypothesis)
	r.Put("/api/hypotheses/{id}/plan", s.updateHypothesisPlan)
	r.Post("/api/hypotheses/{id}/run", s.runHypothesis)
	r.Post("/api/hypotheses/{id}/abort", s.abortHypothesis)
	r.Post("/api/hypotheses/{id}/dismiss", s.dismissHypothesis)
	r.Post("/api/hypotheses/{id}/regression-scenario", s.hypothesisRegression)
	r.Post("/api/hypotheses/{id}/fix", s.hypothesisFix)
	r.Get("/api/hypothesis-generations", s.listGenerations)
	r.Get("/api/hypothesis-generations/{id}", s.getGeneration)

	r.Get("/api/settings/ai", s.getAISettings)
	r.Put("/api/settings/ai", s.putAISettings)
	return r
}

func (s *Server) listContainers(w http.ResponseWriter, r *http.Request) {
	if s.Docker == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("Docker não acessível pelo backend"))
		return
	}
	list, err := s.Docker.ListRunning(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// --- cenários ---

func (s *Server) listScenarios(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListScenarios(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) getScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func decodeScenario(r *http.Request) (scenario.Scenario, error) {
	var sc scenario.Scenario
	if err := json.NewDecoder(r.Body).Decode(&sc); err != nil {
		return sc, fmt.Errorf("JSON inválido: %w", err)
	}
	if sc.Mode == "" {
		sc.Mode = scenario.ModeLoad
	}
	if sc.Code != nil {
		if strings.TrimSpace(sc.Code.Repo) == "" {
			sc.Code = nil
		} else {
			repo, err := coderepo.NormalizeRepo(sc.Code.Repo)
			if err != nil {
				return sc, err
			}
			sc.Code.Repo = repo
			sc.Code.Branch = strings.TrimSpace(sc.Code.Branch)
			if sc.Code.Branch == "" {
				sc.Code.Branch = "main"
			}
			sc.Code.Path = strings.Trim(strings.TrimSpace(sc.Code.Path), "/")
			sc.Code.TestImage = strings.TrimSpace(sc.Code.TestImage)
			sc.Code.TestCommand = strings.TrimSpace(sc.Code.TestCommand)
			sc.Code.BuildWorkflow = strings.TrimSpace(sc.Code.BuildWorkflow)
			sc.Code.Image = strings.TrimSuffix(strings.TrimSpace(sc.Code.Image), "/")
			if (sc.Code.BuildWorkflow == "") != (sc.Code.Image == "") {
				return sc, errors.New("para re-testar correções, informe o workflow de build e a imagem; ou deixe os dois vazios")
			}
			if sc.Code.Image != "" && (strings.ContainsAny(sc.Code.Image, " \t\n@") || strings.Contains(sc.Code.Image[strings.LastIndex(sc.Code.Image, "/")+1:], ":") || strings.ContainsAny(sc.Code.BuildWorkflow, " \t\n/")) {
				return sc, errors.New("a imagem vai sem tag nem digest (ex.: ghcr.io/dono/repo) e o workflow é só o nome do arquivo (ex.: nac-build.yml)")
			}
			sc.Code.BuildRepo = strings.TrimSpace(sc.Code.BuildRepo)
			sc.Code.BuildBranch = strings.TrimSpace(sc.Code.BuildBranch)
			if sc.Code.BuildRepo != "" {
				br, err := coderepo.NormalizeRepo(sc.Code.BuildRepo)
				if err != nil || sc.Code.BuildWorkflow == "" {
					return sc, errors.New("o repositório do build vai como dono/repo e só vale com o workflow de build")
				}
				sc.Code.BuildRepo = br
				if br == sc.Code.Repo {
					sc.Code.BuildRepo = "" // é o padrão
				}
			}
			if sc.Code.BuildRepo == "" {
				sc.Code.BuildBranch = ""
			} else if sc.Code.BuildBranch == "" {
				sc.Code.BuildBranch = "main"
			}
			if (sc.Code.TestImage == "") != (sc.Code.TestCommand == "") || strings.ContainsAny(sc.Code.TestImage, " \t\n") {
				return sc, errors.New("para conferir correções, informe a imagem de build (sem espaços) e o comando de teste; ou deixe os dois vazios")
			}
		}
	}
	return sc, sc.Validate()
}

// checkScenario confere para onde o cenário manda carga (URL base) e onde injeta falhas
// (namespace do alvo e das dependências). Roda ao salvar e de novo ao disparar: um cenário
// salvo antes de uma trava existir não passa por ela.
func (s *Server) checkScenario(sc scenario.Scenario) error {
	if err := s.Guard.CheckTarget(sc.Target.BaseURL); err != nil {
		return err
	}
	ownNS := ""
	if s.Kube != nil {
		ownNS = s.Kube.Namespace()
	}
	return s.Guard.CheckNamespaces(sc, ownNS)
}

func (s *Server) createScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := decodeScenario(r)
	if err == nil {
		err = s.checkScenario(sc)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sc.ID = runner.NewID()
	if err := s.Store.SaveScenario(r.Context(), sc); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, sc)
}

func (s *Server) updateScenario(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.Store.GetScenario(r.Context(), id); err != nil {
		writeStoreErr(w, err)
		return
	}
	sc, err := decodeScenario(r)
	if err == nil {
		err = s.checkScenario(sc)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sc.ID = id
	if err := s.Store.SaveScenario(r.Context(), sc); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) deleteScenario(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteScenario(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- execuções ---

func (s *Server) startRun(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if err := s.checkScenario(sc); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	run, err := s.Runner.Start(r.Context(), sc)
	if errors.Is(err, runner.ErrBusy) {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	list, err := s.Store.ListRuns(r.Context(), r.URL.Query().Get("scenarioId"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /api/runs/{id}/diagnostics: logs e eventos coletados ({} se não houver).
func (s *Server) getDiagnostics(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.Diagnostics(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if d == nil {
		d = &store.Diagnostics{Logs: []store.PodLog{}, Events: []store.KubeEvent{}}
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	d, err := s.runData(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	refID, err := s.Store.Baseline(r.Context(), d.Run.ScenarioID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := struct {
		store.Run
		Windows        []load.Window      `json:"windows"`
		FaultEvents    []store.FaultEvent `json:"faultEvents"`
		Verdict        *verdict.Verdict   `json:"verdict,omitempty"` // só depois que a execução termina
		ReferenceRunID string             `json:"referenceRunId,omitempty"`
		Analysis       *analysis.Report   `json:"analysis,omitempty"`
		// Versions: imagens e commits testados (ausente em execuções antigas).
		Versions []store.Version `json:"versions,omitempty"`
		// Summary: números da execução inteira e por endpoint (ausente sem carga ou em execuções antigas).
		Summary *load.Summary `json:"summary,omitempty"`
		// Experiment: o experimento que disparou esta execução e de que lado ela é (ausente nas avulsas).
		Experiment *store.RunTag `json:"experiment,omitempty"`
		// HypothesisID: a hipótese cujo experimento disparou esta execução (ausente nas demais).
		HypothesisID string `json:"hypothesisId,omitempty"`
	}{Run: d.Run, Windows: d.Windows, FaultEvents: d.Events, ReferenceRunID: refID, Versions: d.Versions, Summary: d.Summary}
	if out.Experiment, err = s.Store.RunTagOf(r.Context(), d.Run.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if out.HypothesisID, err = s.Store.HypothesisOfRun(r.Context(), d.Run.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if finished(d.Run) {
		out.Verdict = &d.Verdict
		var rep analysis.Report
		if err := s.Store.Analysis(r.Context(), d.Run.ID, &rep); err == nil {
			out.Analysis = &rep
		} else if !errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) abortRun(w http.ResponseWriter, r *http.Request) {
	if err := s.Runner.Abort(r.Context(), chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusConflict, errors.New("a execução não está em andamento"))
			return
		}
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// streamRun envia os eventos ao vivo via Server-Sent Events. Se a execução já terminou,
// envia só o status final e fecha: o frontend busca as janelas salvas em GET /api/runs/{id}.
func (s *Server) streamRun(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New("streaming não suportado"))
		return
	}
	id := chi.URLParam(r, "id")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // desliga o buffer do nginx
	send := func(ev runner.Event) {
		b, _ := json.Marshal(ev)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}

	ch, unsubscribe, active := s.Runner.Subscribe(id)
	if !active {
		run, err := s.Store.GetRun(r.Context(), id)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		send(runner.Event{Type: "status", Status: run.Status, Error: run.Error})
		fmt.Fprint(w, "event: end\ndata: {}\n\n")
		flusher.Flush()
		return
	}
	defer unsubscribe()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				fmt.Fprint(w, "event: end\ndata: {}\n\n")
				flusher.Flush()
				return
			}
			send(ev)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}
