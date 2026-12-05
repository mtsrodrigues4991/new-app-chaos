package scenario

import (
	"fmt"
	"strings"
)

// Invariant é uma propriedade do alvo que precisa valer sempre, inclusive durante as falhas e
// sob carga: "sem token nunca 2xx", "um usuário nunca lê a chave de outro", "nenhuma conta
// passa do limite de chaves". O backend confere cada invariante de tempos em tempos durante a
// execução (em todos os modos, também no só caos) e, se pedido, uma vez no fim, depois que as
// falhas foram revertidas e a carga parou.
//
// Diferente de um SLO, a invariante não tem tolerância: uma única violação reprova a
// invariante e limita a nota (ver internal/verdict). Cada avaliação dá um de três resultados:
//   - aprovada: todos os passos responderam e todas as conferências passaram;
//   - violada: algum passo respondeu e uma conferência dele reprovou (a resposta é a prova);
//   - inconclusiva: o alvo não respondeu (sem resposta, 502, 503 ou 504), a preparação falhou
//     ou faltou um valor para os passos seguintes. Indisponibilidade é assunto dos SLOs; ela não
//     prova nem refuta a invariante.
type Invariant struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Kind        InvariantKind `json:"kind"`
	Description string        `json:"description,omitempty"` // o que se quer provar, em palavras
	When        InvariantWhen `json:"when,omitempty"`        // vazio = durante
	// EverySeconds é o intervalo entre as avaliações durante a execução (zero = DefaultInvariantEvery).
	EverySeconds int `json:"everySeconds,omitempty"`
	// Setup roda uma vez antes da primeira avaliação (ex.: um usuário cria a chave que o outro
	// vai tentar ler). O que ele guarda vale para os passos de Check. Se falhar, é tentado de
	// novo na avaliação seguinte, e a avaliação conta como inconclusiva.
	Setup []Step `json:"setup,omitempty"`
	// Check são os passos de cada avaliação, em ordem, com variáveis próprias da avaliação.
	Check []Step `json:"check"`
}

// InvariantKind é a categoria da invariante: só agrupa e explica no relatório.
type InvariantKind string

const (
	InvariantAuth        InvariantKind = "auth"        // autenticação: sem credencial válida, nada passa
	InvariantAccess      InvariantKind = "access"      // autorização por recurso (BOLA/IDOR): um usuário não alcança o que é de outro
	InvariantConsistency InvariantKind = "consistency" // estado coerente: limites, unicidade, saldos
	InvariantErrors      InvariantKind = "errors"      // tratamento de erro: entrada inválida não vira 5xx
	InvariantCustom      InvariantKind = "custom"
)

// InvariantKinds descreve as categorias, na ordem em que aparecem no editor.
var InvariantKinds = []struct {
	Kind  InvariantKind
	Label string
}{
	{InvariantAuth, "autenticação"},
	{InvariantAccess, "acesso a recurso de outro usuário"},
	{InvariantConsistency, "consistência do estado"},
	{InvariantErrors, "tratamento de erro"},
	{InvariantCustom, "outra"},
}

// Label devolve a categoria em português.
func (k InvariantKind) Label() string {
	for _, it := range InvariantKinds {
		if it.Kind == k {
			return it.Label
		}
	}
	return string(k)
}

// InvariantWhen diz quando a invariante é conferida.
type InvariantWhen string

const (
	WhenDuring InvariantWhen = "during" // a cada EverySeconds, do início ao fim da execução
	WhenEnd    InvariantWhen = "end"    // uma vez no fim, com as falhas revertidas e a carga parada
	WhenBoth   InvariantWhen = "both"   // as duas coisas
)

const (
	// DefaultInvariantEvery é o intervalo padrão entre avaliações, em segundos.
	DefaultInvariantEvery = 2
	// MaxInvariants limita as invariantes de um cenário.
	MaxInvariants = 20
	// MaxInvariantSteps limita os passos (preparação + avaliação) de uma invariante.
	MaxInvariantSteps = 10
	// MinInvariantEvaluations é o mínimo de avaliações aprovadas para uma invariante conferida
	// durante a execução, sem violação, ser dada como mantida (poucas respostas não provam nada).
	MinInvariantEvaluations = 3
)

// EffectiveWhen trata vazio como durante.
func (i Invariant) EffectiveWhen() InvariantWhen {
	if i.When == "" {
		return WhenDuring
	}
	return i.When
}

// During diz se a invariante é conferida durante a execução.
func (i Invariant) During() bool { w := i.EffectiveWhen(); return w == WhenDuring || w == WhenBoth }

// AtEnd diz se a invariante é conferida no fim da execução.
func (i Invariant) AtEnd() bool { w := i.EffectiveWhen(); return w == WhenEnd || w == WhenBoth }

// Every devolve o intervalo entre avaliações, em segundos.
func (i Invariant) Every() int {
	if i.EverySeconds <= 0 {
		return DefaultInvariantEvery
	}
	return i.EverySeconds
}

// Title é o nome, ou um nome derivado do id.
func (i Invariant) Title() string {
	if strings.TrimSpace(i.Name) != "" {
		return i.Name
	}
	return "invariante " + i.ID
}

func validateInvariants(invs []Invariant, auth *Auth, duration int) []string {
	var errs []string
	if len(invs) > MaxInvariants {
		errs = append(errs, fmt.Sprintf("no máximo %d invariantes por cenário", MaxInvariants))
	}
	ids := map[string]bool{}
	for n, inv := range invs {
		in := fmt.Sprintf("invariante %d", n+1)
		if strings.TrimSpace(inv.Name) != "" {
			in = fmt.Sprintf("invariante %q", inv.Name)
		}
		if strings.TrimSpace(inv.ID) == "" {
			errs = append(errs, in+": sem id")
		} else if ids[inv.ID] {
			errs = append(errs, fmt.Sprintf("%s: id repetido %q", in, inv.ID))
		}
		ids[inv.ID] = true
		if strings.TrimSpace(inv.Name) == "" {
			errs = append(errs, in+": dê um nome (ele aparece no veredito)")
		}
		switch inv.Kind {
		case InvariantAuth, InvariantAccess, InvariantConsistency, InvariantErrors, InvariantCustom:
		default:
			errs = append(errs, fmt.Sprintf("%s: categoria desconhecida %q", in, inv.Kind))
		}
		switch inv.EffectiveWhen() {
		case WhenDuring, WhenEnd, WhenBoth:
		default:
			errs = append(errs, fmt.Sprintf("%s: quando conferir desconhecido %q", in, inv.When))
		}
		if inv.EverySeconds < 0 || inv.EverySeconds > 300 {
			errs = append(errs, in+": intervalo entre avaliações deve estar entre 1 s e 300 s")
		} else if inv.During() && inv.Every()*MinInvariantEvaluations > duration {
			errs = append(errs, fmt.Sprintf("%s: com avaliações a cada %d s, a execução precisa de pelo menos %d s para ter %d avaliações", in, inv.Every(), inv.Every()*MinInvariantEvaluations, MinInvariantEvaluations))
		}
		if len(inv.Check) == 0 {
			errs = append(errs, in+": adicione pelo menos um passo de avaliação")
		}
		if len(inv.Setup)+len(inv.Check) > MaxInvariantSteps {
			errs = append(errs, fmt.Sprintf("%s: no máximo %d passos (preparação + avaliação)", in, MaxInvariantSteps))
		}
		asserts := 0
		for _, st := range append(append([]Step{}, inv.Setup...), inv.Check...) {
			if st.Once {
				errs = append(errs, in+": \"só na primeira iteração\" não vale em invariantes (use a preparação)")
				break
			}
		}
		for _, st := range inv.Check {
			asserts += len(st.Asserts)
		}
		if len(inv.Check) > 0 && asserts == 0 {
			errs = append(errs, in+": a avaliação precisa de pelo menos uma conferência (é ela que prova a invariante)")
		}
		errs = append(errs, validateUsers(in, append(append([]Step{}, inv.Setup...), inv.Check...), auth)...)
		var defined map[string]bool
		if auth != nil {
			defined = auth.vars()
		}
		steps := append(append([]Step{}, inv.Setup...), inv.Check...)
		errs = append(errs, validateSteps(in, steps, defined)...)
	}
	return errs
}
