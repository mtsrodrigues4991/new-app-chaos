// Package postman importa uma collection do Postman (formato v2.0/v2.1) como jornadas do cenário.
//
// Os scripts do Postman são JavaScript livre; o importador não executa nada. Ele reconhece os
// padrões comuns e traduz para o modelo declarativo das jornadas:
//   - pré-requisição: pm.collectionVariables.set('celular', ...) vira uma variável com gerador
//     ({{$celular}}, {{$cnpj}}, {{$email}}...), escolhido pelo nome e pela expressão;
//   - testes: pm.response.to.have.status(N), pm.expect(<campo do JSON>).to.eql/include/match/...
//     viram conferências; pm.collectionVariables.set('id', pm.response.json().id) vira
//     "guardar id da resposta".
//
// O que não é reconhecido vira aviso, para a pessoa ajustar no editor. Cada pasta de primeiro
// nível vira uma jornada; os passos de outras pastas de que ela depende (ex.: o POST que cria o
// id usado na consulta) entram no começo dela, para cada jornada rodar sozinha.
package postman

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// Result é o que a importação devolve.
type Result struct {
	Name     string             `json:"name"`
	Journeys []scenario.Journey `json:"journeys"`
	// Auth é o login dos usuários virtuais, quando a collection tem um login que guarda o token
	// usado na autenticação Bearer da collection. O passo de login sai das jornadas.
	Auth     *scenario.Auth `json:"auth,omitempty"`
	Warnings []string       `json:"warnings"`
	Stats    Stats          `json:"stats"`
}

// Stats contam o que foi importado.
type Stats struct {
	Requests   int `json:"requests"`
	Journeys   int `json:"journeys"`
	Steps      int `json:"steps"`
	Assertions int `json:"assertions"`
	Extracts   int `json:"extracts"`
	Variables  int `json:"variables"`
}

// --- formato da collection ---

type collection struct {
	Info struct {
		Name   string `json:"name"`
		Schema string `json:"schema"`
	} `json:"info"`
	Item     []item     `json:"item"`
	Variable []variable `json:"variable"`
	Event    []event    `json:"event"`
	Auth     *auth      `json:"auth"`
}

type item struct {
	Name    string   `json:"name"`
	Item    []item   `json:"item"`
	Request *request `json:"request"`
	Event   []event  `json:"event"`
	Auth    *auth    `json:"auth"`
}

type request struct {
	Method string          `json:"method"`
	URL    json.RawMessage `json:"url"`
	Header []kv            `json:"header"`
	Body   *body           `json:"body"`
	Auth   *auth           `json:"auth"`
}

type body struct {
	Mode       string `json:"mode"`
	Raw        string `json:"raw"`
	Urlencoded []kv   `json:"urlencoded"`
	Options    struct {
		Raw struct {
			Language string `json:"language"`
		} `json:"raw"`
	} `json:"options"`
}

type kv struct {
	Key      string          `json:"key"`
	Value    json.RawMessage `json:"value"`
	Disabled bool            `json:"disabled"`
}

func (k kv) str() string { return rawString(k.Value) }

type variable struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

type event struct {
	Listen string `json:"listen"`
	Script struct {
		Exec json.RawMessage `json:"exec"`
	} `json:"script"`
}

type auth struct {
	Type   string `json:"type"`
	Bearer []kv   `json:"bearer"`
	Apikey []kv   `json:"apikey"`
}

func rawString(m json.RawMessage) string {
	if len(m) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(m, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(m)) // número ou booleano
}

func scriptText(evs []event, listen string) string {
	var parts []string
	for _, e := range evs {
		if e.Listen != listen {
			continue
		}
		var lines []string
		if json.Unmarshal(e.Script.Exec, &lines) == nil {
			parts = append(parts, strings.Join(lines, "\n"))
			continue
		}
		var s string
		if json.Unmarshal(e.Script.Exec, &s) == nil {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

// --- importação ---

// raw é uma requisição da collection já traduzida, antes de virar passo de jornada.
type raw struct {
	idx   int
	group int
	step  scenario.Step
	uses  []string // variáveis usadas (caminho, corpo, cabeçalhos, conferências)
	sets  map[string]bool
	token bool // guarda uma variável usada como token de autenticação
	// collAuth: herdou a autenticação Bearer da collection; noAuth: pediu "sem autenticação".
	collAuth, noAuth bool
}

type importer struct {
	collAuth  *auth
	authVars  map[string]bool // definidas pelo login dos usuários virtuais
	skip      map[int]bool    // requisições que viraram o login dos usuários virtuais
	warnings  []string
	baseVars  map[string]bool
	staticVar map[string]string
	hostWarn  bool
}

func (im *importer) warn(where, format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if where != "" {
		msg = where + ": " + msg
	}
	im.warnings = append(im.warnings, msg)
}

// MaxBytes é o maior arquivo de collection aceito.
const MaxBytes = 5 << 20

// Import traduz uma collection do Postman em jornadas.
func Import(data []byte) (*Result, error) {
	var c collection
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("o arquivo não é um JSON válido: %w", err)
	}
	if len(c.Item) == 0 || (c.Info.Schema != "" && !strings.Contains(c.Info.Schema, "getpostman.com")) {
		return nil, errors.New("o arquivo não parece uma collection do Postman (v2.0 ou v2.1): exporte pela opção Export > Collection v2.1")
	}
	im := &importer{baseVars: map[string]bool{}, staticVar: map[string]string{}, authVars: map[string]bool{}, skip: map[int]bool{}, collAuth: c.Auth}
	for _, v := range c.Variable {
		val := rawString(v.Value)
		lk := strings.ToLower(v.Key)
		switch {
		case strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://"):
			im.baseVars[v.Key] = true
		case val == "" && (strings.Contains(lk, "url") || strings.Contains(lk, "host")):
			im.baseVars[v.Key] = true
		case val != "":
			im.staticVar[v.Key] = val
		}
	}

	type group struct {
		name string
		reqs []*raw
	}
	var groups []*group
	var all []*raw
	loose := &group{name: firstNonEmpty(c.Info.Name, "Requisições")}
	var walk func(items []item, g *group, pre, test []string, a *auth)
	walk = func(items []item, g *group, pre, test []string, a *auth) {
		for _, it := range items {
			ia := a
			if it.Auth != nil && it.Auth.Type != "inherit" {
				ia = it.Auth
			}
			ipre := append(append([]string{}, pre...), scriptText(it.Event, "prerequest"))
			itest := append(append([]string{}, test...), scriptText(it.Event, "test"))
			if it.Request == nil {
				if len(it.Item) == 0 {
					continue
				}
				fg := g
				if fg == nil {
					fg = &group{name: it.Name}
					groups = append(groups, fg)
				}
				walk(it.Item, fg, ipre, itest, ia)
				continue
			}
			target := g
			if target == nil {
				target = loose
			}
			ra := a
			if it.Request.Auth != nil && it.Request.Auth.Type != "inherit" {
				ra = it.Request.Auth
			}
			r := im.request(it.Name, it.Request, strings.Join(ipre, "\n"), strings.Join(itest, "\n"), ra)
			r.idx = len(all)
			all = append(all, r)
			target.reqs = append(target.reqs, r)
		}
	}
	walk(c.Item, nil, []string{scriptText(c.Event, "prerequest")}, []string{scriptText(c.Event, "test")}, c.Auth)
	if len(loose.reqs) > 0 {
		groups = append([]*group{loose}, groups...)
	}
	if len(all) == 0 {
		return nil, errors.New("a collection não tem requisições")
	}

	res := &Result{Name: c.Info.Name, Journeys: []scenario.Journey{}}
	res.Auth = im.auth(all)
	for gi, g := range groups {
		var reqs []*raw
		for _, r := range g.reqs {
			r.group = gi
			if !im.skip[r.idx] {
				reqs = append(reqs, r)
			}
		}
		if len(reqs) == 0 {
			continue
		}
		res.Journeys = append(res.Journeys, im.journey(g.name, reqs, all))
	}
	res.Warnings = im.warnings
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	res.Stats.Requests = len(all)
	res.Stats.Journeys = len(res.Journeys)
	for _, j := range res.Journeys {
		res.Stats.Steps += len(j.Steps)
		for _, s := range j.Steps {
			res.Stats.Assertions += len(s.Asserts)
			res.Stats.Extracts += len(s.Extract)
			res.Stats.Variables += len(s.Set)
		}
	}
	return res, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// journey monta a jornada de um grupo, trazendo antes os passos de que ele depende.
func (im *importer) journey(name string, group []*raw, all []*raw) scenario.Journey {
	inGroup := map[int]bool{}
	for _, r := range group {
		inGroup[r.idx] = true
	}
	prereq := map[int]bool{}
	missing := map[string]bool{}
	var order []*raw
	for iter := 0; iter < len(all)+1; iter++ {
		order = order[:0]
		for _, r := range all {
			if prereq[r.idx] && !inGroup[r.idx] {
				order = append(order, r)
			}
		}
		order = append(order, group...)
		// Passos "só uma vez" (login) vão para o começo.
		sort.SliceStable(order, func(i, j int) bool { return order[i].step.Once && !order[j].step.Once })
		defined := map[string]bool{}
		for k := range im.staticVar {
			defined[k] = true
		}
		for k := range im.authVars {
			defined[k] = true
		}
		added := false
		for _, r := range order {
			own := map[string]bool{}
			for _, v := range r.step.Set {
				own[v.Name] = true
			}
			for _, u := range r.uses {
				if defined[u] || own[u] || missing[u] {
					continue
				}
				// Quem define u: a última requisição antes desta, na ordem da collection.
				var p *raw
				for _, c := range all {
					if c.idx < r.idx && c.sets[u] && !prereq[c.idx] && !inGroup[c.idx] && !im.skip[c.idx] {
						p = c
					}
				}
				if p == nil {
					missing[u] = true
					continue
				}
				prereq[p.idx] = true
				added = true
				break
			}
			if added {
				break
			}
			for k := range r.sets {
				defined[k] = true
			}
		}
		if !added {
			break
		}
	}
	j := scenario.Journey{Name: name, Weight: 1}
	var static []scenario.VarDef
	staticNames := make([]string, 0, len(im.staticVar))
	for k := range im.staticVar {
		staticNames = append(staticNames, k)
	}
	sort.Strings(staticNames)
	usedAny := map[string]bool{}
	for _, r := range order {
		for _, u := range r.uses {
			usedAny[u] = true
		}
	}
	for _, k := range staticNames {
		if usedAny[k] && !im.authVars[k] {
			static = append(static, scenario.VarDef{Name: k, Value: im.staticVar[k]})
		}
	}
	var undefined []string
	for k := range missing {
		undefined = append(undefined, k)
	}
	sort.Strings(undefined)
	for i, r := range order {
		st := r.step
		st.Set = append([]scenario.VarDef{}, st.Set...)
		st.Extract = append([]scenario.Extract{}, st.Extract...)
		st.Asserts = append([]scenario.Assertion{}, st.Asserts...)
		if i == 0 {
			pre := append([]scenario.VarDef{}, static...)
			for _, u := range undefined {
				pre = append(pre, scenario.VarDef{Name: u, Value: ""})
			}
			st.Set = append(pre, st.Set...)
		}
		j.Steps = append(j.Steps, st)
	}
	for _, u := range undefined {
		im.warn("jornada "+name, "a variável {{%s}} é usada mas nenhuma requisição anterior a define; ficou vazia, defina um valor no editor", u)
	}
	return j
}

var placeholderRe = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

// dynamicVars são as variáveis dinâmicas do Postman com equivalente.
var dynamicVars = map[string]string{
	"$guid": "$uuid", "$randomUUID": "$uuid", "$timestamp": "$timestamp", "$randomInt": "$randomInt",
	"$randomEmail": "$email", "$randomExampleEmail": "$email", "$randomPhoneNumber": "$celular",
}

// text traduz os coringas de um texto do Postman e devolve as variáveis usadas.
func (im *importer) text(where, s string, uses map[string]bool) string {
	return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.TrimSpace(placeholderRe.FindStringSubmatch(m)[1])
		if strings.HasPrefix(name, "$") {
			if g, ok := dynamicVars[name]; ok {
				return "{{" + g + "}}"
			}
			im.warn(where, "variável dinâmica do Postman {{%s}} sem equivalente; troque por um gerador no editor", name)
			return m
		}
		uses[name] = true
		return "{{" + name + "}}"
	})
}

func (im *importer) request(name string, req *request, pre, test string, a *auth) *raw {
	r := &raw{sets: map[string]bool{}}
	uses := map[string]bool{}
	st := scenario.Step{Name: name, Method: strings.ToUpper(firstNonEmpty(req.Method, "GET")), Headers: map[string]string{}}
	st.Path = im.path(name, req.URL)
	st.Path = im.text(name, st.Path, uses)
	for _, h := range req.Header {
		if h.Disabled || strings.TrimSpace(h.Key) == "" {
			continue
		}
		st.Headers[h.Key] = im.text(name, h.str(), uses)
	}
	if b := req.Body; b != nil {
		switch b.Mode {
		case "raw":
			st.Body = im.text(name, b.Raw, uses)
			if b.Options.Raw.Language == "json" && !hasHeader(st.Headers, "Content-Type") {
				st.Headers["Content-Type"] = "application/json"
			}
		case "urlencoded":
			var parts []string
			for _, p := range b.Urlencoded {
				if !p.Disabled {
					parts = append(parts, p.Key+"="+p.str())
				}
			}
			st.Body = im.text(name, strings.Join(parts, "&"), uses)
			if !hasHeader(st.Headers, "Content-Type") {
				st.Headers["Content-Type"] = "application/x-www-form-urlencoded"
			}
		case "", "none":
		default:
			im.warn(name, "corpo do tipo %q não é suportado e ficou de fora", b.Mode)
		}
	}
	if a != nil && a.Type == "noauth" && im.collAuth != nil {
		r.noAuth = true
	}
	if a != nil && a == im.collAuth && a.Type == "bearer" {
		r.collAuth = true
	}
	if a != nil {
		switch a.Type {
		case "bearer":
			tok := ""
			for _, k := range a.Bearer {
				if k.Key == "token" {
					tok = k.str()
				}
			}
			if !hasHeader(st.Headers, "Authorization") {
				st.Headers["Authorization"] = "Bearer " + im.text(name, tok, uses)
			}
		case "apikey":
			key, val, in := "", "", "header"
			for _, k := range a.Apikey {
				switch k.Key {
				case "key":
					key = k.str()
				case "value":
					val = k.str()
				case "in":
					in = k.str()
				}
			}
			if in == "header" && key != "" {
				st.Headers[key] = im.text(name, val, uses)
			} else {
				im.warn(name, "autenticação por API key fora do cabeçalho não é suportada")
			}
		case "noauth", "":
		default:
			im.warn(name, "autenticação do tipo %q não é suportada; configure o cabeçalho no editor", a.Type)
		}
	}
	if len(st.Headers) == 0 {
		st.Headers = nil
	}
	st.Set = im.prerequest(name, pre, r.sets)
	for _, v := range st.Set {
		ownUses(v.Value, uses)
	}
	tr := im.tests(name, test)
	st.Asserts, st.Extract = tr.asserts, tr.extracts
	for _, x := range st.Asserts {
		ownUses(x.Value, uses)
	}
	for _, e := range st.Extract {
		r.sets[e.Name] = true
		if strings.Contains(strings.ToLower(e.Name), "token") && authLike(st.Path) {
			st.Once = true
			r.token = true
		}
	}
	r.step = st
	for u := range uses {
		r.uses = append(r.uses, u)
	}
	sort.Strings(r.uses)
	return r
}

// ownUses anota as variáveis de um texto já no formato das jornadas ({{x}}, {{x|filtro}}, {{$gerador}}).
func ownUses(s string, uses map[string]bool) {
	for _, p := range scenario.Placeholders(s) {
		name, _, _ := strings.Cut(p, "|")
		if name = strings.TrimSpace(name); name != "" && !strings.HasPrefix(name, "$") {
			uses[name] = true
		}
	}
}

func authLike(path string) bool {
	p := strings.ToLower(path)
	for _, w := range []string{"login", "auth", "token", "session", "signin"} {
		if strings.Contains(p, w) {
			return true
		}
	}
	return false
}

func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

var schemeHostRe = regexp.MustCompile(`^https?://[^/?#]+`)

// path tira a URL base ({{baseUrl}} ou http://host) e deixa o caminho com a query.
func (im *importer) path(name string, u json.RawMessage) string {
	var rawURL string
	var pathVars []kv
	var s string
	if json.Unmarshal(u, &s) == nil {
		rawURL = s
	} else {
		var o struct {
			Raw      string `json:"raw"`
			Variable []kv   `json:"variable"`
		}
		_ = json.Unmarshal(u, &o)
		rawURL, pathVars = o.Raw, o.Variable
	}
	p := strings.TrimSpace(rawURL)
	if m := regexp.MustCompile(`^\{\{\s*([^{}]+?)\s*\}\}`).FindStringSubmatch(p); m != nil && im.baseVars[m[1]] {
		p = p[len(m[0]):]
	} else if loc := schemeHostRe.FindStringIndex(p); loc != nil {
		if !im.hostWarn {
			im.warn(name, "a URL tem endereço fixo (%s); no teste vale a URL base do alvo", p[:loc[1]])
			im.hostWarn = true
		}
		p = p[loc[1]:]
	} else if strings.HasPrefix(p, "{{") {
		im.warn(name, "a URL começa com uma variável que não é de endereço; confira o caminho no editor")
	}
	for _, v := range pathVars {
		if val := v.str(); val != "" {
			p = strings.ReplaceAll(p, ":"+v.Key, val)
		} else {
			im.warn(name, "variável de caminho :%s sem valor; troque por {{variável}} no editor", v.Key)
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

var (
	userVarRe = regexp.MustCompile(`(?i)^(usuario|user(name)?|login|email|e-?mail)$`)
	passVarRe = regexp.MustCompile(`(?i)^(senha|pass(word)?|pwd)$`)
	// Variáveis de outro usuário: usuarioOutro, senha_joao, userB...
	otherUserRe = regexp.MustCompile(`(?i)^(usuario|user(name)?|login|e-?mail)[_-]?[a-z0-9]+$`)
	otherPassRe = regexp.MustCompile(`(?i)^(senha|pass(word)?|pwd)[_-]?[a-z0-9]+$`)
)

// auth acha o login dos usuários virtuais: o passo "só uma vez" que guarda o token usado na
// autenticação Bearer da collection. Ele sai das jornadas e vira o login do cenário; os passos
// que herdavam o Bearer ficam sem o cabeçalho (o login põe) e os "sem autenticação" ficam marcados.
func (im *importer) auth(all []*raw) *scenario.Auth {
	if im.collAuth == nil || im.collAuth.Type != "bearer" {
		return nil
	}
	tokenVar := ""
	for _, k := range im.collAuth.Bearer {
		if k.Key == "token" {
			if m := placeholderRe.FindStringSubmatch(k.str()); m != nil && strings.TrimSpace(m[0]) == strings.TrimSpace(k.str()) {
				tokenVar = strings.TrimSpace(m[1])
			}
		}
	}
	if tokenVar == "" {
		return nil
	}
	var login *raw
	for _, r := range all {
		if !r.step.Once {
			continue
		}
		for _, e := range r.step.Extract {
			if e.Name == tokenVar {
				login = r
			}
		}
		if login != nil {
			break
		}
	}
	if login == nil {
		return nil
	}
	st := login.step
	st.Once = false
	a := &scenario.Auth{Header: "Authorization", Value: "Bearer {{" + tokenVar + "}}"}
	userVar, passVar := "", ""
	for _, u := range login.uses {
		switch {
		case userVarRe.MatchString(u):
			userVar = u
		case passVarRe.MatchString(u):
			passVar = u
		}
	}
	if userVar == "" {
		im.warn(st.Name, "não achei a variável de usuário do login; ajuste o corpo do login para usar {{usuario}} e {{senha}} e informe os usuários")
	} else {
		pairs := []string{"{{" + userVar + "}}", "{{usuario}}"}
		if passVar != "" {
			pairs = append(pairs, "{{"+passVar+"}}", "{{senha}}")
			im.authVars[passVar] = true
		}
		st.Body = strings.NewReplacer(pairs...).Replace(st.Body)
		a.Users = []scenario.Credential{{Username: im.staticVar[userVar], Password: im.staticVar[passVar]}}
		im.authVars[userVar] = true
	}
	var set []scenario.VarDef
	for _, v := range st.Set {
		if v.Name != userVar && v.Name != passVar {
			set = append(set, v)
		}
	}
	st.Set = set
	a.Login = st
	im.authVars["usuario"], im.authVars["senha"] = true, true
	for _, e := range st.Extract {
		im.authVars[e.Name] = true
	}
	im.skip[login.idx] = true
	im.otherLogins(all, login, a)
	for _, r := range all {
		if r.collAuth && r.step.Headers["Authorization"] == a.Value {
			delete(r.step.Headers, "Authorization")
			if len(r.step.Headers) == 0 {
				r.step.Headers = nil
			}
		}
		if r.noAuth {
			r.step.NoAuth = true
		}
	}
	return a
}

// otherLogins transforma o login de outro usuário (mesma requisição do login, só uma vez, com
// usuário e senha fixos, guardando outro token) em "entrar como": o usuário entra na lista só
// para isso, e os passos que mandavam "Bearer {{outroToken}}" passam a entrar como ele.
func (im *importer) otherLogins(all []*raw, login *raw, a *scenario.Auth) {
	for _, r := range all {
		if r == login || !r.step.Once || r.step.Method != login.step.Method || r.step.Path != login.step.Path || len(r.step.Extract) != 1 {
			continue
		}
		tok := r.step.Extract[0].Name
		value := "Bearer {{" + tok + "}}"
		set := map[string]string{}
		for _, v := range r.step.Set {
			set[v.Name] = v.Value
		}
		fixed := func(name string) string {
			v, ok := set[name]
			if !ok {
				v = im.staticVar[name]
			}
			if strings.Contains(v, "{{") {
				return ""
			}
			return v
		}
		user, pass := "", ""
		for _, u := range r.uses {
			switch {
			case (userVarRe.MatchString(u) || otherUserRe.MatchString(u)) && user == "":
				user = fixed(u)
			case (passVarRe.MatchString(u) || otherPassRe.MatchString(u)) && pass == "":
				pass = fixed(u)
			}
		}
		if user == "" {
			im.warn(r.step.Name, "login de outro usuário sem usuário fixo; ficou como passo comum")
			continue
		}
		if !a.HasUser(user) {
			a.Users = append(a.Users, scenario.Credential{Username: user, Password: pass, OnlyAs: true})
		}
		used := false
		for _, c := range all {
			if c.step.Headers["Authorization"] != value {
				continue
			}
			delete(c.step.Headers, "Authorization")
			if len(c.step.Headers) == 0 {
				c.step.Headers = nil
			}
			c.step.User = user
			uses := c.uses[:0]
			for _, u := range c.uses {
				if u != tok {
					uses = append(uses, u)
				}
			}
			c.uses = uses
			used = true
		}
		if used {
			im.skip[r.idx] = true
		}
	}
}
