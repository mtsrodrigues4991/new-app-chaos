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

func authOK() *Auth {
	return &Auth{
		Users: []Credential{{Username: "carga0001", Password: "carga123"}, {Username: "maria", Password: "maria123", OnlyAs: true}},
		Login: Step{Method: "POST", Path: "/login", Body: `{"usuario":"{{usuario}}","senha":"{{senha}}"}`,
			Extract: []Extract{{Name: "token", From: FromJSON, Path: "token"}, {Name: "conta", From: FromJSON, Path: "contas[0].numeroConta"}},
			Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "200"}}},
		Header: "Authorization", Value: "Bearer {{token}}",
	}
}

// Com o login dos usuários virtuais, os passos usam o que o login guardou; "entrar como" pede um
// usuário da lista e não combina com "sem login".
func TestValidateAuth(t *testing.T) {
	steps := []Step{
		{Name: "minhas", Method: "GET", Path: "/contas/{{conta}}/chaves"},
		{Name: "bola", Method: "GET", Path: "/contas/{{conta}}/chaves", User: "maria", Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "403"}}},
		{Name: "anônimo", Method: "GET", Path: "/chaves", NoAuth: true, Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "401"}}},
	}
	sc := journeyScenario(Journey{Name: "j", Weight: 1, Steps: steps})
	sc.Auth = authOK()
	if err := sc.Validate(); err != nil {
		t.Fatalf("esperava válido: %v", err)
	}
	// Sem o login, {{conta}} não existe e "entrar como" não tem de quem.
	sc.Auth = nil
	err := sc.Validate()
	if err == nil || !strings.Contains(err.Error(), "{{conta}} não foi definida antes") || !strings.Contains(err.Error(), `"entrar como" pede o login`) {
		t.Fatalf("esperava erros sem login: %v", err)
	}

	bad := authOK()
	bad.Users = []Credential{{Username: "maria", OnlyAs: true}, {Username: "maria", OnlyAs: true}}
	bad.Header = "Auth orization"
	bad.Login.Extract = nil
	bad.Value = "Bearer {{jwt}}"
	sc = journeyScenario(Journey{Name: "j", Weight: 1, Steps: []Step{
		{Method: "GET", Path: "/a", User: "ninguem"},
		{Method: "GET", Path: "/b", User: "maria", NoAuth: true},
	}})
	sc.Auth = bad
	err = sc.Validate()
	if err == nil {
		t.Fatal("esperava erros")
	}
	for _, want := range []string{"pelo menos um usuário para os usuários virtuais", "aparece duas vezes", "nome do cabeçalho", "guarde pelo menos o token", "{{jwt}}, que o login não guarda",
		`o usuário "ninguem" não está na lista`, `"entrar como" e "sem login" não combinam`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("faltou o erro %q em: %v", want, err)
		}
	}
}

func TestRedacted(t *testing.T) {
	sc := journeyScenario()
	sc.Auth = authOK()
	for i := range 10 {
		sc.Auth.Users = append(sc.Auth.Users, Credential{Username: "carga" + string(rune('a'+i)), Password: "x"})
	}
	r := sc.Redacted()
	// 5 usuários virtuais + o de "entrar como" (maria), que a IA precisa conhecer.
	if r.Auth.UsersTotal != 12 || len(r.Auth.Users) != 6 || r.Auth.Users[0].Password != "***" || r.Auth.Users[1].OnlyAs != true {
		t.Fatalf("cópia sem senhas: %+v", r.Auth)
	}
	if sc.Auth.Users[0].Password != "carga123" || len(sc.Auth.Users) != 12 || sc.Auth.UsersTotal != 0 {
		t.Fatalf("o original não pode mudar: %+v", sc.Auth)
	}
}

func TestCoverage(t *testing.T) {
	sc := journeyScenario(Journey{Name: "j", Weight: 1, Steps: []Step{
		{Name: "cria", Method: "POST", Path: "/app/api/itens", Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "201"}}},
		{Name: "lê", Method: "GET", Path: "/app/api/itens/{{id}}"},
		{Name: "novo", Method: "GET", Path: "/app/api/itens/novo?x=1"},
		{Name: "anônimo", Method: "GET", Path: "/app/api/itens/{{id}}", NoAuth: true, Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "401"}}},
		{Name: "alheio", Method: "GET", Path: "/app/api/itens/{{id}}", User: "b", Asserts: []Assertion{{Source: AssertStatus, Op: OpEquals, Value: "404"}}},
		{Name: "fora", Method: "GET", Path: "/outra"},
	}})
	sc.Catalog = &Catalog{Operations: []Operation{
		{Method: "POST", Path: "/api/itens", Responses: []string{"201", "422"}, Secured: true},
		{Method: "GET", Path: "/api/itens/{id}", Responses: []string{"200", "401", "404", "5XX"}, Secured: true},
		{Method: "GET", Path: "/api/itens/novo", Responses: []string{"200"}},
		{Method: "DELETE", Path: "/api/itens/{id}", Secured: true},
	}}
	c := sc.CoverageOf()
	if c.Operations != 4 || c.Covered != 3 || c.Pct != 75 || c.Secured != 3 || c.SecuredNoAuth != 1 || c.SecuredOtherUser != 1 {
		t.Fatalf("cobertura: %+v", c)
	}
	if it := c.Items[0]; strings.Join(it.Checked, ",") != "201" || strings.Join(it.Unchecked, ",") != "422" {
		t.Fatalf("POST: %+v", it)
	}
	if it := c.Items[1]; len(it.Steps) != 3 || strings.Join(it.Checked, ",") != "2xx,401,404" || strings.Join(it.Unchecked, ",") != "5XX" || !it.NoAuth || !it.OtherUser {
		t.Fatalf("GET por id: %+v", it)
	}
	if it := c.Items[2]; len(it.Steps) != 1 || it.Steps[0] != "j › novo" {
		t.Fatalf("/novo ganha do {id}: %+v", it)
	}
	if len(c.Outside) != 1 || c.Outside[0] != "j › fora" {
		t.Fatalf("fora do catálogo: %v", c.Outside)
	}
	if (Scenario{}).CoverageOf() != nil {
		t.Fatal("sem catálogo não há cobertura")
	}
}

// Usuários por execução: a faixa anda a cada execução e dá a volta no fim da lista.
func TestAuthForRun(t *testing.T) {
	a := authOK() // carga0001 + maria (só "entrar como")
	for i := range 9 {
		a.Users = append(a.Users, Credential{Username: "u" + string(rune('a'+i)), Password: "x"})
	}
	if a.ForRun(3) != a {
		t.Fatal("sem usersPerRun, o login não muda")
	}
	a.UsersPerRun = 4 // 10 usuários virtuais
	for n, want := range map[int]int{0: 0, 1: 4, 2: 8, 3: 2} {
		if got := a.ForRun(n); got.Offset != want || a.Offset != 0 {
			t.Errorf("execução %d: offset %d, esperava %d", n, got.Offset, want)
		}
	}
	a.UsersPerRun = 11
	if errs := validateAuth(a); len(errs) == 0 || !strings.Contains(strings.Join(errs, ";"), "por execução") {
		t.Fatalf("mais usuários por execução do que na lista: %v", errs)
	}
}
