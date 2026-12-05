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
