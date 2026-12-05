// Comando nac: o new-app-chaos na linha de comando. Por enquanto, só o gate de release:
//
//	nac gate --url https://app [--repo dono/repo --base SHA --head SHA --pr N] [--scenario X]...
//
// Dentro de um job do GitHub Actions de um pull request, repo, base, head e PR saem do evento e o
// login é o token OIDC do job (permissão id-token: write): nenhum segredo. Fora dele, o login é
// NAC_USER e NAC_PASSWORD (ou nenhum, com o login do app desligado).
//
// Sai com 0 (aprovado), 1 (barrado) ou 2 (sem decisão: build, cluster, abortado, app fora do ar).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	exitApproved = 0
	exitBlocked  = 1
	exitNoResult = 2
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "gate" {
		fmt.Fprintln(os.Stderr, "uso: nac gate --url https://app [opções]   (nac gate -h para as opções)")
		os.Exit(exitNoResult)
	}
	os.Exit(runGate(os.Args[2:], os.Stdout, os.Stderr))
}

type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' }) {
		if p = strings.TrimSpace(p); p != "" {
			*l = append(*l, p)
		}
	}
	return nil
}

type options struct {
	url, repo, base, head, inconclusive, ifOffline, audience string
	pr                                                       int
	scenarios                                                listFlag
	timeout, poll                                            time.Duration
}

// gateRequest e gateView espelham a API (/api/gates): o CLI não importa o backend, para compilar
// sozinho e rápido no CI.
type gateRequest struct {
	Repo         string   `json:"repo"`
	PR           int      `json:"pr,omitempty"`
	Base         string   `json:"base"`
	Head         string   `json:"head"`
	Scenarios    []string `json:"scenarios,omitempty"`
	Inconclusive string   `json:"inconclusive,omitempty"`
	RunURL       string   `json:"runUrl,omitempty"`
}

type gateView struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Decision string `json:"decision"`
	Summary  string `json:"summary"`
	Error    string `json:"error"`
	Markdown string `json:"markdown"`
}

func runGate(args []string, stdout, stderr io.Writer) int {
	var o options
	fs := flag.NewFlagSet("nac gate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.url, "url", os.Getenv("NAC_URL"), "endereço do new-app-chaos (ou NAC_URL)")
	fs.StringVar(&o.repo, "repo", "", "repositório da aplicação, dono/repo (padrão: o do job do GitHub Actions)")
	fs.StringVar(&o.base, "base", "", "commit de referência, A (padrão: a base do PR)")
	fs.StringVar(&o.head, "head", "", "commit candidato, B (padrão: o head do PR)")
	fs.IntVar(&o.pr, "pr", 0, "número do PR, para o resultado ser comentado nele (padrão: o do evento)")
	fs.Var(&o.scenarios, "scenario", "cenário (id ou nome); repita ou separe por vírgula. Vazio = os marcados para o gate no app")
	fs.StringVar(&o.inconclusive, "inconclusive", "block", `o que fazer com um resultado inconclusivo: "block" ou "pass"`)
	fs.StringVar(&o.ifOffline, "if-offline", "fail", `app fora do ar: "fail" (sai 2) ou "skip" (avisa e sai 0)`)
	fs.StringVar(&o.audience, "audience", "new-app-chaos", "audiência do token OIDC do GitHub Actions (GATE_OIDC_AUDIENCE no app)")
	fs.DurationVar(&o.timeout, "timeout", 150*time.Minute, "tempo máximo de espera pela decisão")
	fs.DurationVar(&o.poll, "poll", 15*time.Second, "intervalo das consultas")
	if err := fs.Parse(args); err != nil {
		return exitNoResult
	}
	if err := fillFromActions(&o); err != nil {
		fmt.Fprintln(stderr, "erro:", err)
		return exitNoResult
	}
	if o.url == "" || o.repo == "" || o.base == "" || o.head == "" {
		fmt.Fprintln(stderr, "erro: faltam --url, --repo, --base ou --head (fora de um pull request do GitHub Actions, informe todos)")
		return exitNoResult
	}
	if o.ifOffline != "fail" && o.ifOffline != "skip" {
		fmt.Fprintln(stderr, `erro: --if-offline deve ser "fail" ou "skip"`)
		return exitNoResult
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c, err := newClient(ctx, o)
	if err != nil {
		var off offlineError
		if errors.As(err, &off) {
			return offline(o, off, stdout, stderr)
		}
		fmt.Fprintln(stderr, "erro:", err)
		return exitNoResult
	}

	req := gateRequest{Repo: o.repo, PR: o.pr, Base: o.base, Head: o.head, Scenarios: o.scenarios, Inconclusive: o.inconclusive, RunURL: actionsRunURL()}
	var g gateView
	if err := c.do(ctx, http.MethodPost, "/api/gates", req, &g); err != nil {
		var off offlineError
		if errors.As(err, &off) {
			return offline(o, off, stdout, stderr)
		}
		fmt.Fprintln(stderr, "erro: o app recusou o gate:", err)
		return exitNoResult
	}
	fmt.Fprintf(stdout, "Gate %s: %s · base %s · head %s\nAcompanhe em %s/#/gates/%s\n", g.ID, o.repo, short(o.base), short(o.head), strings.TrimRight(o.url, "/"), g.ID)

	deadline := time.Now().Add(o.timeout)
	last := ""
	for g.Status != "done" {
		select {
		case <-ctx.Done():
			// Job cancelado (novo push no PR, por exemplo): o gate não fica ocupando o cluster.
			bg, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := c.do(bg, http.MethodPost, "/api/gates/"+g.ID+"/abort", nil, nil)
			cancel()
			fmt.Fprintf(stderr, "interrompido: gate abortado (%v)\n", errOrOK(err))
			return exitNoResult
		case <-time.After(o.poll):
		}
		if time.Now().After(deadline) {
			_ = c.do(context.Background(), http.MethodPost, "/api/gates/"+g.ID+"/abort", nil, nil)
			fmt.Fprintf(stderr, "erro: sem decisão em %s; gate abortado\n", o.timeout)
			return exitNoResult
		}
		var got gateView
		if err := c.do(ctx, http.MethodGet, "/api/gates/"+g.ID, nil, &got); err != nil {
			if ctx.Err() == nil {
				fmt.Fprintln(stderr, "aviso: consultando o gate:", err)
			}
			continue
		}
		g = got
		if g.Summary != last {
			fmt.Fprintf(stdout, "[%s] %s\n", time.Now().Format("15:04:05"), g.Summary)
			last = g.Summary
		}
	}

	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, g.Markdown)
	writeStepSummary(g.Markdown)
	switch g.Decision {
	case "approved":
		return exitApproved
	case "blocked":
		annotate(stdout, "error", "Gate de release: barrado. "+g.Summary)
		return exitBlocked
	}
	annotate(stdout, "error", "Gate de release sem decisão: "+g.Error)
	return exitNoResult
}

func errOrOK(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

func short(ref string) string {
	if len(ref) == 40 {
		return ref[:12]
	}
	return ref
}

// offline trata o app fora do ar (o cluster da demo fica desligado fora dos testes).
func offline(o options, err offlineError, stdout, stderr io.Writer) int {
	msg := fmt.Sprintf("o new-app-chaos em %s não respondeu (%v)", o.url, err.err)
	if o.ifOffline == "skip" {
		annotate(stdout, "warning", "Gate de release NÃO rodou: "+msg+". O PR não foi medido.")
		writeStepSummary("## Gate de release do new-app-chaos: ⏭️ **Não rodou**\n\n" + msg + ".\n\nCom `if-offline: skip`, o job passa, mas **o PR não foi medido**.\n")
		return exitApproved
	}
	fmt.Fprintln(stderr, "erro:", msg)
	return exitNoResult
}

// annotate escreve uma anotação do GitHub Actions (aparece no resumo do PR); fora dele, só a linha.
func annotate(w io.Writer, level, msg string) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		fmt.Fprintf(w, "::%s::%s\n", level, strings.ReplaceAll(msg, "\n", " "))
		return
	}
	fmt.Fprintf(w, "%s: %s\n", map[string]string{"error": "erro", "warning": "aviso"}[level], msg)
}

func writeStepSummary(md string) {
	p := os.Getenv("GITHUB_STEP_SUMMARY")
	if p == "" || md == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(md + "\n")
}

func actionsRunURL() string {
	s, r, id := os.Getenv("GITHUB_SERVER_URL"), os.Getenv("GITHUB_REPOSITORY"), os.Getenv("GITHUB_RUN_ID")
	if s == "" || r == "" || id == "" {
		return ""
	}
	return fmt.Sprintf("%s/%s/actions/runs/%s", s, r, id)
}

// fillFromActions completa o que faltar com o evento do GitHub Actions (pull_request).
func fillFromActions(o *options) error {
	if o.repo == "" {
		o.repo = os.Getenv("GITHUB_REPOSITORY")
	}
	p := os.Getenv("GITHUB_EVENT_PATH")
	if p == "" || (o.base != "" && o.head != "" && o.pr != 0) {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil // sem evento: os parâmetros vêm da linha de comando
	}
	var ev struct {
		PullRequest *struct {
			Number int `json:"number"`
			Base   struct {
				SHA string `json:"sha"`
			} `json:"base"`
			Head struct {
				SHA string `json:"sha"`
			} `json:"head"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(b, &ev); err != nil {
		return fmt.Errorf("lendo o evento do GitHub Actions: %w", err)
	}
	if pr := ev.PullRequest; pr != nil {
		if o.base == "" {
			o.base = pr.Base.SHA
		}
		if o.head == "" {
			o.head = pr.Head.SHA
		}
		if o.pr == 0 {
			o.pr = pr.Number
		}
	}
	return nil
}

// offlineError é o app que não respondeu (rede, DNS, 502/503/504 do Ingress).
type offlineError struct{ err error }

func (e offlineError) Error() string { return e.err.Error() }

type client struct {
	base   string
	http   *http.Client
	bearer string
	// token busca um token OIDC novo (nil fora do GitHub Actions). O do GitHub vale poucos
	// minutos e o gate leva bem mais: sem renovar, a consulta passa a levar 401 "expirado".
	token    func(context.Context) (string, error)
	bearerAt time.Time
}

// tokenMaxAge é a idade a partir da qual o token OIDC é renovado antes de cada pedido.
const tokenMaxAge = 2 * time.Minute

// refresh busca um token OIDC novo.
func (c *client) refresh(ctx context.Context) error {
	tok, err := c.token(ctx)
	if err != nil {
		return err
	}
	c.bearer, c.bearerAt = tok, time.Now()
	return nil
}

// newClient confere que o app responde e faz o login: token OIDC do job do GitHub Actions,
// senão NAC_USER/NAC_PASSWORD, senão nenhum (login desligado).
func newClient(ctx context.Context, o options) (*client, error) {
	jar, _ := cookiejar.New(nil)
	c := &client{base: strings.TrimRight(o.url, "/"), http: &http.Client{Timeout: 30 * time.Second, Jar: jar}}
	if err := c.do(ctx, http.MethodGet, "/api/health", nil, nil); err != nil {
		var off offlineError
		if errors.As(err, &off) {
			return nil, err
		}
	}
	if u, t := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"), os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN"); u != "" && t != "" {
		c.token = func(ctx context.Context) (string, error) { return actionsToken(ctx, c.http, u, t, o.audience) }
		if err := c.refresh(ctx); err != nil {
			return nil, fmt.Errorf("token OIDC do GitHub Actions (o job precisa de \"permissions: id-token: write\"): %w", err)
		}
		return c, nil
	}
	if user := os.Getenv("NAC_USER"); user != "" {
		body := map[string]string{"username": user, "password": os.Getenv("NAC_PASSWORD")}
		if err := c.do(ctx, http.MethodPost, "/api/auth/login", body, nil); err != nil {
			return nil, fmt.Errorf("login como %s: %w", user, err)
		}
	}
	return c, nil
}

func actionsToken(ctx context.Context, hc *http.Client, reqURL, reqToken, audience string) (string, error) {
	u, err := url.Parse(reqURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("audience", audience)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+reqToken)
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Value == "" {
		return "", errors.New("resposta sem token")
	}
	return out.Value, nil
}

func (c *client) do(ctx context.Context, method, path string, body, out any) error {
	if c.token != nil && time.Since(c.bearerAt) > tokenMaxAge {
		if err := c.refresh(ctx); err != nil {
			return fmt.Errorf("renovando o token OIDC: %w", err)
		}
	}
	err := c.send(ctx, method, path, body, out)
	var st statusError
	if c.token != nil && errors.As(err, &st) && st.code == http.StatusUnauthorized {
		// Token recusado (expirou antes da hora, relógio adiantado): um token novo e mais uma vez.
		if rerr := c.refresh(ctx); rerr == nil {
			err = c.send(ctx, method, path, body, out)
		}
	}
	return err
}

// statusError é uma resposta HTTP de erro do app.
type statusError struct {
	code int
	msg  string
}

func (e statusError) Error() string {
	if e.msg != "" {
		return fmt.Sprintf("HTTP %d: %s", e.code, e.msg)
	}
	return fmt.Sprintf("HTTP %d", e.code)
}

func (c *client) send(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return offlineError{err}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable && !isJSON(data) || resp.StatusCode == http.StatusGatewayTimeout:
		return offlineError{fmt.Errorf("HTTP %d", resp.StatusCode)}
	case resp.StatusCode >= 300:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		return statusError{code: resp.StatusCode, msg: e.Error}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func isJSON(b []byte) bool {
	return json.Valid(bytes.TrimSpace(b)) && len(bytes.TrimSpace(b)) > 0
}
