package scenario

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Journey é uma "receita" de usuário virtual: passos em sequência, em que um passo pode usar
// o que um passo anterior guardou da resposta (ex.: o id criado no POST, usado no GET).
// Com jornadas no cenário, cada iteração do k6 sorteia uma jornada pelo peso e executa os
// passos dela, em ordem, com variáveis próprias.
type Journey struct {
	Name   string `json:"name"`
	Weight int    `json:"weight"` // peso relativo entre as jornadas
	Steps  []Step `json:"steps"`
}

// Step é uma requisição de uma jornada.
//
// Textos aceitam "coringas" entre chaves duplas: {{nome}} é uma variável da jornada (definida
// em Set ou guardada em Extract por um passo anterior), {{$celular}} é um gerador (ver
// Generators) e {{nome|mascara}} aplica um filtro (ver Filters).
type Step struct {
	Name    string            `json:"name"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Body    string            `json:"body,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// User faz o passo "entrar como" outro usuário de Auth.Users (pelo nome): o cabeçalho de
	// login usa o que o login desse usuário guardou, e não o do usuário virtual. Serve para
	// testar acesso a recurso de outra pessoa (BOLA). Vazio = o usuário do usuário virtual.
	User string `json:"user,omitempty"`
	// NoAuth faz o passo ir sem o cabeçalho do login dos usuários virtuais (ex.: testar 401).
	NoAuth bool `json:"noAuth,omitempty"`
	// Once faz o passo rodar só na primeira iteração de cada usuário virtual (ex.: login); o
	// que ele guarda vale para as iterações seguintes do mesmo usuário virtual.
	Once bool `json:"once,omitempty"`
	// Set define variáveis antes da requisição, em ordem (ex.: celular = {{$celular}}).
	Set []VarDef `json:"set,omitempty"`
	// Extract guarda partes da resposta em variáveis para os passos seguintes.
	Extract []Extract `json:"extract,omitempty"`
	// Asserts são as conferências da resposta. Com uma conferência de status, ela substitui o
	// critério padrão (2xx/3xx = sucesso): um passo que espera 422 passa com 422.
	Asserts []Assertion `json:"asserts,omitempty"`
}

// VarDef define uma variável a partir de um texto com coringas.
type VarDef struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ExtractSource é de onde sai o valor guardado.
type ExtractSource string

const (
	FromJSON   ExtractSource = "json"   // campo do corpo JSON (Path: id, dados.id, itens[0].id)
	FromHeader ExtractSource = "header" // cabeçalho da resposta (Path: Location)
)

// Extract guarda um valor da resposta. Se o valor não vier, a jornada para ali (os passos
// seguintes dependeriam dele) e isso conta como conferência reprovada.
type Extract struct {
	Name string        `json:"name"`
	From ExtractSource `json:"from"`
	Path string        `json:"path"`
}

// AssertSource é a parte da resposta conferida.
type AssertSource string

const (
	AssertStatus AssertSource = "status" // código HTTP
	AssertJSON   AssertSource = "json"   // campo do corpo JSON; [*] confere todos os itens de uma lista
	AssertBody   AssertSource = "body"   // corpo como texto
	AssertHeader AssertSource = "header" // cabeçalho (Path = nome)
)

// AssertOp é a comparação.
type AssertOp string

const (
	OpEquals   AssertOp = "equals"    // igual a Value (status: lista "200,201" ou classe "2xx")
	OpContains AssertOp = "contains"  // texto contém Value (ou lista contém o item)
	OpMatches  AssertOp = "matches"   // casa a expressão regular Value
	OpNotEmpty AssertOp = "not_empty" // existe e não é vazio
	OpEmpty    AssertOp = "empty"     // ausente, nulo ou vazio
	OpExists   AssertOp = "exists"    // o campo existe (mesmo vazio)
	// OpNotEquals é a negação de OpEquals (status: "nunca 2xx"; [*]: nenhum item igual).
	OpNotEquals AssertOp = "not_equals"
	// OpCountMax confere que há no máximo Value itens: numa lista ([*]) ou num campo que é lista.
	OpCountMax AssertOp = "count_max"
	// OpUnique confere que não há valores repetidos (ex.: [*].valorChave).
	OpUnique AssertOp = "unique"
)

// Assertion é uma conferência da resposta.
type Assertion struct {
	Name   string       `json:"name"`
	Source AssertSource `json:"source"`
	Path   string       `json:"path,omitempty"`
	Op     AssertOp     `json:"op"`
	Value  string       `json:"value,omitempty"`
}

// Generators são os coringas {{$nome}} que geram um valor novo a cada uso.
var Generators = map[string]string{
	"celular":   "celular brasileiro canônico (+5511 9XXXXXXXX)",
	"cpf":       "CPF com dígitos verificadores válidos (só números)",
	"cnpj":      "CNPJ com dígitos verificadores válidos (só números)",
	"email":     "e-mail único",
	"uuid":      "UUID v4",
	"randomInt": "inteiro aleatório",
	"digits":    "N dígitos aleatórios ({{$digits:8}})",
	"timestamp": "milissegundos desde 1970",
	"sufixo":    "texto curto e único (base 36)",
	"vu":        "número do usuário virtual",
	"iter":      "número da iteração do usuário virtual",
}

// Filters são os filtros {{var|filtro}}.
var Filters = map[string]string{
	"mascara":   "formata CPF, CNPJ ou celular com pontuação",
	"maiusculo": "converte para maiúsculas",
	"minusculo": "converte para minúsculas",
	"url":       "codifica para usar na URL",
}

// MaxJourneySteps limita os passos de todas as jornadas somados.
const MaxJourneySteps = 200

var (
	placeholderRe = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)
	varNameRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	jsonPathRe    = regexp.MustCompile(`^(\[\*\]|\[\d+\]|[A-Za-z_$][A-Za-z0-9_$-]*)(\.[A-Za-z_$][A-Za-z0-9_$-]*|\[\*\]|\[\d+\])*$`)
	statusItemRe  = regexp.MustCompile(`^([1-5]xx|[1-5]\d\d)$`)
)

// Placeholders devolve os coringas de um texto, sem as chaves (ex.: "id", "$celular", "cnpj|mascara").
func Placeholders(s string) []string {
	var out []string
	for _, m := range placeholderRe.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// placeholderVar devolve a variável de um coringa ("" para gerador) e um erro de sintaxe.
func placeholderVar(p string) (string, error) {
	name, filters, _ := strings.Cut(p, "|")
	name = strings.TrimSpace(name)
	if filters != "" {
		for _, f := range strings.Split(filters, "|") {
			if _, ok := Filters[strings.TrimSpace(f)]; !ok {
				return "", fmt.Errorf("filtro desconhecido %q em {{%s}}", strings.TrimSpace(f), p)
			}
		}
	}
	if strings.HasPrefix(name, "$") {
		g, arg, hasArg := strings.Cut(name[1:], ":")
		if _, ok := Generators[g]; !ok {
			return "", fmt.Errorf("gerador desconhecido {{%s}}", name)
		}
		if g == "digits" {
			n, err := strconv.Atoi(arg)
			if !hasArg || err != nil || n < 1 || n > 30 {
				return "", fmt.Errorf("{{$digits:N}} pede N entre 1 e 30")
			}
		}
		return "", nil
	}
	if !varNameRe.MatchString(name) {
		return "", fmt.Errorf("nome de variável inválido em {{%s}}", p)
	}
	return name, nil
}

// UsesJourneys diz se a carga do cenário é por jornadas (e não pela lista simples de endpoints).
func (s Scenario) UsesJourneys() bool { return len(s.Journeys) > 0 }

// MeasuredRequest é uma requisição com números próprios no resumo: um endpoint, ou um passo
// de jornada (na ordem das jornadas e dos passos).
type MeasuredRequest struct {
	Method  string
	Path    string
	Journey string // vazio na lista simples de endpoints
	Step    string
}

// Requests devolve as requisições do cenário na ordem em que ganham números próprios.
func (s Scenario) Requests() []MeasuredRequest {
	var out []MeasuredRequest
	if s.UsesJourneys() {
		for _, j := range s.Journeys {
			for _, st := range j.Steps {
				out = append(out, MeasuredRequest{Method: strings.ToUpper(st.Method), Path: st.Path, Journey: j.Name, Step: st.Name})
			}
		}
		return out
	}
	for _, e := range s.Endpoints {
		out = append(out, MeasuredRequest{Method: strings.ToUpper(e.Method), Path: e.Path})
	}
	return out
}

// Assertions devolve as conferências de todas as jornadas, na ordem (jornada, passo, conferência).
func (s Scenario) Assertions() []AssertionRef {
	var out []AssertionRef
	step := 0
	for _, j := range s.Journeys {
		for _, st := range j.Steps {
			for _, a := range st.Asserts {
				out = append(out, AssertionRef{Request: step, Assertion: a})
			}
			step++
		}
	}
	return out
}

// AssertionRef é uma conferência e o índice da requisição (ver Requests) a que pertence.
type AssertionRef struct {
	Request int
	Assertion
}

func validMethod(m string) bool {
	switch strings.ToUpper(m) {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		return true
	}
	return false
}

// validateJourneys confere as jornadas: estrutura, coringas e se cada variável usada foi
// definida antes (num Set do próprio passo ou de um anterior, guardada por um passo anterior
// ou pelo login dos usuários virtuais).
func validateJourneys(js []Journey, auth *Auth) []string {
	var errs []string
	total := 0
	for ji, j := range js {
		jn := fmt.Sprintf("jornada %d", ji+1)
		if strings.TrimSpace(j.Name) != "" {
			jn = fmt.Sprintf("jornada %q", j.Name)
		}
		if j.Weight < 1 {
			errs = append(errs, jn+": peso deve ser pelo menos 1")
		}
		if len(j.Steps) == 0 {
			errs = append(errs, jn+": adicione pelo menos um passo")
		}
		total += len(j.Steps)
		var defined map[string]bool
		if auth != nil {
			defined = auth.vars()
		}
		errs = append(errs, validateSteps(jn, j.Steps, defined)...)
		errs = append(errs, validateUsers(jn, j.Steps, auth)...)
	}
	if total > MaxJourneySteps {
		errs = append(errs, fmt.Sprintf("as jornadas somam %d passos; o limite é %d", total, MaxJourneySteps))
	}
	return errs
}

// validateSteps confere uma sequência de passos; defined são as variáveis já disponíveis.
func validateSteps(jn string, steps []Step, initial map[string]bool) []string {
	var errs []string
	defined := map[string]bool{}
	for k, v := range initial {
		defined[k] = v
	}
	onceDone := true // passos "só na primeira iteração" precisam vir antes dos demais
	for si, st := range steps {
		sn := fmt.Sprintf("%s, passo %d", jn, si+1)
		if strings.TrimSpace(st.Name) != "" {
			sn = fmt.Sprintf("%s, passo %q", jn, st.Name)
		}
		if st.Once && !onceDone {
			errs = append(errs, sn+": passos \"só na primeira iteração\" vêm antes dos demais")
		}
		if !st.Once {
			onceDone = false
		}
		if !validMethod(st.Method) {
			errs = append(errs, fmt.Sprintf("%s: método inválido %q", sn, st.Method))
		}
		if !strings.HasPrefix(st.Path, "/") {
			errs = append(errs, sn+": caminho deve começar com /")
		}
		use := func(where, text string) {
			for _, p := range Placeholders(text) {
				name, err := placeholderVar(p)
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s (%s): %v", sn, where, err))
					continue
				}
				if name != "" && !defined[name] {
					errs = append(errs, fmt.Sprintf("%s (%s): a variável {{%s}} não foi definida antes", sn, where, name))
				}
			}
		}
		for _, v := range st.Set {
			if !varNameRe.MatchString(v.Name) {
				errs = append(errs, fmt.Sprintf("%s: nome de variável inválido %q", sn, v.Name))
				continue
			}
			use("variável "+v.Name, v.Value)
			defined[v.Name] = true
		}
		use("caminho", st.Path)
		use("corpo", st.Body)
		for k, v := range st.Headers {
			use("cabeçalho "+k, v)
		}
		for ai, a := range st.Asserts {
			an := fmt.Sprintf("%s, conferência %d", sn, ai+1)
			errs = append(errs, validateAssertion(an, a)...)
			use(fmt.Sprintf("conferência %d", ai+1), a.Value)
		}
		for _, e := range st.Extract {
			if !varNameRe.MatchString(e.Name) {
				errs = append(errs, fmt.Sprintf("%s: nome de variável inválido %q", sn, e.Name))
				continue
			}
			switch e.From {
			case FromJSON:
				if !jsonPathRe.MatchString(e.Path) {
					errs = append(errs, fmt.Sprintf("%s: caminho JSON inválido %q para guardar %s", sn, e.Path, e.Name))
				}
			case FromHeader:
				if strings.TrimSpace(e.Path) == "" {
					errs = append(errs, fmt.Sprintf("%s: informe o cabeçalho para guardar %s", sn, e.Name))
				}
			default:
				errs = append(errs, fmt.Sprintf("%s: origem desconhecida %q para guardar %s", sn, e.From, e.Name))
			}
			defined[e.Name] = true
		}
	}
	return errs
}

// validateUsers confere o "entrar como" dos passos: só com login e com um usuário da lista.
func validateUsers(jn string, steps []Step, auth *Auth) []string {
	var errs []string
	for si, st := range steps {
		if st.User == "" {
			continue
		}
		sn := fmt.Sprintf("%s, passo %d", jn, si+1)
		switch {
		case auth == nil:
			errs = append(errs, sn+": \"entrar como\" pede o login dos usuários virtuais")
		case st.NoAuth:
			errs = append(errs, sn+": \"entrar como\" e \"sem login\" não combinam")
		case !auth.HasUser(st.User):
			errs = append(errs, fmt.Sprintf("%s: o usuário %q não está na lista do login", sn, st.User))
		}
	}
	return errs
}

// HasUser diz se o usuário está na lista do login.
func (a *Auth) HasUser(name string) bool {
	for _, u := range a.Users {
		if u.Username == name {
			return true
		}
	}
	return false
}

func validateAssertion(name string, a Assertion) []string {
	var errs []string
	switch a.Source {
	case AssertStatus:
		if a.Op != OpEquals && a.Op != OpNotEquals {
			return []string{name + ": status só aceita \"igual a\" ou \"diferente de\""}
		}
		for _, it := range strings.Split(a.Value, ",") {
			if !statusItemRe.MatchString(strings.TrimSpace(it)) {
				return []string{fmt.Sprintf("%s: status esperado inválido %q (ex.: 200, 200,201 ou 2xx)", name, a.Value)}
			}
		}
		return nil
	case AssertJSON:
		if !jsonPathRe.MatchString(a.Path) {
			errs = append(errs, fmt.Sprintf("%s: caminho JSON inválido %q (ex.: id, dados.nome, itens[0].id, [*].tipo)", name, a.Path))
		}
	case AssertHeader:
		if strings.TrimSpace(a.Path) == "" {
			errs = append(errs, name+": informe o cabeçalho")
		}
	case AssertBody:
	default:
		return []string{fmt.Sprintf("%s: origem desconhecida %q", name, a.Source)}
	}
	switch a.Op {
	case OpEquals, OpNotEquals, OpContains:
	case OpCountMax:
		if n, err := strconv.Atoi(strings.TrimSpace(a.Value)); err != nil || n < 0 {
			errs = append(errs, fmt.Sprintf("%s: \"no máximo\" pede um número inteiro (ex.: 5)", name))
		}
		if a.Source != AssertJSON {
			errs = append(errs, name+": \"no máximo\" vale só para json (uma lista, ex.: [*])")
		}
	case OpUnique:
		if a.Source != AssertJSON {
			errs = append(errs, name+": \"sem repetidos\" vale só para json (ex.: [*].valorChave)")
		}
	case OpMatches:
		if _, err := regexp.Compile(a.Value); err != nil {
			errs = append(errs, fmt.Sprintf("%s: expressão regular inválida: %v", name, err))
		}
	case OpNotEmpty, OpEmpty, OpExists:
	default:
		errs = append(errs, fmt.Sprintf("%s: comparação desconhecida %q", name, a.Op))
	}
	return errs
}

// Describe descreve a conferência em português (ex.: "json valorChave igual a {{celular}}").
func (a Assertion) Describe() string {
	what := map[AssertSource]string{AssertStatus: "status", AssertJSON: "json " + a.Path, AssertBody: "corpo", AssertHeader: "cabeçalho " + a.Path}[a.Source]
	switch a.Op {
	case OpEquals:
		return fmt.Sprintf("%s igual a %s", what, quoteIfNeeded(a.Value))
	case OpNotEquals:
		return fmt.Sprintf("%s diferente de %s", what, quoteIfNeeded(a.Value))
	case OpCountMax:
		return fmt.Sprintf("%s com no máximo %s itens", what, a.Value)
	case OpUnique:
		return what + " sem repetidos"
	case OpContains:
		return fmt.Sprintf("%s contém %s", what, quoteIfNeeded(a.Value))
	case OpMatches:
		return fmt.Sprintf("%s casa /%s/", what, a.Value)
	case OpNotEmpty:
		return what + " não vazio"
	case OpEmpty:
		return what + " vazio"
	case OpExists:
		return what + " existe"
	}
	return what
}

func quoteIfNeeded(v string) string {
	if v == "" || strings.ContainsAny(v, " \t") {
		return strconv.Quote(v)
	}
	return v
}

// Auth é o login dos usuários virtuais: cada usuário virtual pega uma das credenciais (o VU n
// usa a credencial (n-1) mod total), faz o login na primeira iteração e manda o cabeçalho em
// todas as requisições. Se uma resposta vier 401, o próximo passo faz o login de novo.
//
// No login e em qualquer passo, {{usuario}} e {{senha}} são os da credencial do usuário virtual,
// e o que o login guarda (ex.: {{token}}, {{conta}}) vale para todos os passos.
type Auth struct {
	Users []Credential `json:"users"`
	// Login é a requisição de login (método, caminho, corpo, extrações e conferências).
	Login Step `json:"login"`
	// Header e Value são o cabeçalho mandado em cada requisição (ex.: Authorization e
	// "Bearer {{token}}").
	Header string `json:"header"`
	Value  string `json:"value"`
	// UsersPerRun > 0: cada execução usa a próxima faixa de N usuários da lista (os usuários
	// virtuais se repartem entre eles), em vez de sempre os mesmos. Serve para alvo com estado que
	// se esgota (ex.: limite de chaves por conta): toda execução começa com contas novas. 0 = todos.
	UsersPerRun int `json:"usersPerRun,omitempty"`
	// Offset é onde começa a faixa desta execução; o app preenche ao disparar (fica no registro).
	Offset int `json:"offset,omitempty"`
	// UsersTotal só aparece na cópia sem senhas (Redacted), que leva só as primeiras credenciais.
	UsersTotal int `json:"usersTotal,omitempty"`
}

// Credential é um usuário do alvo. OnlyAs: só para o "entrar como" dos passos (ex.: a vítima de
// um teste de BOLA); não vira usuário virtual.
type Credential struct {
	Username string `json:"username"`
	Password string `json:"password"`
	OnlyAs   bool   `json:"onlyAs,omitempty"`
}

// Pool conta os usuários que viram usuário virtual (os que não são só para "entrar como").
func (a *Auth) Pool() int {
	n := 0
	for _, u := range a.Users {
		if !u.OnlyAs {
			n++
		}
	}
	return n
}

// ForRun devolve a cópia do login para a n-ésima execução do cenário (contada de 0): com
// UsersPerRun, a faixa anda N usuários por execução e dá a volta no fim da lista.
func (a *Auth) ForRun(n int) *Auth {
	if a == nil || a.UsersPerRun <= 0 {
		return a
	}
	c := *a
	if pool := a.Pool(); pool > 0 {
		c.Offset = (n * a.UsersPerRun) % pool
	}
	return &c
}

// MaxAuthUsers limita as credenciais de um cenário (o script do k6 leva todas e tem limite de
// tamanho; 2000 credenciais curtas ocupam uns 90 KiB).
const MaxAuthUsers = 2000

// authVars são as variáveis que o login define para os passos.
func (a *Auth) vars() map[string]bool {
	out := map[string]bool{"usuario": true, "senha": true}
	if a == nil {
		return out
	}
	for _, v := range a.Login.Set {
		out[v.Name] = true
	}
	for _, e := range a.Login.Extract {
		out[e.Name] = true
	}
	return out
}

func validateAuth(a *Auth) []string {
	var errs []string
	pool := 0
	for _, u := range a.Users {
		if !u.OnlyAs {
			pool++
		}
	}
	if pool == 0 {
		errs = append(errs, "login: informe pelo menos um usuário para os usuários virtuais")
	}
	if len(a.Users) > MaxAuthUsers {
		errs = append(errs, fmt.Sprintf("login: no máximo %d usuários", MaxAuthUsers))
	}
	if a.UsersPerRun < 0 || (pool > 0 && a.UsersPerRun > pool) {
		errs = append(errs, fmt.Sprintf("login: usuários por execução deve ficar entre 0 (todos) e %d", pool))
	}
	seen := map[string]bool{}
	for i, u := range a.Users {
		if strings.TrimSpace(u.Username) == "" {
			errs = append(errs, fmt.Sprintf("login: o usuário %d está sem nome", i+1))
			break
		}
		if seen[u.Username] {
			errs = append(errs, fmt.Sprintf("login: o usuário %q aparece duas vezes", u.Username))
			break
		}
		seen[u.Username] = true
	}
	if strings.TrimSpace(a.Header) == "" || strings.ContainsAny(a.Header, " :\t\n") {
		errs = append(errs, "login: informe o nome do cabeçalho (ex.: Authorization)")
	}
	if len(a.Login.Extract) == 0 {
		errs = append(errs, "login: guarde pelo menos o token da resposta")
	}
	login := a.Login
	login.Name = "login"
	login.Once = false
	errs = append(errs, validateSteps("login", []Step{login}, map[string]bool{"usuario": true, "senha": true})...)
	// O cabeçalho usa o que o login guardou.
	for _, p := range Placeholders(a.Value) {
		name, err := placeholderVar(p)
		if err != nil {
			errs = append(errs, "login, valor do cabeçalho: "+err.Error())
		} else if name != "" && !a.vars()[name] {
			errs = append(errs, fmt.Sprintf("login: o cabeçalho usa {{%s}}, que o login não guarda", name))
		}
	}
	return errs
}

// Redacted devolve uma cópia do cenário para mostrar fora do app (ex.: para a IA): sem as senhas
// do login, com só as primeiras credenciais da lista (o total vai em UsersTotal) e sem o catálogo.
func (s Scenario) Redacted() Scenario {
	// O catálogo de rotas vai resumido na cobertura, não inteiro.
	s.Catalog = nil
	if s.Auth == nil {
		return s
	}
	a := *s.Auth
	const keep = 5
	a.UsersTotal = len(a.Users)
	// Os primeiros usuários virtuais e todos os de "entrar como" (poucos, e a IA precisa deles
	// para escrever um teste de acesso a recurso de outro usuário).
	a.Users = []Credential{}
	pool := 0
	for _, c := range s.Auth.Users {
		if !c.OnlyAs {
			if pool >= keep {
				continue
			}
			pool++
		}
		if c.Password != "" {
			c.Password = "***"
		}
		a.Users = append(a.Users, c)
	}
	s.Auth = &a
	return s
}
