package postman

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// --- utilitários de leitura do JavaScript (sem executar) ---

// stripComments remove comentários /* */ e // fora de strings e expressões regulares simples.
func stripComments(s string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch {
		case c == '\'' || c == '"' || c == '`':
			quote = c
			b.WriteByte(c)
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				b.WriteByte('\n')
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			i += end + 3
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// closeParen devolve o índice do parêntese/colchete/chave que fecha o aberto em s[open].
func closeParen(s string, open int) int {
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '/':
			// Expressão regular literal depois de "(" ou ",": pula até a barra final.
			if prev := prevNonSpace(s, i); prev == '(' || prev == ',' || prev == '[' {
				for j := i + 1; j < len(s); j++ {
					if s[j] == '\\' {
						j++
					} else if s[j] == '/' {
						i = j
						break
					}
				}
			}
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func prevNonSpace(s string, i int) byte {
	for j := i - 1; j >= 0; j-- {
		if s[j] != ' ' && s[j] != '\t' && s[j] != '\n' && s[j] != '\r' {
			return s[j]
		}
	}
	return 0
}

// splitArgs separa os argumentos de uma chamada (o texto entre os parênteses) no nível de cima.
func splitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if t := strings.TrimSpace(s[start:]); t != "" {
		out = append(out, t)
	}
	return out
}

// call é uma chamada encontrada no script: onde começa, onde termina e os argumentos.
type call struct {
	start, end int
	args       []string
}

// findCalls acha as chamadas cujo nome casa re (o re termina antes do "(").
func findCalls(s string, re *regexp.Regexp) []call {
	var out []call
	for _, loc := range re.FindAllStringIndex(s, -1) {
		open := loc[1]
		for open < len(s) && (s[open] == ' ' || s[open] == '\t') {
			open++
		}
		if open >= len(s) || s[open] != '(' {
			continue
		}
		end := closeParen(s, open)
		if end < 0 {
			continue
		}
		out = append(out, call{start: loc[0], end: end + 1, args: splitArgs(s[open+1 : end])})
	}
	return out
}

var (
	setCallRe  = regexp.MustCompile(`\bpm\.(?:collectionVariables|variables|environment|globals)\.set\b|\bpostman\.set(?:Environment|Global)Variable\b`)
	getCallRe  = regexp.MustCompile(`^pm\.(?:collectionVariables|variables|environment|globals)\.get\(\s*(['"])([^'"]+)['"]\s*\)$`)
	testCallRe = regexp.MustCompile(`\bpm\.test\b`)
	strLitRe   = regexp.MustCompile(`^(?:'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)"|` + "`" + `((?:[^` + "`" + `\\$]|\\.)*)` + "`" + `)$`)
	numLitRe   = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	regexLitRe = regexp.MustCompile(`^/((?:[^/\\]|\\.)+)/([gimsuy]*)$`)
)

// stringLit devolve o valor de um literal de texto JavaScript simples.
func stringLit(s string) (string, bool) {
	m := strLitRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	v := m[1] + m[2] + m[3]
	r := strings.NewReplacer(`\'`, `'`, `\"`, `"`, "\\`", "`", `\\`, `\`, `\n`, "\n", `\t`, "\t", `\/`, `/`)
	return r.Replace(v), true
}

// literal traduz o argumento de uma comparação: texto, número, booleano, nulo ou variável.
func literal(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if v, ok := stringLit(s); ok {
		return v, true
	}
	if numLitRe.MatchString(s) || s == "true" || s == "false" {
		return s, true
	}
	if s == "null" || s == "undefined" {
		return "", true
	}
	if m := getCallRe.FindStringSubmatch(s); m != nil {
		return "{{" + m[2] + "}}", true
	}
	return "", false
}

// --- pré-requisição: variáveis geradas ---

var (
	nameKinds = []struct {
		re   *regexp.Regexp
		kind string
	}{
		{regexp.MustCompile(`(?i)cnpj`), "cnpj"},
		{regexp.MustCompile(`(?i)cpf`), "cpf"},
		{regexp.MustCompile(`(?i)celular|telefone|phone|fone|mobile|whats`), "celular"},
		{regexp.MustCompile(`(?i)sufixo|suffix`), "sufixo"},
		{regexp.MustCompile(`(?i)e-?mail`), "email"},
		{regexp.MustCompile(`(?i)uuid|guid`), "uuid"},
	}
	maskNameRe = regexp.MustCompile(`(?i)^(.+?)_?(mascarad[oa]|formatad[oa]|masked|formatted|mask|fmt)$`)
)

func kindOf(name, expr string) string {
	for _, k := range nameKinds {
		if k.re.MatchString(name) {
			if k.kind == "email" && strings.Contains(expr, "Date.now") {
				return "sufixo"
			}
			return k.kind
		}
	}
	switch {
	case strings.Contains(expr, "Date.now().toString(36)"):
		return "sufixo"
	case strings.Contains(expr, "Date.now()"):
		return "timestamp"
	case strings.Contains(expr, "randomUUID") || strings.Contains(expr, "uuid"):
		return "uuid"
	case strings.Contains(expr, "Math.random"):
		return "randomInt"
	}
	return ""
}

// prerequest traduz as variáveis definidas no script de pré-requisição.
func (im *importer) prerequest(where, script string, sets map[string]bool) []scenario.VarDef {
	script = stripComments(script)
	var out []scenario.VarDef
	defined := map[string]string{} // nome -> tipo
	for _, c := range findCalls(script, setCallRe) {
		if len(c.args) < 2 {
			continue
		}
		name, ok := stringLit(c.args[0])
		if !ok {
			im.warn(where, "variável com nome calculado no script de pré-requisição não foi importada")
			continue
		}
		expr := c.args[1]
		var value string
		if v, ok := literal(expr); ok && !strings.HasPrefix(v, "{{") {
			value = v
		} else if m := getCallRe.FindStringSubmatch(strings.TrimSpace(expr)); m != nil {
			value = "{{" + m[2] + "}}"
		} else if m := regexp.MustCompile(`replaceIn\(\s*['"]\{\{(\$\w+)\}\}['"]\s*\)`).FindStringSubmatch(expr); m != nil && dynamicVars[m[1]] != "" {
			value = "{{" + dynamicVars[m[1]] + "}}"
		} else if mm := maskNameRe.FindStringSubmatch(name); mm != nil {
			base := ""
			for n := range defined {
				if strings.EqualFold(n, mm[1]) {
					base = n
				}
			}
			switch {
			case base != "":
				value = "{{" + base + "|mascara}}"
			case kindOf(name, expr) != "":
				value = "{{$" + kindOf(name, expr) + "|mascara}}"
			}
		} else if k := kindOf(name, expr); k != "" {
			value = "{{$" + k + "}}"
		}
		if value == "" {
			im.warn(where, "não reconheci como o script gera {{%s}} (%s); defina um valor ou gerador no editor", name, short(expr))
			value = ""
		}
		out = append(out, scenario.VarDef{Name: name, Value: value})
		defined[name] = value
		sets[name] = true
	}
	return out
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 80 {
		return s[:77] + "..."
	}
	return s
}

// --- testes: conferências e variáveis guardadas ---

type testResult struct {
	asserts  []scenario.Assertion
	extracts []scenario.Extract
}

// ref é o que uma expressão do script aponta na resposta.
type ref struct {
	source scenario.AssertSource
	path   string // json: caminho; header: nome
	root   bool   // o JSON inteiro
}

var (
	aliasRe        = regexp.MustCompile(`(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*((?:pm\.response\.json\(\)|JSON\.parse\(\s*(?:responseBody|pm\.response\.text\(\))\s*\))(?:\.[A-Za-z_$][\w$]*|\[\d+\]|\[['"][^'"]+['"]\])*)\s*;?`)
	forEachRe      = regexp.MustCompile(`([A-Za-z_$][\w$.()\[\]'"]*)\.forEach\(\s*(?:\(\s*([A-Za-z_$][\w$]*)[^)]*\)|([A-Za-z_$][\w$]*))\s*=>|([A-Za-z_$][\w$.()\[\]'"]*)\.forEach\(\s*function\s*\(\s*([A-Za-z_$][\w$]*)`)
	accessRe       = regexp.MustCompile(`^(?:\.([A-Za-z_$][\w$]*)|\[(\d+)\]|\[['"]([^'"]+)['"]\])`)
	jsonRootRe     = regexp.MustCompile(`^(?:pm\.response\.json\(\)|JSON\.parse\(\s*(?:responseBody|pm\.response\.text\(\))\s*\))`)
	headerGetRe    = regexp.MustCompile(`^pm\.response\.headers\.get\(\s*['"]([^'"]+)['"]\s*\)$`)
	ifRe           = regexp.MustCompile(`\bif\s*\(`)
	elseRe         = regexp.MustCompile(`^\s*else\s*`)
	assertStartRe  = regexp.MustCompile(`\bpm\.expect\b|\bpm\.response\.to\b|\btests\[`)
	legacyStatusRe = regexp.MustCompile(`tests\[\s*(['"])(.+?)['"]\s*\]\s*=\s*responseCode\.code\s*===?\s*(\d{3})`)
)

// accessPath converte ".a[0]['b']" em "a[0].b"; ok=false se sobrar algo que não é acesso.
func accessPath(s string) (string, bool) {
	var parts []string
	for s != "" {
		m := accessRe.FindStringSubmatch(s)
		if m == nil {
			return "", false
		}
		switch {
		case m[1] != "":
			parts = append(parts, "."+m[1])
		case m[2] != "":
			parts = append(parts, "["+m[2]+"]")
		default:
			parts = append(parts, "."+m[3])
		}
		s = s[len(m[0]):]
	}
	return strings.TrimPrefix(strings.Join(parts, ""), "."), true
}

func joinPath(base, rest string) string {
	switch {
	case base == "":
		return rest
	case rest == "":
		return base
	case strings.HasPrefix(rest, "["):
		return base + rest
	}
	return base + "." + rest
}

type scope struct {
	aliases map[string]string // variável do script -> caminho no JSON ("" = raiz)
}

func (sc scope) resolve(expr string) (ref, bool) {
	e := strings.TrimSpace(expr)
	switch e {
	case "pm.response.code", "pm.response.status", "responseCode.code":
		return ref{source: scenario.AssertStatus}, true
	case "pm.response.text()", "responseBody":
		return ref{source: scenario.AssertBody}, true
	}
	if m := headerGetRe.FindStringSubmatch(e); m != nil {
		return ref{source: scenario.AssertHeader, path: m[1]}, true
	}
	base, rest, found := "", "", false
	if m := jsonRootRe.FindString(e); m != "" {
		rest, found = e[len(m):], true
	} else {
		id := regexp.MustCompile(`^[A-Za-z_$][\w$]*`).FindString(e)
		if p, ok := sc.aliases[id]; ok && id != "" {
			base, rest, found = p, e[len(id):], true
		}
	}
	if !found {
		return ref{}, false
	}
	p, ok := accessPath(rest)
	if !ok {
		return ref{}, false
	}
	full := joinPath(base, p)
	return ref{source: scenario.AssertJSON, path: full, root: full == ""}, true
}

// blocks devolve os trechos dentro de if/else (conferências ali dependem de condição).
func blocks(s string) [][2]int {
	var out [][2]int
	for _, loc := range ifRe.FindAllStringIndex(s, -1) {
		cond := closeParen(s, loc[1]-1)
		if cond < 0 {
			continue
		}
		i := cond + 1
		for {
			for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
				i++
			}
			if i >= len(s) {
				break
			}
			var end int
			if s[i] == '{' {
				end = closeParen(s, i)
			} else {
				end = strings.IndexAny(s[i:], ";\n")
				if end >= 0 {
					end += i
				}
			}
			if end < 0 {
				break
			}
			out = append(out, [2]int{i, end})
			m := elseRe.FindStringIndex(s[end+1:])
			if m == nil {
				break
			}
			i = end + 1 + m[1]
			if strings.HasPrefix(s[i:], "if") {
				break // o "else if" é achado pelo próprio laço externo
			}
		}
	}
	return out
}

func inside(pos int, rs [][2]int) bool {
	for _, r := range rs {
		if pos >= r[0] && pos <= r[1] {
			return true
		}
	}
	return false
}

// tests traduz o script de testes de uma requisição.
func (im *importer) tests(where, script string) testResult {
	var out testResult
	s := stripComments(script)
	if strings.TrimSpace(s) == "" {
		return out
	}
	sc := scope{aliases: map[string]string{}}
	for _, m := range aliasRe.FindAllStringSubmatch(s, -1) {
		if r, ok := sc.resolve(m[2]); ok && r.source == scenario.AssertJSON {
			sc.aliases[m[1]] = r.path
		}
	}
	for _, m := range forEachRe.FindAllStringSubmatch(s, -1) {
		list, item := m[1], firstNonEmpty(m[2], m[3])
		if m[4] != "" {
			list, item = m[4], m[5]
		}
		if r, ok := sc.resolve(list); ok && r.source == scenario.AssertJSON {
			sc.aliases[item] = joinPath(r.path, "[*]")
		}
	}
	conds := blocks(s)

	// Nome de cada conferência: o do pm.test que a envolve.
	tests := findCalls(s, testCallRe)
	nameAt := func(pos int) string {
		for _, t := range tests {
			if pos > t.start && pos < t.end && len(t.args) > 0 {
				if n, ok := stringLit(t.args[0]); ok {
					return n
				}
			}
		}
		return ""
	}
	counted := map[string]int{}
	add := func(pos int, a scenario.Assertion) {
		if a.Name == "" {
			a.Name = nameAt(pos)
		}
		if a.Name == "" {
			a.Name = a.Describe()
		}
		counted[a.Name]++
		if n := counted[a.Name]; n > 1 {
			a.Name += " (" + strconv.Itoa(n) + ")"
		}
		out.asserts = append(out.asserts, a)
	}

	for _, loc := range assertStartRe.FindAllStringIndex(s, -1) {
		pos := loc[0]
		snippet := s[pos:min(len(s), pos+120)]
		if nl := strings.IndexAny(snippet, ";\n"); nl > 0 {
			snippet = snippet[:nl]
		}
		if strings.HasPrefix(s[pos:], "tests[") {
			if m := legacyStatusRe.FindStringSubmatch(s[pos:]); m != nil && strings.HasPrefix(s[pos:], m[0]) {
				add(pos, scenario.Assertion{Name: m[2], Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: m[3]})
			} else {
				im.warn(where, "teste no formato antigo não reconhecido: %s", short(snippet))
			}
			continue
		}
		if inside(pos, conds) {
			im.warn(where, "conferência dentro de if/else não foi importada (depende de condição): %s", short(snippet))
			continue
		}
		a, ok := im.assertion(s, pos, sc)
		if !ok {
			im.warn(where, "conferência não reconhecida: %s", short(snippet))
			continue
		}
		add(pos, a)
	}
	for _, t := range tests {
		if len(t.args) >= 2 && !assertStartRe.MatchString(s[t.start:t.end]) {
			n, _ := stringLit(t.args[0])
			im.warn(where, "pm.test %q sem conferência reconhecida", n)
		}
	}

	// Variáveis guardadas da resposta.
	for _, c := range findCalls(s, setCallRe) {
		if len(c.args) < 2 {
			continue
		}
		name, ok := stringLit(c.args[0])
		if !ok {
			im.warn(where, "variável com nome calculado no script de testes não foi importada")
			continue
		}
		r, ok := sc.resolve(c.args[1])
		switch {
		case ok && r.source == scenario.AssertJSON && !r.root && !strings.Contains(r.path, "[*]"):
			out.extracts = append(out.extracts, scenario.Extract{Name: name, From: scenario.FromJSON, Path: r.path})
		case ok && r.source == scenario.AssertHeader:
			out.extracts = append(out.extracts, scenario.Extract{Name: name, From: scenario.FromHeader, Path: r.path})
		default:
			im.warn(where, "não reconheci de onde vem {{%s}} (%s); configure \"guardar da resposta\" no editor", name, short(c.args[1]))
		}
	}
	return out
}

var chainRe = regexp.MustCompile(`^(?:\.[A-Za-z]+)+`)

// assertion traduz a conferência que começa em s[pos] (pm.expect(...)... ou pm.response.to...).
func (im *importer) assertion(s string, pos int, sc scope) (scenario.Assertion, bool) {
	var r ref
	rest := ""
	if strings.HasPrefix(s[pos:], "pm.response.to") {
		r = ref{source: "response"}
		rest = s[pos+len("pm.response"):]
	} else {
		open := pos + len("pm.expect")
		for open < len(s) && s[open] == ' ' {
			open++
		}
		end := closeParen(s, open)
		if end < 0 {
			return scenario.Assertion{}, false
		}
		var ok bool
		if r, ok = sc.resolve(s[open+1 : end]); !ok {
			return scenario.Assertion{}, false
		}
		rest = s[end+1:]
	}
	chain := chainRe.FindString(rest)
	if chain == "" {
		return scenario.Assertion{}, false
	}
	var arg string
	hasArg := false
	after := rest[len(chain):]
	if strings.HasPrefix(strings.TrimLeft(after, " "), "(") {
		after = strings.TrimLeft(after, " ")
		end := closeParen(after, 0)
		if end < 0 {
			return scenario.Assertion{}, false
		}
		args := splitArgs(after[1:end])
		if len(args) > 0 {
			arg, hasArg = args[0], true
		}
		if len(args) > 1 {
			// .property('x', valor): o valor fica em arg2.
			arg = args[0] + "\x00" + args[1]
		}
	}
	words := strings.Split(strings.TrimPrefix(chain, "."), ".")
	neg := false
	key := ""
	for _, w := range words {
		switch w {
		case "to", "be", "been", "is", "that", "which", "and", "has", "have", "with", "at", "of", "same", "deep", "does", "still":
		case "not":
			neg = true
		default:
			key = w
		}
	}
	if r.source == "response" {
		switch {
		case key == "status" && hasArg && !neg:
			if v, ok := literal(arg); ok && numLitRe.MatchString(v) {
				return scenario.Assertion{Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: v}, true
			}
		case (key == "ok" || key == "success") && !neg:
			return scenario.Assertion{Source: scenario.AssertStatus, Op: scenario.OpEquals, Value: "2xx"}, true
		case key == "header" && hasArg && !neg && !strings.Contains(arg, "\x00"):
			if v, ok := stringLit(arg); ok {
				return scenario.Assertion{Source: scenario.AssertHeader, Path: v, Op: scenario.OpExists}, true
			}
		}
		return scenario.Assertion{}, false
	}
	a := scenario.Assertion{Source: r.source, Path: r.path}
	val := func() (string, bool) {
		if !hasArg || strings.Contains(arg, "\x00") {
			return "", false
		}
		return literal(arg)
	}
	switch key {
	case "eql", "equal", "equals", "eq":
		v, ok := val()
		if !ok || neg || r.root {
			return a, false
		}
		a.Op, a.Value = scenario.OpEquals, v
	case "include", "includes", "contain", "contains":
		v, ok := val()
		if !ok || neg || r.root && r.source == scenario.AssertJSON {
			return a, false
		}
		a.Op, a.Value = scenario.OpContains, v
	case "match", "matches":
		if !hasArg || neg {
			return a, false
		}
		if m := regexLitRe.FindStringSubmatch(strings.TrimSpace(arg)); m != nil {
			if strings.ContainsAny(m[2], "imsuy") {
				return a, false
			}
			a.Op, a.Value = scenario.OpMatches, m[1]
		} else if v, ok := stringLit(arg); ok {
			a.Op, a.Value = scenario.OpMatches, v
		} else {
			return a, false
		}
		if _, err := regexp.Compile(a.Value); err != nil {
			return a, false
		}
	case "empty":
		if hasArg {
			return a, false
		}
		a.Op = scenario.OpEmpty
		if neg {
			a.Op = scenario.OpNotEmpty
		}
	case "exist", "exists", "undefined", "null", "ok", "true", "false":
		if hasArg {
			return a, false
		}
		switch {
		case (key == "exist" || key == "exists") && !neg:
			a.Op = scenario.OpExists
		case (key == "undefined" || key == "null") && neg, key == "ok" && !neg:
			a.Op = scenario.OpNotEmpty
		case key == "true" || key == "false":
			if neg {
				return a, false
			}
			a.Op, a.Value = scenario.OpEquals, key
		default:
			return a, false
		}
	case "property":
		if !hasArg || neg || r.source != scenario.AssertJSON {
			return a, false
		}
		prop, value, two := strings.Cut(arg, "\x00")
		name, ok := stringLit(prop)
		if !ok {
			return a, false
		}
		a.Path = joinPath(r.path, name)
		a.Op = scenario.OpExists
		if two {
			v, ok := literal(value)
			if !ok {
				return a, false
			}
			a.Op, a.Value = scenario.OpEquals, v
		}
	case "oneOf":
		if r.source != scenario.AssertStatus || neg || !hasArg {
			return a, false
		}
		list := strings.Trim(strings.TrimSpace(arg), "[]")
		var codes []string
		for _, c := range splitArgs(list) {
			if !regexp.MustCompile(`^[1-5]\d\d$`).MatchString(c) {
				return a, false
			}
			codes = append(codes, c)
		}
		a.Op, a.Value = scenario.OpEquals, strings.Join(codes, ",")
	default:
		return a, false
	}
	if a.Source == scenario.AssertStatus && (a.Op != scenario.OpEquals || !regexp.MustCompile(`^[1-5]\d\d(,[1-5]\d\d)*$`).MatchString(a.Value)) {
		return a, false
	}
	return a, true
}
