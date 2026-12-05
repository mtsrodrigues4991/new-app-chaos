package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeApp responde como o new-app-chaos: o gate fica "running" nas primeiras consultas e
// termina com a decisão dada.
type fakeApp struct {
	mu       sync.Mutex
	decision string
	got      gateRequest
	auth     string
	polls    int
	aborted  bool
}

func (f *fakeApp) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{}`)) })
	mux.HandleFunc("POST /api/gates", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&f.got)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(gateView{ID: "g1", Status: "queued", Summary: "na fila"})
	})
	mux.HandleFunc("GET /api/gates/g1", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.polls++
		g := gateView{ID: "g1", Status: "running", Summary: "consulta: medindo"}
		if f.polls >= 2 {
			g = gateView{ID: "g1", Status: "done", Decision: f.decision, Summary: f.decision, Markdown: "## Gate: " + f.decision}
		}
		_ = json.NewEncoder(w).Encode(g)
	})
	mux.HandleFunc("POST /api/gates/g1/abort", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.aborted = true
		f.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}

// Num pull request do GitHub Actions, o CLI tira tudo do evento e entra com o token OIDC do job.
func TestGateInsideGitHubActions(t *testing.T) {
	for decision, want := range map[string]int{"approved": 0, "blocked": 1, "error": 2} {
		app := &fakeApp{decision: decision}
		srv := httptest.NewServer(app.handler(t))
		oidc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer req-token" || r.URL.Query().Get("audience") != "new-app-chaos" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Write([]byte(`{"value":"jwt-do-job"}`))
		}))
		dir := t.TempDir()
		ev := filepath.Join(dir, "event.json")
		os.WriteFile(ev, []byte(`{"pull_request":{"number":7,"base":{"sha":"aaa"},"head":{"sha":"bbb"}}}`), 0o644)
		summary := filepath.Join(dir, "summary.md")
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_REPOSITORY", "dono/app")
		t.Setenv("GITHUB_EVENT_PATH", ev)
		t.Setenv("GITHUB_STEP_SUMMARY", summary)
		t.Setenv("GITHUB_SERVER_URL", "https://github.com")
		t.Setenv("GITHUB_RUN_ID", "42")
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", oidc.URL+"/token?x=1")
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req-token")

		var out, errOut bytes.Buffer
		code := runGate([]string{"--url", srv.URL, "--poll", "1ms", "--scenario", "consulta,cadastro"}, &out, &errOut)
		srv.Close()
		oidc.Close()
		if code != want {
			t.Fatalf("%s: saiu %d, esperado %d\n%s\n%s", decision, code, want, out.String(), errOut.String())
		}
		g := app.got
		if g.Repo != "dono/app" || g.PR != 7 || g.Base != "aaa" || g.Head != "bbb" || strings.Join(g.Scenarios, "|") != "consulta|cadastro" ||
			g.RunURL != "https://github.com/dono/app/actions/runs/42" || g.Inconclusive != "block" {
			t.Fatalf("pedido: %+v", g)
		}
		if app.auth != "Bearer jwt-do-job" {
			t.Fatalf("login: %q", app.auth)
		}
		if s, _ := os.ReadFile(summary); !strings.Contains(string(s), "## Gate: "+decision) {
			t.Fatalf("resumo do job: %q", s)
		}
		if decision == "blocked" && !strings.Contains(out.String(), "::error::Gate de release: barrado") {
			t.Fatalf("anotação:\n%s", out.String())
		}
	}
}

func TestOfflineApp(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITHUB_EVENT_PATH", "")
	args := []string{"--url", "http://127.0.0.1:1", "--repo", "dono/app", "--base", "a", "--head", "b"}
	var out, errOut bytes.Buffer
	if code := runGate(args, &out, &errOut); code != 2 {
		t.Fatalf("fora do ar falha por padrão: %d", code)
	}
	out.Reset()
	if code := runGate(append(args, "--if-offline", "skip"), &out, &errOut); code != 0 || !strings.Contains(out.String(), "NÃO rodou") {
		t.Fatalf("com skip passa e avisa: %d %s", code, out.String())
	}
	// Um Ingress sem o app (502) também é "fora do ar".
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer srv.Close()
	args[1] = srv.URL
	if code := runGate(append(args, "--if-offline", "skip"), &out, &errOut); code != 0 {
		t.Fatalf("502: %d", code)
	}
}

func TestMissingParameters(t *testing.T) {
	t.Setenv("GITHUB_EVENT_PATH", "")
	t.Setenv("GITHUB_REPOSITORY", "")
	var out, errOut bytes.Buffer
	if code := runGate([]string{"--url", "http://x"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "faltam") {
		t.Fatalf("%d %s", code, errOut.String())
	}
}

// O token OIDC do GitHub vale poucos minutos e o gate leva mais: quando o app recusa o token
// (expirado), o CLI busca outro e repete o pedido, em vez de consultar com 401 até o fim do job.
func TestGateRenewsExpiredToken(t *testing.T) {
	var mu sync.Mutex
	issued, polls := 0, 0
	oidc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		issued++
		n := issued
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"value": "jwt-" + string(rune('0'+n))})
	}))
	defer oidc.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{}`)) })
	mux.HandleFunc("POST /api/gates", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(gateView{ID: "g1", Status: "queued"})
	})
	mux.HandleFunc("GET /api/gates/g1", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer jwt-1" { // o primeiro token "expirou"
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"token do CI recusado: expirado"}`))
			return
		}
		mu.Lock()
		polls++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(gateView{ID: "g1", Status: "done", Decision: "approved"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dir := t.TempDir()
	ev := filepath.Join(dir, "event.json")
	os.WriteFile(ev, []byte(`{"pull_request":{"number":7,"base":{"sha":"aaa"},"head":{"sha":"bbb"}}}`), 0o644)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_REPOSITORY", "dono/app")
	t.Setenv("GITHUB_EVENT_PATH", ev)
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(dir, "summary.md"))
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", oidc.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req-token")
	var out, errOut bytes.Buffer
	if code := runGate([]string{"--url", srv.URL, "--poll", "1ms"}, &out, &errOut); code != 0 {
		t.Fatalf("saiu %d\n%s\n%s", code, out.String(), errOut.String())
	}
	if issued != 2 || polls != 1 || strings.Contains(out.String()+errOut.String(), "expirado") {
		t.Fatalf("deveria renovar o token uma vez e seguir: %d tokens, %d consultas\n%s%s", issued, polls, out.String(), errOut.String())
	}
}
