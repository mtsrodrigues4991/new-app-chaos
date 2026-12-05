package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/postman"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/store"
)

// A importação devolve as jornadas e os avisos sem salvar nada; um arquivo que não é
// collection volta 400 com a explicação.
func TestImportPostman(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := (&Server{Store: st, Guard: &Guard{}}).Router()
	col, err := os.ReadFile("../postman/testdata/pix.postman_collection.json")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/import/postman", strings.NewReader(string(col))))
	var res postman.Result
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || len(res.Journeys) != 7 || res.Auth == nil {
		t.Fatalf("importação: %d %s", rec.Code, rec.Body.String()[:min(300, rec.Body.Len())])
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/import/postman", strings.NewReader(`{"openapi":"3.0.0"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "collection do Postman") {
		t.Fatalf("arquivo errado: %d %s", rec.Code, rec.Body.String())
	}
	if list, _ := st.ListScenarios(t.Context()); len(list) != 0 {
		t.Fatal("a importação não deve salvar cenário")
	}
}

// O catálogo vem de um arquivo ou do próprio alvo; no modo nuvem, só de alvo permitido. A
// cobertura é calculada sobre o rascunho do cenário, sem salvar.
func TestImportOpenAPIAndCoverage(t *testing.T) {
	spec, err := os.ReadFile("../openapi/testdata/pix.json")
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Guard: &Guard{}}).Router()
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return rec
	}
	var c scenario.Catalog
	if rec := post("/api/import/openapi?source=pix.json", string(spec)); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &c) != nil || len(c.Operations) != 6 || c.Source != "pix.json" {
		t.Fatalf("arquivo: %d %s", rec.Code, rec.Body.String())
	}

	alvo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/api-docs" {
			http.NotFound(w, r)
			return
		}
		w.Write(spec)
	}))
	defer alvo.Close()
	if rec := post("/api/import/openapi/fetch", `{"baseUrl":"`+alvo.URL+`"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source":"/v3/api-docs"`) {
		t.Fatalf("busca no alvo: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/api/import/openapi/fetch", `{"baseUrl":"`+alvo.URL+`","path":"/nada"}`); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "404") {
		t.Fatalf("caminho errado: %d %s", rec.Code, rec.Body.String())
	}
	nuvem := (&Server{Guard: &Guard{AllowedHosts: []string{"pix"}}}).Router()
	rec := httptest.NewRecorder()
	nuvem.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/import/openapi/fetch", strings.NewReader(`{"baseUrl":"`+alvo.URL+`"}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("alvo fora da lista na nuvem: %d %s", rec.Code, rec.Body.String())
	}

	sc := scenario.Scenario{Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/api/v1/pix-keys?tipoChave=cnpj"}}, Catalog: &c}
	body, _ := json.Marshal(sc)
	var cov scenario.Coverage
	if rec := post("/api/coverage", string(body)); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &cov) != nil || cov.Operations != 6 || cov.Covered != 1 {
		t.Fatalf("cobertura: %d %s", rec.Code, rec.Body.String())
	}
}
