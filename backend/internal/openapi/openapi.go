// Package openapi lê um documento OpenAPI (3.x, ou Swagger 2.0), em JSON ou YAML, e devolve o
// catálogo de rotas do alvo para medir a cobertura dos cenários.
package openapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// MaxBytes limita o documento.
const MaxBytes = 5 << 20

var methods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

type doc struct {
	OpenAPI string `json:"openapi"`
	Swagger string `json:"swagger"`
	Info    struct {
		Title   string `json:"title"`
		Version string `json:"version"`
	} `json:"info"`
	Security   []map[string]any                      `json:"security"`
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Parameters map[string]param `json:"parameters"`
	} `json:"components"`
	Parameters map[string]param `json:"parameters"` // Swagger 2.0
}

type param struct {
	Ref      string `json:"$ref"`
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}

type operation struct {
	OperationID string            `json:"operationId"`
	Summary     string            `json:"summary"`
	Tags        []string          `json:"tags"`
	Parameters  []param           `json:"parameters"`
	RequestBody json.RawMessage   `json:"requestBody"`
	Responses   map[string]any    `json:"responses"`
	Security    *[]map[string]any `json:"security"`
}

// Parse lê o documento (JSON ou YAML). source vai para o catálogo (ex.: nome do arquivo).
func Parse(data []byte, source string) (*scenario.Catalog, error) {
	data, err := toJSON(data)
	if err != nil {
		return nil, err
	}
	var d doc
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("o arquivo não é um documento OpenAPI: %v", err)
	}
	if d.OpenAPI == "" && d.Swagger == "" {
		return nil, errors.New("o arquivo não é um documento OpenAPI (falta o campo \"openapi\" ou \"swagger\")")
	}
	if len(d.Paths) == 0 {
		return nil, errors.New("o documento OpenAPI não tem rotas (paths)")
	}
	// O prefixo do servidor (servers[0].url ou basePath) não entra: a cobertura casa a rota pelo
	// fim do caminho, então /app/api/itens no cenário casa com /api/itens do documento.
	refs := d.Components.Parameters
	if refs == nil {
		refs = d.Parameters
	}
	resolve := func(p param) param {
		if p.Ref == "" {
			return p
		}
		name := p.Ref[strings.LastIndex(p.Ref, "/")+1:]
		if r, ok := refs[name]; ok {
			return r
		}
		return p
	}
	c := &scenario.Catalog{Title: d.Info.Title, Version: d.Info.Version, Source: source}
	paths := make([]string, 0, len(d.Paths))
	for p := range d.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		item := d.Paths[p]
		var shared []param
		if raw, ok := item["parameters"]; ok {
			_ = json.Unmarshal(raw, &shared)
		}
		for _, m := range methods {
			raw, ok := item[m]
			if !ok {
				continue
			}
			var o operation
			if err := json.Unmarshal(raw, &o); err != nil {
				return nil, fmt.Errorf("rota %s %s: %v", strings.ToUpper(m), p, err)
			}
			op := scenario.Operation{Method: strings.ToUpper(m), Path: p, ID: o.OperationID, Summary: o.Summary}
			if len(o.Tags) > 0 {
				op.Tag = o.Tags[0]
			}
			// Segurança da operação vence a global; lista vazia = rota aberta.
			sec := d.Security
			if o.Security != nil {
				sec = *o.Security
			}
			op.Secured = len(sec) > 0 && !hasEmpty(sec)
			seen := map[string]bool{}
			for _, list := range [][]param{o.Parameters, shared} {
				for _, pr := range list {
					pr = resolve(pr)
					key := pr.In + ":" + pr.Name
					if pr.Name == "" || seen[key] {
						continue
					}
					seen[key] = true
					if pr.In == "body" {
						op.HasBody = true
						continue
					}
					op.Params = append(op.Params, scenario.Param{Name: pr.Name, In: pr.In, Required: pr.Required})
				}
			}
			if len(o.RequestBody) > 0 && string(o.RequestBody) != "null" {
				op.HasBody = true
			}
			for code := range o.Responses {
				op.Responses = append(op.Responses, code)
			}
			sort.Strings(op.Responses)
			c.Operations = append(c.Operations, op)
		}
	}
	if len(c.Operations) == 0 {
		return nil, errors.New("o documento OpenAPI não tem operações (get, post...)")
	}
	if len(c.Operations) > scenario.MaxCatalogOperations {
		return nil, fmt.Errorf("o documento tem %d rotas; o limite é %d", len(c.Operations), scenario.MaxCatalogOperations)
	}
	return c, nil
}

// hasEmpty: um item {} na lista de segurança torna a autenticação opcional.
func hasEmpty(sec []map[string]any) bool {
	for _, s := range sec {
		if len(s) == 0 {
			return true
		}
	}
	return false
}

// toJSON aceita JSON ou YAML e devolve JSON.
func toJSON(data []byte) ([]byte, error) {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") {
		return data, nil
	}
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("o arquivo não é JSON nem YAML: %v", err)
	}
	out, err := json.Marshal(normalize(v))
	if err != nil {
		return nil, fmt.Errorf("YAML com tipo não suportado: %v", err)
	}
	return out, nil
}

// normalize troca map[any]any (que o YAML pode produzir) por map[string]any.
func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalize(x)
		}
		return t
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[fmt.Sprint(k)] = normalize(x)
		}
		return m
	case []any:
		for i, x := range t {
			t[i] = normalize(x)
		}
		return t
	}
	return v
}
