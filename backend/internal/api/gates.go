package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/auth"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/gate"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

// gateView é o gate com o relatório pronto (o mesmo do comentário no PR), para o CLI mostrar.
type gateView struct {
	gate.Gate
	Markdown string `json:"markdown"`
}

func (s *Server) gateView(g gate.Gate) gateView {
	return gateView{Gate: g, Markdown: gate.Markdown(g, s.Gates.AppURL)}
}

func (s *Server) gatesOn(w http.ResponseWriter) bool {
	if s.Gates == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("o gate de release não está disponível neste ambiente"))
		return false
	}
	return true
}

// ownGate lê o gate; um job de CI só enxerga os gates do próprio repositório.
func (s *Server) ownGate(w http.ResponseWriter, r *http.Request) (gate.Gate, bool) {
	g, err := s.Gates.Get(r.Context(), chi.URLParam(r, "id"))
	if err == nil {
		if ci, isCI := auth.CIFrom(r.Context()); isCI && !strings.EqualFold(ci.Repository, g.Repo) {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		writeStoreErr(w, err)
		return g, false
	}
	return g, true
}

// POST /api/gates: compara a candidata (head) com a referência (base) nos cenários do
// repositório e decide se ela pode seguir. Responde logo; o andamento é lido em GET /api/gates/{id}.
func (s *Server) createGate(w http.ResponseWriter, r *http.Request) {
	if !s.gatesOn(w) {
		return
	}
	var req gate.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("JSON inválido: %w", err))
		return
	}
	by := who(r)
	if ci, isCI := auth.CIFrom(r.Context()); isCI {
		// O token diz de qual repositório veio: ele só pede gate para si mesmo.
		if !strings.EqualFold(ci.Repository, strings.TrimSpace(req.Repo)) {
			writeErr(w, http.StatusForbidden, fmt.Errorf("o CI de %s só pode pedir o gate do próprio repositório, não de %q", ci.Repository, req.Repo))
			return
		}
		by = ci.Name()
	}
	g, err := s.Gates.Start(r.Context(), req, by)
	switch {
	case errors.Is(err, gate.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err)
		return
	case err != nil && s.Gates.Ready() != "":
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.gateView(g))
}

// GET /api/gates?repo=&limit=
func (s *Server) listGates(w http.ResponseWriter, r *http.Request) {
	if !s.gatesOn(w) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	list, err := s.Gates.List(r.Context(), r.URL.Query().Get("repo"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /api/gates/{id}
func (s *Server) getGate(w http.ResponseWriter, r *http.Request) {
	if !s.gatesOn(w) {
		return
	}
	if g, ok := s.ownGate(w, r); ok {
		writeJSON(w, http.StatusOK, s.gateView(g))
	}
}

// POST /api/gates/{id}/abort
func (s *Server) abortGate(w http.ResponseWriter, r *http.Request) {
	if !s.gatesOn(w) {
		return
	}
	g, ok := s.ownGate(w, r)
	if !ok {
		return
	}
	if err := s.Gates.Abort(r.Context(), g.ID); err != nil {
		if errors.Is(err, gate.ErrNotRunning) {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// CheckScenario aplica as travas do ambiente (alvos e namespaces permitidos) a um cenário: o gate
// usa as mesmas regras de uma execução disparada pela tela.
func (s *Server) CheckScenario(sc scenario.Scenario) error { return s.checkScenario(sc) }
