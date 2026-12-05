package scenario

import (
	"fmt"
	"sort"
	"strings"
)

// Catalog é o catálogo de rotas do alvo, importado de um documento OpenAPI. Fica salvo no
// cenário e serve para medir a cobertura: quais rotas o cenário exercita e com quais respostas.
type Catalog struct {
	Title   string `json:"title"`
	Version string `json:"version,omitempty"`
	// Source diz de onde veio (nome do arquivo ou caminho buscado no alvo).
	Source     string      `json:"source,omitempty"`
	Operations []Operation `json:"operations"`
}

// Operation é uma rota do catálogo (método + caminho com {parâmetros}).
type Operation struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	ID      string `json:"id,omitempty"`
	Summary string `json:"summary,omitempty"`
	Tag     string `json:"tag,omitempty"`
	// Responses são os códigos documentados ("200", "404", "4XX", "default").
	Responses []string `json:"responses,omitempty"`
	// Secured: a rota pede autenticação (segurança da operação ou a global do documento).
	Secured bool    `json:"secured,omitempty"`
	Params  []Param `json:"params,omitempty"`
	HasBody bool    `json:"hasBody,omitempty"`
}

// Param é um parâmetro de caminho, query ou cabeçalho da rota.
type Param struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required,omitempty"`
}

// MaxCatalogOperations limita o catálogo salvo no cenário.
const MaxCatalogOperations = 2000

func validateCatalog(c *Catalog) []string {
	var errs []string
	if len(c.Operations) > MaxCatalogOperations {
		errs = append(errs, fmt.Sprintf("catálogo: no máximo %d rotas", MaxCatalogOperations))
	}
	for i, op := range c.Operations {
		if !validMethod(op.Method) || !strings.HasPrefix(op.Path, "/") {
			errs = append(errs, fmt.Sprintf("catálogo: rota %d inválida (%s %s)", i+1, op.Method, op.Path))
			break
		}
	}
	return errs
}

// Coverage é a cobertura do catálogo pelo cenário.
type Coverage struct {
	Operations int `json:"operations"`
	Covered    int `json:"covered"`
	// Pct: rotas exercitadas por pelo menos um passo (ou endpoint), em %.
	Pct float64 `json:"pct"`
	// Secured, SecuredNoAuth e SecuredOtherUser contam as rotas com autenticação e quantas delas
	// o cenário confere sem login e com o login de outro usuário.
	Secured          int                 `json:"secured"`
	SecuredNoAuth    int                 `json:"securedNoAuth"`
	SecuredOtherUser int                 `json:"securedOtherUser"`
	Items            []OperationCoverage `json:"items"`
	// Outside são requisições do cenário que não casam com nenhuma rota do catálogo.
	Outside []string `json:"outside,omitempty"`
}

// OperationCoverage é a cobertura de uma rota.
type OperationCoverage struct {
	Operation
	// Steps são os passos (ou endpoints) que chamam a rota.
	Steps []string `json:"steps,omitempty"`
	// Checked são os códigos de status que algum passo confere nesta rota ("2xx" quando o passo
	// usa o critério padrão de sucesso).
	Checked []string `json:"checked,omitempty"`
	// Unchecked são os códigos documentados que nenhum passo confere.
	Unchecked []string `json:"unchecked,omitempty"`
	NoAuth    bool     `json:"noAuth,omitempty"`
	OtherUser bool     `json:"otherUser,omitempty"`
}

// CoverageOf mede a cobertura do catálogo pelo cenário (nil sem catálogo).
func (s Scenario) CoverageOf() *Coverage {
	if s.Catalog == nil {
		return nil
	}
	cov := &Coverage{Operations: len(s.Catalog.Operations), Items: make([]OperationCoverage, len(s.Catalog.Operations))}
	for i, op := range s.Catalog.Operations {
		cov.Items[i] = OperationCoverage{Operation: op}
	}
	type call struct {
		method, path, label string
		noAuth, other       bool
		codes               []string
	}
	var calls []call
	if s.UsesJourneys() {
		for _, j := range s.Journeys {
			for _, st := range j.Steps {
				var codes []string
				for _, a := range st.Asserts {
					if a.Source == AssertStatus {
						for _, c := range strings.Split(a.Value, ",") {
							codes = append(codes, strings.ToLower(strings.TrimSpace(c)))
						}
					}
				}
				if len(codes) == 0 {
					codes = []string{"2xx"}
				}
				calls = append(calls, call{st.Method, st.Path, j.Name + " › " + st.Name, st.NoAuth, st.User != "", codes})
			}
		}
	} else {
		for _, e := range s.Endpoints {
			m := strings.ToUpper(e.Method)
			calls = append(calls, call{m, e.Path, m + " " + e.Path, false, false, []string{"2xx"}})
		}
	}
	if s.Auth != nil {
		// O login também exercita a rota dele.
		l := s.Auth.Login
		var codes []string
		for _, a := range l.Asserts {
			if a.Source == AssertStatus {
				codes = append(codes, strings.Split(a.Value, ",")...)
			}
		}
		if len(codes) == 0 {
			codes = []string{"2xx"}
		}
		calls = append(calls, call{l.Method, l.Path, "login dos usuários virtuais", false, false, codes})
	}
	for _, c := range calls {
		i := matchOperation(s.Catalog.Operations, strings.ToUpper(c.method), c.path)
		if i < 0 {
			cov.Outside = append(cov.Outside, c.label)
			continue
		}
		it := &cov.Items[i]
		it.Steps = append(it.Steps, c.label)
		it.NoAuth = it.NoAuth || c.noAuth
		it.OtherUser = it.OtherUser || c.other
		for _, code := range c.codes {
			if code != "" && !contains(it.Checked, code) {
				it.Checked = append(it.Checked, code)
			}
		}
	}
	for i := range cov.Items {
		it := &cov.Items[i]
		sort.Strings(it.Checked)
		for _, r := range it.Responses {
			if !codeChecked(r, it.Checked) {
				it.Unchecked = append(it.Unchecked, r)
			}
		}
		if len(it.Steps) > 0 {
			cov.Covered++
		}
		if it.Secured {
			cov.Secured++
			if it.NoAuth {
				cov.SecuredNoAuth++
			}
			if it.OtherUser {
				cov.SecuredOtherUser++
			}
		}
	}
	if cov.Operations > 0 {
		cov.Pct = float64(int(float64(cov.Covered)/float64(cov.Operations)*10000+0.5)) / 100
	}
	return cov
}

// codeChecked diz se um código documentado ("404", "4XX", "default") é conferido por algum
// código do cenário ("404", "4xx", "2xx").
func codeChecked(doc string, checked []string) bool {
	d := strings.ToLower(doc)
	for _, c := range checked {
		switch {
		case c == d:
			return true
		case len(c) == 3 && strings.HasSuffix(c, "xx") && len(d) == 3 && d[0] == c[0]:
			return true
		case len(d) == 3 && strings.HasSuffix(d, "xx") && len(c) == 3 && d[0] == c[0]:
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// matchOperation acha a rota do catálogo para uma requisição do cenário. A query sai; {param}
// do catálogo casa com qualquer trecho, e um trecho que é só coringa ({{id}}) casa só com
// parâmetro. Entre várias, ganha a com mais trechos literais (/itens/novo antes de /itens/{id}).
// O caminho da requisição pode ter um prefixo a mais (URL base com contexto, ex.: /app/api/...).
func matchOperation(ops []Operation, method, path string) int {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	req := splitPath(path)
	best, bestScore := -1, -1
	for i, op := range ops {
		if strings.ToUpper(op.Method) != method {
			continue
		}
		tpl := splitPath(op.Path)
		if len(tpl) > len(req) || (len(tpl) == 0 && len(req) > 0) {
			continue
		}
		// Prefixo a mais: compara o fim.
		seg := req[len(req)-len(tpl):]
		score, ok := 0, true
		for k, t := range tpl {
			r := seg[k]
			isParam := strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}")
			onlyVar := strings.HasPrefix(r, "{{") && strings.HasSuffix(r, "}}") && strings.Count(r, "{{") == 1
			switch {
			case isParam:
			case onlyVar || r != t:
				ok = false
			default:
				score++
			}
			if !ok {
				break
			}
		}
		// Um prefixo a mais conta menos que o caminho exato.
		if ok && len(tpl) == len(req) {
			score += 1000
		}
		if ok && score > bestScore {
			best, bestScore = i, score
		}
	}
	return best
}

func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return []string{}
	}
	return strings.Split(p, "/")
}
