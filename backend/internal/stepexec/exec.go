package stepexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// MaxBody é o máximo lido de cada resposta. SampleBody é o pedaço guardado como prova.
const (
	MaxBody    = 1 << 20
	SampleBody = 1024
)

// Outcome é o resultado de um passo.
type Outcome string

const (
	Passed Outcome = "passed" // respondeu e todas as conferências passaram
	Failed Outcome = "failed" // respondeu e alguma conferência reprovou
	// Unavailable: sem resposta (timeout, conexão recusada) ou 502/503/504, isto é, o alvo não
	// chegou a processar o pedido. Não prova nada sobre a regra conferida.
	Unavailable Outcome = "unavailable"
	// Missing: respondeu e as conferências passaram, mas um valor a guardar não veio, então os
	// passos seguintes não têm o que usar.
	Missing Outcome = "missing"
	// LoginFailed: o login do usuário do passo não funcionou.
	LoginFailed Outcome = "login_failed"
)

// StepResult é a execução de um passo, com a prova: o que foi pedido e o que voltou.
type StepResult struct {
	Step    string  `json:"step"`
	User    string  `json:"user,omitempty"` // usuário do login usado ("" = sem login)
	Method  string  `json:"method"`
	Path    string  `json:"path"` // já com os coringas trocados
	Status  int     `json:"status"`
	Ms      float64 `json:"ms"`
	Error   string  `json:"error,omitempty"`
	Body    string  `json:"body,omitempty"`    // começo da resposta
	Request string  `json:"request,omitempty"` // começo do corpo enviado
	Outcome Outcome `json:"outcome"`
	// FailedAsserts são as conferências reprovadas, descritas em português.
	FailedAsserts []string `json:"failedAsserts,omitempty"`
}

// Executor roda passos contra um alvo. É seguro para uso concorrente: o login de cada usuário
// é feito uma vez e reaproveitado (e refeito depois de um 401).
type Executor struct {
	BaseURL string
	Client  *http.Client
	Auth    *scenario.Auth // nil = sem login

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	mu   sync.Mutex
	vars map[string]string // o que o login guardou (token etc.), com usuario e senha
}

// New cria um executor com timeout por requisição.
func New(baseURL string, auth *scenario.Auth, timeout time.Duration) *Executor {
	return &Executor{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Auth:    auth,
		Client: &http.Client{
			Timeout: timeout,
			// Segue até 10 redirecionamentos (padrão do Go), como o k6.
			Transport: &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second},
		},
		sessions: map[string]*session{},
	}
}

// DefaultUser é o usuário dos passos sem "entrar como": o primeiro da lista do login que
// não é só para "entrar como" (o primeiro usuário virtual), ou o primeiro da lista.
func (e *Executor) DefaultUser() string {
	if e.Auth == nil || len(e.Auth.Users) == 0 {
		return ""
	}
	for _, u := range e.Auth.Users {
		if !u.OnlyAs {
			return u.Username
		}
	}
	return e.Auth.Users[0].Username
}

func (e *Executor) credential(user string) (scenario.Credential, bool) {
	if e.Auth == nil {
		return scenario.Credential{}, false
	}
	for _, c := range e.Auth.Users {
		if c.Username == user {
			return c, true
		}
	}
	return scenario.Credential{}, false
}

func (e *Executor) session(user string) *session {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.sessions[user]
	if !ok {
		s = &session{}
		e.sessions[user] = s
	}
	return s
}

// login devolve as variáveis do login do usuário, fazendo o login se preciso (ou se force).
func (e *Executor) login(ctx context.Context, user string, force bool, c Context) (map[string]string, *StepResult) {
	s := e.session(user)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vars != nil && !force {
		return s.vars, nil
	}
	cred, ok := e.credential(user)
	if !ok {
		return nil, &StepResult{Step: "login", User: user, Outcome: LoginFailed, Error: "usuário fora da lista do login"}
	}
	vars := map[string]string{"usuario": cred.Username, "senha": cred.Password}
	st := e.Auth.Login
	if st.Name == "" {
		st.Name = "login"
	}
	res := e.do(ctx, st, "", nil, vars, c)
	res.User = user
	res.Request = "" // não guarda a senha como prova
	if res.Outcome != Passed {
		if res.Outcome != Unavailable {
			res.Outcome = LoginFailed
		}
		return nil, &res
	}
	s.vars = vars
	return vars, nil
}

// Run executa os passos em ordem com as variáveis vars (alteradas com o que os passos
// guardam). Para no primeiro passo que não passou e devolve os resultados até ali.
func (e *Executor) Run(ctx context.Context, steps []scenario.Step, vars map[string]string, c Context) []StepResult {
	var out []StepResult
	for _, st := range steps {
		r := e.Step(ctx, st, vars, c)
		out = append(out, r)
		if r.Outcome != Passed {
			break
		}
	}
	return out
}

// Step executa um passo: login do usuário (se houver), requisição, conferências e valores guardados.
func (e *Executor) Step(ctx context.Context, st scenario.Step, vars map[string]string, c Context) StepResult {
	user := ""
	if e.Auth != nil && !st.NoAuth {
		user = st.User
		if user == "" {
			user = e.DefaultUser()
		}
	}
	if user == "" {
		return e.do(ctx, st, "", nil, vars, c)
	}
	for attempt := 0; ; attempt++ {
		uv, fail := e.login(ctx, user, attempt > 0, c)
		if fail != nil {
			fail.Step = st.Name + " (login de " + user + ")"
			return *fail
		}
		r := e.do(ctx, st, user, uv, vars, c)
		// Token vencido: refaz o login uma vez, como os usuários virtuais do k6.
		if r.Status == http.StatusUnauthorized && attempt == 0 && !hasHeader(st.Headers, e.Auth.Header) {
			continue
		}
		return r
	}
}

func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// do faz a requisição de um passo. userVars são as do login do usuário (nil = sem login).
func (e *Executor) do(ctx context.Context, st scenario.Step, user string, userVars, vars map[string]string, c Context) StepResult {
	// O passo vê as variáveis do login do seu usuário e, por cima, as da avaliação.
	scope := make(map[string]string, len(userVars)+len(vars))
	for k, v := range userVars {
		scope[k] = v
	}
	for k, v := range vars {
		scope[k] = v
	}
	for _, d := range st.Set {
		v := Render(d.Value, scope, c)
		scope[d.Name], vars[d.Name] = v, v
	}
	method := strings.ToUpper(st.Method)
	path := Render(st.Path, scope, c)
	res := StepResult{Step: st.Name, User: user, Method: method, Path: path}
	var body io.Reader
	var sent string
	if st.Body != "" {
		sent = Render(st.Body, scope, c)
		body = strings.NewReader(sent)
		res.Request = clip(sent, SampleBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.BaseURL+path, body)
	if err != nil {
		res.Outcome, res.Error = Unavailable, err.Error()
		return res
	}
	for k, v := range st.Headers {
		req.Header.Set(k, Render(v, scope, c))
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if userVars != nil && !hasHeader(st.Headers, e.Auth.Header) {
		req.Header.Set(e.Auth.Header, Render(e.Auth.Value, userVars, c))
	}
	start := time.Now()
	resp, err := e.Client.Do(req)
	if err != nil {
		res.Ms = ms(time.Since(start))
		res.Outcome, res.Error = Unavailable, shortError(err)
		return res
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	resp.Body.Close()
	res.Ms = ms(time.Since(start))
	res.Status = resp.StatusCode
	if err != nil {
		res.Outcome, res.Error = Unavailable, "lendo a resposta: "+shortError(err)
		return res
	}
	res.Body = clip(string(data), SampleBody)
	r := &Response{Status: resp.StatusCode, Header: resp.Header, Body: data}
	switch resp.StatusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		// Quem respondeu foi o caminho até o alvo (ou o alvo recusou por estar sem condições):
		// a regra do passo não chegou a ser exercida.
		res.Outcome = Unavailable
		return res
	}
	res.Outcome = Passed
	for _, a := range st.Asserts {
		if !Evaluate(a, r, scope, c) {
			res.Outcome = Failed
			d := a.Describe()
			if a.Name != "" {
				d = a.Name + " (" + d + ")"
			}
			res.FailedAsserts = append(res.FailedAsserts, d)
		}
	}
	if res.Outcome != Passed {
		return res
	}
	for _, x := range st.Extract {
		v, ok := Extract(x, r)
		if !ok {
			res.Outcome = Missing
			res.Error = fmt.Sprintf("a resposta não trouxe %s para guardar em {{%s}}", x.Path, x.Name)
			return res
		}
		vars[x.Name] = v
	}
	return res
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 { // não corta um caractere UTF-8 ao meio
		cut--
	}
	return s[:cut] + "…"
}

func shortError(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelada"
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case strings.Contains(err.Error(), "connection refused"):
		return "conexão recusada"
	case strings.Contains(err.Error(), "no such host"):
		return "host não encontrado"
	case strings.Contains(err.Error(), "connection reset"):
		return "conexão resetada"
	case strings.Contains(err.Error(), "EOF"):
		return "conexão fechada sem resposta"
	}
	return err.Error()
}
