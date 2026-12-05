package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/openapi"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/postman"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// importPostman traduz uma collection do Postman (o corpo da requisição) em jornadas. Não salva
// nada: o editor mostra o resultado e os avisos, e a pessoa ajusta antes de salvar o cenário.
func (s *Server) importPostman(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, postman.MaxBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(data) > postman.MaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, errors.New("a collection passa de 5 MB"))
		return
	}
	res, err := postman.Import(data)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// importOpenAPI lê um documento OpenAPI (corpo da requisição, JSON ou YAML) e devolve o catálogo
// de rotas. ?source= é o nome do arquivo, guardado no catálogo. Não salva nada.
func (s *Server) importOpenAPI(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, openapi.MaxBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(data) > openapi.MaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, errors.New("o documento passa de 5 MB"))
		return
	}
	c, err := openapi.Parse(data, r.URL.Query().Get("source"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// fetchOpenAPI busca o documento OpenAPI no próprio alvo (ex.: http://pix-api.pix:8080 +
// /v3/api-docs). No modo nuvem só aceita os alvos permitidos, como a carga.
func (s *Server) fetchOpenAPI(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string `json:"baseUrl"`
		Path    string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.Path == "" {
		body.Path = "/v3/api-docs"
	}
	u, err := url.Parse(strings.TrimRight(body.BaseURL, "/") + "/" + strings.TrimLeft(body.Path, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("URL inválida: %q + %q", body.BaseURL, body.Path))
		return
	}
	if err := s.Guard.CheckTarget(u.String()); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("Accept", "application/json, application/yaml;q=0.9, */*;q=0.5")
	// Sem seguir redirecionamentos: o documento tem de estar no próprio alvo.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("não deu para buscar %s: %v", u, err))
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("%s respondeu %d (o documento OpenAPI precisa estar aberto, sem login)", u, res.StatusCode))
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, openapi.MaxBytes+1))
	if err != nil || len(data) > openapi.MaxBytes {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("não deu para ler %s (limite de 5 MB)", u))
		return
	}
	c, err := openapi.Parse(data, u.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// coverage mede a cobertura do catálogo pelo cenário do corpo (o rascunho do editor, sem salvar).
func (s *Server) coverage(w http.ResponseWriter, r *http.Request) {
	var sc scenario.Scenario
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&sc); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, sc.CoverageOf())
}
