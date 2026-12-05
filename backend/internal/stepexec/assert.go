package stepexec

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// Response é o que os passos conferem e de onde guardam valores.
type Response struct {
	Status int
	Header http.Header
	Body   []byte

	parsed bool
	json   any
	isJSON bool
}

func (r *Response) body() (any, bool) {
	if !r.parsed {
		r.parsed = true
		if err := json.Unmarshal(r.Body, &r.json); err == nil {
			r.isJSON = true
		}
	}
	return r.json, r.isJSON
}

// missing representa o undefined do JavaScript (campo ausente); nil é o null do JSON.
type missingT struct{}

var missing = missingT{}

var tokenRe = regexp.MustCompile(`\[\*\]|\[\d+\]|[^.\[\]]+`)

// lookup percorre o caminho (id, dados.id, itens[0].id, [*].tipo). wild diz se o caminho tem
// [*]: aí values são todos os itens alcançados.
func lookup(obj any, path string) (values []any, wild bool) {
	cur := []any{obj}
	for _, t := range tokenRe.FindAllString(path, -1) {
		var next []any
		for _, c := range cur {
			switch {
			case t == "[*]":
				wild = true
				if arr, ok := c.([]any); ok {
					next = append(next, arr...)
				}
			case strings.HasPrefix(t, "["):
				arr, ok := c.([]any)
				if !ok {
					if !wild {
						next = append(next, missing)
					}
					continue
				}
				i, _ := strconv.Atoi(t[1 : len(t)-1])
				if i < len(arr) {
					next = append(next, arr[i])
				} else {
					next = append(next, missing)
				}
			default:
				m, ok := c.(map[string]any)
				if !ok {
					if !wild {
						next = append(next, missing)
					}
					continue
				}
				if v, ok := m[t]; ok {
					next = append(next, v)
				} else {
					next = append(next, missing)
				}
			}
		}
		cur = next
	}
	return cur, wild
}

// str converte como o str() do script: ausente/null = "", objeto = JSON, número sem ".0".
func str(v any) string {
	switch x := v.(type) {
	case missingT, nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case missingT, nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func compare(op scenario.AssertOp, actual any, expected string, re *regexp.Regexp) bool {
	switch op {
	case scenario.OpEquals:
		return str(actual) == expected
	case scenario.OpNotEquals:
		return str(actual) != expected
	case scenario.OpContains:
		if arr, ok := actual.([]any); ok {
			for _, x := range arr {
				if str(x) == expected {
					return true
				}
			}
			return false
		}
		return strings.Contains(str(actual), expected)
	case scenario.OpMatches:
		return re != nil && re.MatchString(str(actual))
	case scenario.OpNotEmpty:
		return !isEmpty(actual)
	case scenario.OpEmpty:
		return isEmpty(actual)
	case scenario.OpExists:
		_, miss := actual.(missingT)
		return !miss
	}
	return false
}

// StatusMatches diz se o código casa a lista esperada ("200,201", "2xx", "401,403").
func StatusMatches(s int, expected string) bool {
	for _, it := range strings.Split(expected, ",") {
		it = strings.TrimSpace(it)
		if strings.HasSuffix(it, "xx") && len(it) == 3 {
			if s/100 == int(it[0]-'0') {
				return true
			}
			continue
		}
		if n, err := strconv.Atoi(it); err == nil && n == s {
			return true
		}
	}
	return false
}

// items devolve os valores de uma conferência sobre lista: os alcançados por [*], ou os itens
// do campo quando ele é uma lista.
func items(values []any, wild bool) []any {
	if wild {
		return values
	}
	if len(values) == 1 {
		if arr, ok := values[0].([]any); ok {
			return arr
		}
	}
	var out []any
	for _, v := range values {
		if _, miss := v.(missingT); !miss && v != nil {
			out = append(out, v)
		}
	}
	return out
}

// Evaluate confere a resposta. vars resolvem os coringas do valor esperado.
func Evaluate(a scenario.Assertion, r *Response, vars map[string]string, c Context) bool {
	expected := Render(a.Value, vars, c)
	var re *regexp.Regexp
	if a.Op == scenario.OpMatches {
		var err error
		if re, err = regexp.Compile(expected); err != nil {
			return false
		}
	}
	switch a.Source {
	case scenario.AssertStatus:
		ok := StatusMatches(r.Status, expected)
		if a.Op == scenario.OpNotEquals {
			return !ok
		}
		return ok
	case scenario.AssertBody:
		var v any = string(r.Body)
		if r.Body == nil {
			v = missing
		}
		return compare(a.Op, v, expected, re)
	case scenario.AssertHeader:
		var v any = missing
		if vals := r.Header.Values(a.Path); len(vals) > 0 {
			v = strings.Join(vals, ", ")
		}
		return compare(a.Op, v, expected, re)
	case scenario.AssertJSON:
		b, ok := r.body()
		switch a.Op {
		case scenario.OpCountMax:
			n, err := strconv.Atoi(strings.TrimSpace(expected))
			if err != nil {
				return false
			}
			if !ok {
				return true // sem corpo JSON não há itens
			}
			vals, wild := lookup(b, a.Path)
			return len(items(vals, wild)) <= n
		case scenario.OpUnique:
			if !ok {
				return true
			}
			vals, wild := lookup(b, a.Path)
			seen := map[string]bool{}
			for _, v := range items(vals, wild) {
				k := str(v)
				if seen[k] {
					return false
				}
				seen[k] = true
			}
			return true
		}
		if !ok {
			return a.Op == scenario.OpEmpty
		}
		vals, wild := lookup(b, a.Path)
		if !wild {
			return compare(a.Op, vals[0], expected, re)
		}
		for _, v := range vals {
			if !compare(a.Op, v, expected, re) {
				return false
			}
		}
		return true
	}
	return false
}

// Extract devolve o valor guardado (false se não veio).
func Extract(e scenario.Extract, r *Response) (string, bool) {
	var v any = missing
	if e.From == scenario.FromHeader {
		if h := r.Header.Get(e.Path); h != "" || len(r.Header.Values(e.Path)) > 0 {
			v = h
		}
	} else if b, ok := r.body(); ok {
		vals, _ := lookup(b, e.Path)
		if len(vals) > 0 {
			v = vals[0]
		}
	}
	switch v.(type) {
	case missingT, nil:
		return "", false
	}
	return str(v), true
}
