package hypothesis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/analysis"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
)

// ErrNotConfirmed: só uma hipótese confirmada tem um sintoma para a correção resolver.
var ErrNotConfirmed = errors.New("só uma hipótese confirmada pode virar correção: rode o experimento antes")

// LastReproduced devolve a última execução que reproduziu o sintoma (a evidência da correção).
func (h Hypothesis) LastReproduced() (oracle.Evaluation, bool) {
	for i := len(h.Trials) - 1; i >= 0; i-- {
		if h.Trials[i].Reproduced {
			return h.Trials[i], true
		}
	}
	return oracle.Evaluation{}, false
}

const proposeInstructions = `Você é um engenheiro sênior. Uma suspeita sobre o código da aplicação foi CONFIRMADA por um experimento: o sintoma previsto apareceu em todas as execuções válidas, medido sem IA. Sua tarefa é escrever UMA correção mínima no código ou na configuração do repositório que faça esse sintoma sumir.

Depois, o app constrói a versão atual (A) e a corrigida (B), roda o MESMO experimento nas duas e aplica os MESMOS critérios: a correção só conta se o sintoma sumir em B. Então:
- Corrija a causa que o experimento exercita, não outra coisa. Não mude o teste, os critérios nem o contrato da API (rotas, códigos de status esperados, formato das respostas), a não ser que o defeito seja exatamente o status devolvido (ex.: uma rota que devolve 200 para o recurso de outro usuário e deveria devolver 403 ou 404).
- Prefira a menor mudança que resolve: um parâmetro de configuração, um índice, uma checagem de dono, um timeout. Nada de refatoração.
- A correção tem que compilar e passar nos testes do repositório: se mudar uma assinatura, ajuste quem a usa; se usar uma biblioteca, confira o arquivo de dependências.
- Abra com read_file os arquivos que vai mudar antes de escrever o patch.`

// proposeSchema é o formato da correção (o mesmo campo a campo de analysis.Fix).
func proposeSchema() map[string]any {
	return obj(map[string]any{
		"title":    str("A correção em poucas palavras"),
		"detail":   str("O que muda e por que isso faz o sintoma sumir, citando a causa no código"),
		"file":     str("Arquivo principal da mudança, relativo à raiz da aplicação, exatamente como aparece na árvore"),
		"line":     integer("Linha do ponto mudado; 0 para arquivo novo"),
		"code":     str("O trecho proposto (só a parte alterada)"),
		"diff":     str("A correção como patch aplicável: diff unificado (---, +++, @@), caminhos relativos à raiz da aplicação com os prefixos a/ e b/, pelo menos 3 linhas de contexto copiadas exatamente do arquivo"),
		"metric":   str("A métrica do critério principal da hipótese (ex.: p95, error_rate, checks_failed)"),
		"expected": str("O que deve acontecer em B, em termos dos critérios (ex.: p95 durante a falha f1 abaixo de 2000 ms; nenhuma conferência reprovada em Acesso alheio)"),
	})
}

// describeConfirmed é o contexto da correção: a suspeita, o plano, os critérios e o que foi medido.
func describeConfirmed(h Hypothesis, ev oracle.Evaluation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Hipótese confirmada (%s): %s\n\nSuspeita: %s\n\nPrevisão: %s\n", h.Axis, h.Title, h.Suspicion, h.Prediction)
	if len(h.Evidence) > 0 {
		b.WriteString("\nTrechos que levantaram a suspeita:\n")
		for _, e := range h.Evidence {
			fmt.Fprintf(&b, "- %s:%d\n", e.File, e.Line)
			if e.Snippet != "" {
				fmt.Fprintf(&b, "```\n%s\n```\n", e.Snippet)
			}
		}
	}
	plan, _ := json.MarshalIndent(h.Plan, "", "  ")
	fmt.Fprintf(&b, "\nExperimento (aplicado sobre o cenário base):\n```json\n%s\n```\n", plan)
	if h.Decision != nil {
		fmt.Fprintf(&b, "\nDecisão: %s (%s)\n", h.Decision.Outcome, h.Decision.Reason)
	}
	b.WriteString("\nO que os critérios mediram numa execução que reproduziu o sintoma:\n")
	for _, r := range ev.Results {
		m := "não medido"
		if r.Measured != nil {
			m = fmt.Sprintf("%.2f", *r.Measured)
		}
		fmt.Fprintf(&b, "- %s: medido %s", r.Text, m)
		if r.Note != "" {
			fmt.Fprintf(&b, " (%s)", r.Note)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// ProposeFix pede à IA uma correção para a hipótese confirmada, lendo o código do commit em
// que ela foi levantada. O patch é conferido contra esse commit (aplica ou não aplica).
func ProposeFix(ctx context.Context, p ai.Provider, model string, h Hypothesis, code *coderepo.Browser) (analysis.Fix, ai.Response, error) {
	ev, ok := h.LastReproduced()
	if h.Status != Confirmed || !ok {
		return analysis.Fix{}, ai.Response{}, ErrNotConfirmed
	}
	if code == nil {
		return analysis.Fix{}, ai.Response{}, errors.New("o cenário não tem o código da aplicação configurado")
	}
	req := ai.Request{
		Model:     model,
		System:    proposeInstructions + analysis.CodeInstructions(code),
		Context:   describeConfirmed(h, ev),
		Messages:  []ai.Message{{Role: "user", Content: "Escreva a correção no formato pedido.\n\n" + analysis.PatchRules}},
		Schema:    proposeSchema(),
		MaxTokens: 16000,
		Tools:     analysis.CodeTools(code),
	}
	r, err := p.Generate(ctx, req)
	if err != nil {
		return analysis.Fix{}, r, err
	}
	var f analysis.Fix
	if err := json.Unmarshal([]byte(r.Text), &f); err != nil {
		return f, r, fmt.Errorf("a IA devolveu a correção fora do formato: %w", err)
	}
	if strings.TrimSpace(f.Diff) == "" {
		return f, r, errors.New("a IA não escreveu um patch para a correção; tente de novo")
	}
	analysis.CheckFix(ctx, code, &f)
	return f, r, nil
}
