package load

import (
	"strings"
	"testing"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

func script(t *testing.T, s scenario.Scenario) string {
	t.Helper()
	js, err := Script(s)
	if err != nil {
		t.Fatal(err)
	}
	return js
}

func wantAll(t *testing.T, js string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(js, want) {
			t.Fatalf("script não contém %s:\n%s", want, js)
		}
	}
}

func TestScript(t *testing.T) {
	js := script(t, scenario.Scenario{
		Target:    scenario.Target{Container: "demo-api", BaseURL: "http://demo-api:8080/"},
		Endpoints: []scenario.Endpoint{{Method: "get", Path: "/items"}},
		Profile:   scenario.Profile{Type: scenario.ProfileRamp, VUs: 50, DurationSeconds: 30},
	})
	wantAll(t, js, `"http://demo-api:8080"`, `"stages":[{"duration":"30s","target":50}]`, `"path":"/items"`, `"method":"GET"`, `"weight":1`,
		`new Counter('status_5xx')`, `const WARMUP_MS = 0;`)
	// O modelo fechado continua como era: stages de VUs, sem executor de taxa.
	if strings.Contains(js, "arrival-rate") || strings.Contains(js, "scenarios") {
		t.Fatalf("perfil em VUs não pode usar taxa de chegada:\n%s", js)
	}
}

// No modelo aberto a taxa não depende da latência: executor de taxa de chegada, com os
// trechos em requisições por segundo e todos os VUs pré-alocados.
func TestScriptOpenModel(t *testing.T) {
	js := script(t, scenario.Scenario{
		Target:    scenario.Target{Container: "demo-api", BaseURL: "http://demo-api:8080"},
		Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/items", Weight: 3}, {Method: "POST", Path: "/orders", Weight: 1}},
		Profile:   scenario.Profile{Type: scenario.ProfilePlateau, VUs: 80, Rate: 200, DurationSeconds: 60, WarmupSeconds: 15},
	})
	wantAll(t, js, `"executor":"ramping-arrival-rate"`, `"timeUnit":"1s"`, `"startRate":0`, `"preAllocatedVUs":80`, `"maxVUs":80`,
		`{"duration":"48s","target":200}`, `const WARMUP_MS = 15000;`,
		`new Trend('steady_duration', true)`, `new Trend('ep_' + i + '_duration', true)`, `exec.instance.currentTestRunDuration >= WARMUP_MS`)
}

// Com jornadas, o script carrega as jornadas (com índices das requisições e conferências), lê o
// corpo só nos passos que conferem ou guardam algo do JSON e cria as métricas de conferências.
func TestScriptJourneys(t *testing.T) {
	sc := scenario.Scenario{
		Target: scenario.Target{Container: "pix", BaseURL: "http://pix:8080"},
		Journeys: []scenario.Journey{
			{Name: "cadastro", Weight: 2, Steps: []scenario.Step{
				{Name: "cria", Method: "post", Path: "/k", Body: `{"v":"{{celular|mascara}}"}`, Set: []scenario.VarDef{{Name: "celular", Value: "{{$celular}}"}},
					Extract: []scenario.Extract{{Name: "id", From: scenario.FromJSON, Path: "id"}},
					Asserts: []scenario.Assertion{{Name: "ok", Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: "200"}}},
				{Name: "lê", Method: "GET", Path: "/k/{{id}}"},
			}},
			{Name: "erro", Weight: 1, Steps: []scenario.Step{
				{Name: "sem filtro", Method: "GET", Path: "/k", Asserts: []scenario.Assertion{{Name: "422", Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: "422"},
					{Name: "msg", Source: scenario.AssertJSON, Path: "mensagem", Op: scenario.OpContains, Value: "filtro"}}},
			}},
		},
		Profile: scenario.Profile{Type: scenario.ProfileRamp, VUs: 10, DurationSeconds: 30},
	}
	js := script(t, sc)
	wantAll(t, js, `const JOURNEYS = [{"name":"cadastro","weight":2,"steps":[{"name":"cria","path":"/k"`,
		`"method":"POST","idx":0,"needBody":true,"hasStatus":true`, `{"name":"lê","path":"/k/{{id}}","method":"GET","idx":1,"needBody":false,"hasStatus":false`,
		`{"name":"msg","source":"json","path":"mensagem","op":"contains","value":"filtro","idx":2}`,
		`const EP = measured(3, 60);`, `const ASSERTED = Math.min(3, 150);`, `new Counter('steady_chk_fail')`, `new Rate('req_failed')`,
		`responseType: st.needBody ? 'text' : 'none'`, `% 11`)
	if strings.Contains(js, "ENDPOINTS") || strings.Contains(js, "%!") {
		t.Fatalf("script com resto do modo endpoints ou erro de formatação:\n%s", js)
	}
}

// Com login, o script leva as credenciais e o passo de login, e cada passo manda o cabeçalho
// (ou não, com "sem login"; ou o de outro usuário, com "entrar como").
func TestScriptAuth(t *testing.T) {
	sc := scenario.Scenario{
		Target: scenario.Target{Container: "pix", BaseURL: "http://pix:8080"},
		Auth: &scenario.Auth{
			Users: []scenario.Credential{{Username: "carga0001", Password: "carga123"}, {Username: "maria", Password: "maria123"}},
			Login: scenario.Step{Method: "POST", Path: "/login", Body: `{"usuario":"{{usuario}}","senha":"{{senha}}"}`,
				Extract: []scenario.Extract{{Name: "token", From: scenario.FromJSON, Path: "token"}}},
			Header: "Authorization", Value: "Bearer {{token}}",
		},
		Journeys: []scenario.Journey{{Name: "j", Weight: 1, Steps: []scenario.Step{
			{Name: "minhas", Method: "GET", Path: "/k"},
			{Name: "bola", Method: "GET", Path: "/k", User: "maria"},
			{Name: "anônimo", Method: "GET", Path: "/k", NoAuth: true},
		}}},
		Profile: scenario.Profile{Type: scenario.ProfileRamp, VUs: 2, DurationSeconds: 10},
	}
	js := script(t, sc)
	wantAll(t, js, `const AUTH = {"header":"Authorization","login":{"name":"","path":"/login"`, `"users":[{"username":"carga0001","password":"carga123"}`,
		`"value":"Bearer {{token}}"`, `"user":"maria"`, `"noAuth":true`, `new Counter('login_reqs')`, `withAuth(headers, st.noAuth, st.user)`)

	// Faixa de usuários por execução.
	sc.Auth.UsersPerRun, sc.Auth.Offset = 1, 1
	wantAll(t, script(t, sc), `"offset":1`, `"usersPerRun":1`, `POOL[(OFFSET + ((exec.vu.idInTest - 1) % SLOTS)) % POOL.length]`)

	sc.Auth = nil
	sc.Journeys[0].Steps = sc.Journeys[0].Steps[:1]
	wantAll(t, script(t, sc), `const AUTH = null;`)
}

// O script vai numa variável de ambiente; grande demais vira erro claro, não falha do k6.
func TestScriptTooBig(t *testing.T) {
	sc := scenario.Scenario{
		Target:    scenario.Target{Container: "c", BaseURL: "http://c"},
		Endpoints: []scenario.Endpoint{{Method: "GET", Path: "/" + strings.Repeat("a", MaxScriptBytes)}},
		Profile:   scenario.Profile{Type: scenario.ProfileRamp, VUs: 1, DurationSeconds: 10},
	}
	if _, err := Script(sc); err == nil || !strings.Contains(err.Error(), "grande demais") {
		t.Fatalf("esperava erro de tamanho: %v", err)
	}
}

// Corpo sem Content-Type vai como JSON (o k6 manda texto sem tipo e o Spring responde 415): login,
// passos das jornadas e endpoints simples passam pelo mesmo ajuste.
func TestScriptJSONContentType(t *testing.T) {
	js, err := Script(scenario.Scenario{
		Target:    scenario.Target{BaseURL: "http://alvo:8080"},
		Mode:      scenario.ModeLoad,
		Endpoints: []scenario.Endpoint{{Method: "POST", Path: "/x", Body: "{}", Weight: 1}},
		Profile:   scenario.Profile{Type: scenario.ProfilePlateau, VUs: 1, DurationSeconds: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(js, "withJSONType(headers,"); n != 3 {
		t.Fatalf("withJSONType deveria estar nas 3 requisições (login, jornada, endpoint): %d", n)
	}
}
