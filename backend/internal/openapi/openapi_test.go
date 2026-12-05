package openapi

import (
	"os"
	"strings"
	"testing"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// O documento que o pix serve em /v3/api-docs (springdoc, OpenAPI 3.1).
func TestParsePix(t *testing.T) {
	data, err := os.ReadFile("testdata/pix.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data, "/v3/api-docs")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Operations) != 6 || c.Source != "/v3/api-docs" || c.Title == "" {
		t.Fatalf("catálogo: %+v", c)
	}
	by := map[string]scenario.Operation{}
	for _, op := range c.Operations {
		by[op.Method+" "+op.Path] = op
	}
	if op := by["POST /api/v1/auth/login"]; op.Secured || !op.HasBody || op.ID != "login" {
		t.Fatalf("o login é aberto e tem corpo: %+v", op)
	}
	if op := by["GET /api/v1/pix-keys/{id}"]; !op.Secured || len(op.Params) != 1 || op.Params[0] != (scenario.Param{Name: "id", In: "path", Required: true}) {
		t.Fatalf("consulta por id: %+v", op)
	}
	if op := by["GET /api/v1/pix-keys"]; len(op.Params) != 4 || op.Responses[0] != "200" {
		t.Fatalf("consulta por filtros: %+v", op)
	}
}

// YAML, Swagger 2.0, parâmetro por referência, segurança opcional ({}) e parâmetro do caminho.
func TestParseYAMLSwagger2(t *testing.T) {
	y := `
swagger: "2.0"
info: {title: Loja, version: "1"}
basePath: /v1
security: [{chave: []}]
parameters:
  Id: {name: id, in: path, required: true}
paths:
  /itens/{id}:
    parameters: [{$ref: "#/parameters/Id"}]
    get:
      responses: {"200": {description: ok}, "404": {description: não achou}}
    put:
      security: [{}, {chave: []}]
      parameters: [{name: corpo, in: body}]
      responses: {"200": {description: ok}}
  /saude:
    get:
      security: []
      responses: {default: {description: ok}}
`
	c, err := Parse([]byte(y), "loja.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Operations) != 3 {
		t.Fatalf("rotas: %+v", c.Operations)
	}
	get, put, saude := c.Operations[0], c.Operations[1], c.Operations[2]
	if get.Path != "/itens/{id}" || !get.Secured || len(get.Params) != 1 || get.Params[0].Name != "id" || strings.Join(get.Responses, ",") != "200,404" {
		t.Fatalf("get: %+v", get)
	}
	if put.Secured || !put.HasBody || len(put.Params) != 1 {
		t.Fatalf("put com segurança opcional e corpo: %+v", put)
	}
	if saude.Secured || saude.Responses[0] != "default" {
		t.Fatalf("saúde aberta: %+v", saude)
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{`{"info":{"name":"x"},"item":[]}`, `{"openapi":"3.0.0","paths":{}}`, "- a\n- b", `não: [é`} {
		if _, err := Parse([]byte(in), "x"); err == nil {
			t.Fatalf("aceitou %s", in)
		}
	}
}
