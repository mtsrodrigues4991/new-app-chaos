package postman

import (
	"os"
	"strings"
	"testing"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

func importFile(t *testing.T, path string) *Result {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Import(b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func valid(t *testing.T, js []scenario.Journey) {
	t.Helper()
	sc := scenario.Scenario{Name: "x", Target: scenario.Target{Container: "c", BaseURL: "http://x"}, Journeys: js,
		Profile: scenario.Profile{Type: scenario.ProfileRamp, VUs: 1, DurationSeconds: 10}}
	if err := sc.Validate(); err != nil {
		t.Fatalf("jornadas importadas não passam na validação: %v", err)
	}
}

func validAuth(t *testing.T, r *Result) {
	t.Helper()
	sc := scenario.Scenario{Name: "x", Target: scenario.Target{Container: "c", BaseURL: "http://x"}, Journeys: r.Journeys, Auth: r.Auth,
		Profile: scenario.Profile{Type: scenario.ProfileRamp, VUs: 1, DurationSeconds: 10}}
	if err := sc.Validate(); err != nil {
		t.Fatalf("importação não passa na validação: %v", err)
	}
}

func step(t *testing.T, j scenario.Journey, prefix string) scenario.Step {
	t.Helper()
	for _, s := range j.Steps {
		if strings.HasPrefix(s.Name, prefix) {
			return s
		}
	}
	t.Fatalf("jornada %q sem o passo %q", j.Name, prefix)
	return scenario.Step{}
}

// A collection do itau-case-pix: pastas viram jornadas, o id criado no POST é guardado e usado
// nas pastas seguintes, os geradores de celular e CNPJ viram coringas e as conferências do
// corpo viram regras. O que não dá para traduzir vira aviso, sem impedir a importação.
func TestImportPix(t *testing.T) {
	r := importFile(t, "testdata/pix.postman_collection.json")
	validAuth(t, r)
	if r.Stats.Requests != 45 || r.Stats.Journeys != 7 || r.Stats.Steps != 49 || r.Stats.Assertions != 89 {
		t.Fatalf("contagem inesperada: %+v", r.Stats)
	}
	if len(r.Warnings) != 4 {
		t.Fatalf("esperava 4 avisos (contas.length, template literal e o if/else do limite), veio %d: %v", len(r.Warnings), r.Warnings)
	}
	byName := map[string]scenario.Journey{}
	for _, j := range r.Journeys {
		byName[j.Name] = j
	}
	inc := step(t, byName["01 - Inclusão"], "1.1")
	if inc.Path != "/api/v1/pix-keys" || inc.Method != "POST" || inc.Headers["Content-Type"] != "application/json" ||
		!strings.Contains(inc.Body, `"valorChave": "{{celularMascarado}}"`) {
		t.Fatalf("passo 1.1 inesperado: %+v", inc)
	}
	if len(inc.Set) != 2 || inc.Set[0] != (scenario.VarDef{Name: "celular", Value: "{{$celular}}"}) ||
		inc.Set[1] != (scenario.VarDef{Name: "celularMascarado", Value: "{{celular|mascara}}"}) {
		t.Fatalf("variáveis do 1.1: %+v", inc.Set)
	}
	if len(inc.Extract) != 1 || inc.Extract[0] != (scenario.Extract{Name: "id", From: scenario.FromJSON, Path: "id"}) {
		t.Fatalf("extração do 1.1: %+v", inc.Extract)
	}
	cnpj := step(t, byName["01 - Inclusão"], "1.3")
	if cnpj.Set[0].Value != "{{$cnpj}}" || cnpj.Set[1].Value != "{{cnpj|mascara}}" {
		t.Fatalf("CNPJ: %+v", cnpj.Set)
	}
	email := step(t, byName["01 - Inclusão"], "1.2")
	if email.Set[0] != (scenario.VarDef{Name: "emailSufixo", Value: "{{$sufixo}}"}) {
		t.Fatalf("e-mail: %+v", email.Set)
	}

	// A consulta depende do id criado na inclusão: o 1.1 entra no começo da jornada.
	cons := byName["02 - Consulta"]
	if !strings.HasPrefix(cons.Steps[0].Name, "1.1") || len(cons.Steps) != 5 {
		t.Fatalf("jornada de consulta sem o passo que cria o id: %v", names(cons))
	}
	get := step(t, cons, "2.1")
	want := []string{"status igual a 200", "json valorChave igual a {{celular}}", `json dataHoraInclusao casa /^\d{2}\/\d{2}\/\d{4}$/`, `json dataHoraInativacao igual a ""`}
	for i, w := range want {
		if got := get.Asserts[i].Describe(); got != w {
			t.Fatalf("conferência %d do 2.1: %q, esperado %q", i, got, w)
		}
	}
	if a := step(t, cons, "2.3").Asserts[1]; a.Path != "[*].tipoChave" || a.Value != "cnpj" || a.Name != "todas do tipo cnpj" {
		t.Fatalf("forEach virou %+v", a)
	}
	// Status esperado diferente de 2xx vira conferência de status.
	if a := step(t, byName["04 - Inativação"], "4.2").Asserts; a[0].Value != "422" || a[1].Op != scenario.OpContains || a[1].Value != "ja foi desativada" {
		t.Fatalf("4.2: %+v", a)
	}
	if a := step(t, byName["05 - Cenários de erro: inclusão"], "5.10").Asserts[1]; a.Path != "mensagem" || a.Op != scenario.OpExists {
		t.Fatalf("to.have.property virou %+v", a)
	}
	// A jornada de erros de inclusão traz o 1.2 (o e-mail que 5.1 tenta duplicar).
	if e := byName["05 - Cenários de erro: inclusão"]; !strings.HasPrefix(e.Steps[0].Name, "1.2") {
		t.Fatalf("5.1 depende do 1.2: %v", names(e))
	}

	// O login da maria vira o login dos usuários virtuais; o do joao, um usuário só para "entrar como".
	a := r.Auth
	if a == nil || len(a.Users) != 2 || a.Users[0] != (scenario.Credential{Username: "maria", Password: "maria123"}) ||
		a.Users[1] != (scenario.Credential{Username: "joao", Password: "joao123", OnlyAs: true}) || a.Value != "Bearer {{token}}" {
		t.Fatalf("login: %+v", a)
	}
	sec := byName["07 - Login e dono por recurso"]
	if !strings.HasPrefix(sec.Steps[0].Name, "1.3") {
		t.Fatalf("o login do joao sai da jornada; ela começa pelo cadastro da chave: %v", names(sec))
	}
	if st := step(t, sec, "7.1"); !st.NoAuth || st.User != "" {
		t.Fatalf("sem token: %+v", st)
	}
	if st := step(t, sec, "7.2"); st.Headers["Authorization"] != "Bearer nao.e.um.token" {
		t.Fatalf("token inválido mantém o próprio cabeçalho: %+v", st)
	}
	for _, p := range []string{"7.5", "7.6", "7.7", "7.8", "7.9"} {
		if st := step(t, sec, p); st.User != "joao" || st.Headers["Authorization"] != "" {
			t.Fatalf("%s deveria entrar como joao: %+v", p, st)
		}
	}
	if st := step(t, sec, "7.10"); st.User != "" || st.NoAuth {
		t.Fatalf("7.10 é a própria maria: %+v", st)
	}
}

func names(j scenario.Journey) []string {
	var out []string
	for _, s := range j.Steps {
		out = append(out, s.Name)
	}
	return out
}

// Login com token no nível da collection: o passo de login roda uma vez por usuário virtual,
// vem primeiro em cada jornada e o token vai no cabeçalho Authorization das demais.
func TestImportBearerLogin(t *testing.T) {
	col := `{
 "info": {"name": "API", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
 "auth": {"type": "bearer", "bearer": [{"key": "token", "value": "{{token}}", "type": "string"}]},
 "variable": [{"key": "baseUrl", "value": "http://localhost:8080"}, {"key": "usuario", "value": "maria"}, {"key": "token", "value": ""}],
 "item": [
  {"name": "00 - Login", "item": [{"name": "Login", "request": {"auth": {"type": "noauth"}, "method": "POST",
    "url": {"raw": "{{baseUrl}}/api/v1/auth/login"}, "body": {"mode": "raw", "raw": "{\"usuario\":\"{{usuario}}\"}", "options": {"raw": {"language": "json"}}}},
    "event": [{"listen": "test", "script": {"exec": ["pm.test('logou', () => pm.response.to.have.status(200));", "const json = pm.response.json();", "pm.collectionVariables.set('token', json.token);"]}}]}]},
  {"name": "01 - Itens", "item": [{"name": "Listar", "request": {"method": "GET", "url": "{{baseUrl}}/itens?pagina={{$randomInt}}",
    "header": [{"key": "X-Desligado", "value": "1", "disabled": true}]},
    "event": [{"listen": "test", "script": {"exec": [
      "// comentário com pm.expect( dentro",
      "pm.test('ok', function () { pm.response.to.be.ok; });",
      "pm.test('lista', () => { pm.expect(pm.response.json().itens).to.not.be.empty; pm.expect(pm.response.json().itens[0]).to.have.property('id', 7); });",
      "pm.test('status', () => pm.expect(pm.response.code).to.be.oneOf([200, 206]));",
      "pm.test('tipo', () => pm.expect(pm.response.headers.get('Content-Type')).to.include('json'));",
      "pm.test('rápido', () => pm.expect(pm.response.responseTime).to.be.below(200));"]}}]}]}
 ]}`
	r, err := Import([]byte(col))
	if err != nil {
		t.Fatal(err)
	}
	validAuth(t, r)
	if r.Auth == nil || len(r.Journeys) != 1 {
		t.Fatalf("o login da collection deveria virar o login dos usuários virtuais: %+v", r)
	}
	a := r.Auth
	if a.Header != "Authorization" || a.Value != "Bearer {{token}}" || len(a.Users) != 1 || a.Users[0].Username != "maria" ||
		a.Login.Path != "/api/v1/auth/login" || a.Login.Body != `{"usuario":"{{usuario}}"}` || a.Login.Once || len(a.Login.Set) != 0 {
		t.Fatalf("login: %+v", a)
	}
	if a.Login.Extract[0] != (scenario.Extract{Name: "token", From: scenario.FromJSON, Path: "token"}) {
		t.Fatalf("token: %+v", a.Login.Extract)
	}
	list := r.Journeys[0].Steps[0]
	if len(r.Journeys[0].Steps) != 1 || list.Headers["Authorization"] != "" || list.Path != "/itens?pagina={{$randomInt}}" || list.Headers["X-Desligado"] != "" {
		t.Fatalf("listar (o cabeçalho fica com o login do cenário): %+v", list)
	}
	var got []string
	for _, a := range list.Asserts {
		got = append(got, a.Describe())
	}
	want := []string{"status igual a 2xx", "json itens não vazio", "json itens[0].id igual a 7", "status igual a 200,206", "cabeçalho Content-Type contém json"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("conferências:\n%v\nesperado\n%v", got, want)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "responseTime") {
		t.Fatalf("esperava só o aviso do tempo de resposta: %v", r.Warnings)
	}
}

func TestImportRejectsNonCollection(t *testing.T) {
	for _, in := range []string{`[]`, `{"openapi":"3.0.0","paths":{}}`, `{"info":{"name":"x"},"item":[]}`, `não é json`} {
		if _, err := Import([]byte(in)); err == nil {
			t.Fatalf("aceitou %s", in)
		}
	}
}
