package scenario

import (
	"strings"
	"testing"
)

func journeyScenario(js ...Journey) Scenario {
	return Scenario{Name: "j", Target: Target{Container: "c", BaseURL: "http://c"}, Journeys: js,
		Profile: Profile{Type: ProfileRamp, VUs: 1, DurationSeconds: 10}}
}

func TestValidateJourneys(t *testing.T) {
	ok := Journey{Name: "cadastro", Weight: 3, Steps: []Step{
		{Name: "login", Method: "post", Path: "/login", Once: true, Extract: []Extract{{Name: "token", From: FromJSON, Path: "token"}}},
		{Name: "cria", Method: "POST", Path: "/itens", Body: `{"doc":"{{cnpj|mascara}}","tel":"{{$celular}}","n":"{{$digits:8}}"}`,
			Headers: map[string]string{"Authorization": "Bearer {{token}}"},
			Set:     []VarDef{{Name: "cnpj", Value: "{{$cnpj}}"}},
			Extract: []Extract{{Name: "id", From: FromJSON, Path: "dados.id"}},
			Asserts: []Assertion{{Name: "criado", Source: AssertStatus, Op: OpEquals, Value: "201,200"}, {Source: AssertJSON, Path: "[*].tipo", Op: OpEquals, Value: "x"}}},
		{Name: "lê", Method: "GET", Path: "/itens/{{id}}", Asserts: []Assertion{{Source: AssertJSON, Path: "doc", Op: OpEquals, Value: "{{cnpj|mascara}}"},
			{Source: AssertStatus, Op: OpEquals, Value: "2xx"}, {Source: AssertJSON, Path: "data", Op: OpMatches, Value: `^\d{4}-`}}},
	}}
	if err := journeyScenario(ok).Validate(); err != nil {
		t.Fatalf("esperava válido: %v", err)
	}
	if got := journeyScenario(ok).Requests(); len(got) != 3 || got[2].Journey != "cadastro" || got[2].Method != "GET" {
		t.Fatalf("requisições: %+v", got)
	}
	if a := journeyScenario(ok).Assertions(); len(a) != 5 || a[2].Request != 2 {
		t.Fatalf("conferências: %+v", a)
	}

	bad := Journey{Name: "ruim", Weight: 0, Steps: []Step{
		{Method: "GET", Path: "/a/{{id}}"},
		{Method: "GET", Path: "/b", Once: true, Body: "{{$inexistente}} {{x|nada}}"},
		{Method: "GET", Path: "/c", Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "ok"}, {Source: AssertJSON, Path: "a..b", Op: OpEquals},
			{Source: AssertBody, Op: OpMatches, Value: "("}}, Extract: []Extract{{Name: "1x", From: FromJSON, Path: "id"}}},
	}}
	err := journeyScenario(bad).Validate()
	if err == nil {
		t.Fatal("esperava erros")
	}
	for _, want := range []string{"peso deve ser pelo menos 1", "{{id}} não foi definida antes", "vêm antes dos demais", "gerador desconhecido",
		"filtro desconhecido", "status esperado inválido", "caminho JSON inválido", "expressão regular inválida", `nome de variável inválido "1x"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("faltou o erro %q em: %v", want, err)
		}
	}
}

func TestDescribe(t *testing.T) {
	cases := map[string]Assertion{
		"status igual a 201":               {Source: AssertStatus, Op: OpEquals, Value: "201"},
		`json mensagem contém "já existe"`: {Source: AssertJSON, Path: "mensagem", Op: OpContains, Value: "já existe"},
		"json id casa /^[0-9a-f-]{36}$/":   {Source: AssertJSON, Path: "id", Op: OpMatches, Value: "^[0-9a-f-]{36}$"},
		"cabeçalho Location existe":        {Source: AssertHeader, Path: "Location", Op: OpExists},
	}
	for want, a := range cases {
		if got := a.Describe(); got != want {
			t.Errorf("%q, esperado %q", got, want)
		}
	}
}
