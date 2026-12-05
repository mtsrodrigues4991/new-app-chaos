package stepexec

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

func TestRenderGeneratorsAndFilters(t *testing.T) {
	vars := map[string]string{"cpf": "12345678909", "nome": "Ana", "q": "a b&c"}
	c := Context{VU: 3, Iter: 7}
	cases := map[string]string{
		"{{cpf|mascara}}":         "123.456.789-09",
		"{{ nome | maiusculo }}":  "ANA",
		"{{q|url}}":               "a%20b%26c",
		"{{ausente}}":             "",
		"vu={{$vu}} it={{$iter}}": "vu=3 it=7",
		"{{$digits:4}}":           `^\d{4}$`,
		"{{$celular}}":            `^\+55119\d{8}$`,
		"{{$cpf}}":                `^\d{11}$`,
		"{{$cnpj}}":               `^\d{14}$`,
		"{{$uuid}}":               `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
		"{{$email}}":              `^u[0-9a-z]+@exemplo\.com$`,
	}
	for in, want := range cases {
		got := Render(in, vars, c)
		if strings.HasPrefix(want, "^") {
			if !regexp.MustCompile(want).MatchString(got) {
				t.Errorf("Render(%q) = %q, não casa %s", in, got, want)
			}
		} else if got != want {
			t.Errorf("Render(%q) = %q, quer %q", in, got, want)
		}
	}
	if Render("+5511987654321", nil, c) != "+5511987654321" || mascara("+5511987654321") != "+55 (11) 98765-4321" {
		t.Errorf("máscara de celular: %q", mascara("+5511987654321"))
	}
}

func TestCPFGeneratedIsValid(t *testing.T) {
	for i := 0; i < 50; i++ {
		d := Render("{{$cpf}}", nil, Context{})
		n := make([]int, 11)
		for j := range d {
			n[j] = int(d[j] - '0')
		}
		if dv(n[:9], []int{10, 9, 8, 7, 6, 5, 4, 3, 2}) != n[9] || dv(n[:10], []int{11, 10, 9, 8, 7, 6, 5, 4, 3, 2}) != n[10] {
			t.Fatalf("CPF inválido %s", d)
		}
	}
}

func resp(status int, body string) *Response {
	return &Response{Status: status, Header: http.Header{"X-Id": {"42"}}, Body: []byte(body)}
}

func TestEvaluate(t *testing.T) {
	list := `[{"valorChave":"a","tipo":"cpf"},{"valorChave":"b","tipo":"cpf"},{"valorChave":"a","tipo":"email"}]`
	obj := `{"id":7,"dados":{"nome":"Ana","itens":[1,2,3]},"vazio":"","nulo":null}`
	cases := []struct {
		a    scenario.Assertion
		r    *Response
		want bool
	}{
		{scenario.Assertion{Source: "status", Op: "equals", Value: "2xx"}, resp(201, ""), true},
		{scenario.Assertion{Source: "status", Op: "equals", Value: "200,201"}, resp(204, ""), false},
		{scenario.Assertion{Source: "status", Op: "not_equals", Value: "2xx"}, resp(403, ""), true},
		{scenario.Assertion{Source: "status", Op: "not_equals", Value: "2xx"}, resp(200, ""), false},
		{scenario.Assertion{Source: "json", Path: "id", Op: "equals", Value: "7"}, resp(200, obj), true},
		{scenario.Assertion{Source: "json", Path: "id", Op: "not_equals", Value: "7"}, resp(200, obj), false},
		{scenario.Assertion{Source: "json", Path: "dados.nome", Op: "matches", Value: "^A"}, resp(200, obj), true},
		{scenario.Assertion{Source: "json", Path: "dados.itens", Op: "contains", Value: "2"}, resp(200, obj), true},
		{scenario.Assertion{Source: "json", Path: "vazio", Op: "empty"}, resp(200, obj), true},
		{scenario.Assertion{Source: "json", Path: "nulo", Op: "exists"}, resp(200, obj), true},
		{scenario.Assertion{Source: "json", Path: "naoha", Op: "exists"}, resp(200, obj), false},
		{scenario.Assertion{Source: "json", Path: "[*].tipo", Op: "equals", Value: "cpf"}, resp(200, list), false},
		{scenario.Assertion{Source: "json", Path: "[*].tipo", Op: "not_equals", Value: "cnpj"}, resp(200, list), true},
		{scenario.Assertion{Source: "json", Path: "[*]", Op: "count_max", Value: "3"}, resp(200, list), true},
		{scenario.Assertion{Source: "json", Path: "[*]", Op: "count_max", Value: "2"}, resp(200, list), false},
		{scenario.Assertion{Source: "json", Path: "dados.itens", Op: "count_max", Value: "2"}, resp(200, obj), false},
		{scenario.Assertion{Source: "json", Path: "[*]", Op: "count_max", Value: "2"}, resp(404, `{"erro":"x"}`), true},
		{scenario.Assertion{Source: "json", Path: "[*].valorChave", Op: "unique"}, resp(200, list), false},
		{scenario.Assertion{Source: "json", Path: "[*].tipo", Op: "unique"}, resp(200, `[{"tipo":"a"},{"tipo":"b"}]`), true},
		{scenario.Assertion{Source: "json", Path: "id", Op: "equals", Value: "7"}, resp(200, "não é json"), false},
		{scenario.Assertion{Source: "body", Op: "contains", Value: "Ana"}, resp(200, obj), true},
		{scenario.Assertion{Source: "header", Path: "x-id", Op: "equals", Value: "42"}, resp(200, ""), true},
		{scenario.Assertion{Source: "json", Path: "id", Op: "equals", Value: "{{esperado}}"}, resp(200, obj), true},
	}
	for i, c := range cases {
		if got := Evaluate(c.a, c.r, map[string]string{"esperado": "7"}, Context{}); got != c.want {
			t.Errorf("caso %d (%s): %v, quer %v", i, c.a.Describe(), got, c.want)
		}
	}
}

// fakePix imita o pix: login devolve token por usuário; a chave 1 é da maria.
func fakePix(t *testing.T, logins *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login":
			logins.Add(1)
			var b struct{ Usuario, Senha string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b.Senha != b.Usuario+"123" {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "tk-" + b.Usuario})
		case r.URL.Path == "/chaves/1":
			switch r.Header.Get("Authorization") {
			case "Bearer tk-maria":
				_, _ = w.Write([]byte(`{"id":"1","dono":"maria"}`))
			case "Bearer tk-joao":
				w.WriteHeader(404)
			case "Bearer tk-hacker":
				_, _ = w.Write([]byte(`{"id":"1","dono":"maria"}`)) // furo de BOLA
			default:
				w.WriteHeader(401)
			}
		case r.URL.Path == "/fora":
			w.WriteHeader(503)
		default:
			w.WriteHeader(404)
		}
	}))
}

func pixAuth(users ...string) *scenario.Auth {
	a := &scenario.Auth{Header: "Authorization", Value: "Bearer {{token}}",
		Login: scenario.Step{Name: "login", Method: "POST", Path: "/login", Body: `{"usuario":"{{usuario}}","senha":"{{senha}}"}`,
			Extract: []scenario.Extract{{Name: "token", From: "json", Path: "token"}}}}
	for _, u := range users {
		a.Users = append(a.Users, scenario.Credential{Username: u, Password: u + "123"})
	}
	return a
}

func TestStepPerUserLoginAndBOLA(t *testing.T) {
	var logins atomic.Int32
	srv := fakePix(t, &logins)
	defer srv.Close()
	e := New(srv.URL, pixAuth("maria", "joao", "hacker"), 2*time.Second)
	notLeak := []scenario.Assertion{{Source: "status", Op: "not_equals", Value: "2xx"}}
	ctx := context.Background()

	own := e.Step(ctx, scenario.Step{Name: "maria lê", Method: "GET", Path: "/chaves/1",
		Asserts: []scenario.Assertion{{Source: "json", Path: "dono", Op: "equals", Value: "maria"}}}, map[string]string{}, Context{})
	if own.Outcome != Passed || own.User != "maria" {
		t.Fatalf("sem 'entrar como' usa o primeiro usuário: %+v", own)
	}
	r := e.Step(ctx, scenario.Step{Name: "joao tenta", User: "joao", Method: "GET", Path: "/chaves/1", Asserts: notLeak}, map[string]string{}, Context{})
	if r.Outcome != Passed || r.Status != 404 {
		t.Fatalf("joão não lê a chave da maria: %+v", r)
	}
	r = e.Step(ctx, scenario.Step{Name: "hacker tenta", User: "hacker", Method: "GET", Path: "/chaves/1", Asserts: notLeak}, map[string]string{}, Context{})
	if r.Outcome != Failed || len(r.FailedAsserts) != 1 || !strings.Contains(r.Body, "maria") {
		t.Fatalf("o furo vira violação com a resposta como prova: %+v", r)
	}
	r = e.Step(ctx, scenario.Step{Name: "sem token", NoAuth: true, Method: "GET", Path: "/chaves/1", Asserts: notLeak}, map[string]string{}, Context{})
	if r.Outcome != Passed || r.Status != 401 || r.User != "" {
		t.Fatalf("sem login: %+v", r)
	}
	if logins.Load() != 3 {
		t.Fatalf("um login por usuário, reaproveitado: %d", logins.Load())
	}
	r = e.Step(ctx, scenario.Step{Name: "fora", Method: "GET", Path: "/fora", Asserts: notLeak}, map[string]string{}, Context{})
	if r.Outcome != Unavailable {
		t.Fatalf("503 é indisponibilidade, não prova: %+v", r)
	}
}

func TestLoginFailureAndExtractMissing(t *testing.T) {
	var logins atomic.Int32
	srv := fakePix(t, &logins)
	defer srv.Close()
	auth := pixAuth("maria")
	auth.Users = append(auth.Users, scenario.Credential{Username: "ze", Password: "errada"})
	e := New(srv.URL, auth, 2*time.Second)
	r := e.Step(context.Background(), scenario.Step{Name: "x", User: "ze", Method: "GET", Path: "/chaves/1"}, map[string]string{}, Context{})
	if r.Outcome != LoginFailed || r.Request != "" {
		t.Fatalf("login recusado, sem guardar a senha: %+v", r)
	}
	vars := map[string]string{}
	res := e.Run(context.Background(), []scenario.Step{
		{Name: "guarda", Method: "GET", Path: "/chaves/1", Extract: []scenario.Extract{{Name: "outro", From: "json", Path: "naoha"}}},
		{Name: "não roda", Method: "GET", Path: "/chaves/{{outro}}"},
	}, vars, Context{})
	if len(res) != 1 || res[0].Outcome != Missing {
		t.Fatalf("valor ausente para a sequência: %+v", res)
	}
}

func TestRelogin401(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			_, _ = w.Write([]byte(`{"token":"t` + string(rune('0'+n.Add(1))) + `"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer t2" { // o primeiro token "venceu"
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	e := New(srv.URL, pixAuth("maria"), 2*time.Second)
	r := e.Step(context.Background(), scenario.Step{Name: "x", Method: "GET", Path: "/a",
		Asserts: []scenario.Assertion{{Source: "status", Op: "equals", Value: "200"}}}, map[string]string{}, Context{})
	if r.Outcome != Passed || n.Load() != 2 {
		t.Fatalf("401 refaz o login uma vez: %+v, logins %d", r, n.Load())
	}
}
