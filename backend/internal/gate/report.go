package gate

import (
	"fmt"
	"strings"
)

var decisionText = map[Decision]string{
	Approved: "✅ **Aprovado**",
	Blocked:  "⛔ **Barrado**",
	NoResult: "⚠️ **Sem decisão**",
}

var stageText = map[string]string{
	"building": "construindo as imagens", "deploying": "subindo as cópias", "testing": "medindo",
	"done": "terminado", "failed": "falhou", "skipped": "pulado",
}

// DecisionText é a decisão para pessoas (com o emoji).
func DecisionText(d Decision) string {
	if t, ok := decisionText[d]; ok {
		return t
	}
	return "⏳ **Em andamento**"
}

func short(ref string) string {
	if len(ref) == 40 {
		return ref[:12]
	}
	return ref
}

// Markdown é o relatório do gate: vai no comentário do PR e no resumo do job do CI.
func Markdown(g Gate, appURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Gate de release do new-app-chaos: %s\n\n", DecisionText(g.Decision))
	fmt.Fprintf(&b, "Candidata `%s` comparada com a referência `%s` (%s), as duas construídas pelo mesmo pipeline e medidas em cópias recém-criadas, em execuções intercaladas. A decisão é uma regra estatística fixa, **sem IA**.\n\n", short(g.Head), short(g.Base), g.Repo)
	if g.Status != Done {
		fmt.Fprintf(&b, "Em andamento: %s.\n", stageText[string(g.Stage)])
	}
	if g.Error != "" {
		fmt.Fprintf(&b, "**O gate não chegou a uma decisão:** %s\n\n", g.Error)
	}
	if len(g.Results) > 0 {
		b.WriteString("| Cenário | Métrica | Referência (mediana) | Candidata (mediana) | Diferença | Decisão |\n|---|---|---|---|---|---|\n")
		for _, r := range g.Results {
			if r.Primary == nil {
				st := stageText[string(r.Stage)]
				if st == "" {
					st = "na fila"
				}
				fmt.Fprintf(&b, "| %s | %s | | | | %s |\n", r.Name, MetricLabel(r.Metric), orDash(DecisionText(r.Decision), r.Decision == "", st))
				continue
			}
			p := r.Primary
			fmt.Fprintf(&b, "| %s | %s | %.2f | %.2f | %+.1f%% | %s |\n", r.Name, MetricLabel(r.Metric), p.MedianA, p.MedianB, p.DiffPct, DecisionText(r.Decision))
		}
		b.WriteString("\n")
		for _, r := range g.Results {
			if len(r.Reasons) == 0 && r.Note == "" && len(r.Preexisting) == 0 {
				continue
			}
			fmt.Fprintf(&b, "**%s**\n", r.Name)
			for _, why := range r.Reasons {
				fmt.Fprintf(&b, "- %s\n", why)
			}
			for _, c := range r.Preexisting {
				fmt.Fprintf(&b, "- o SLO \"%s\" já reprovava na referência (%d de %d execuções) e reprova na candidata (%d de %d): não barra, mas não está bom\n", c.Name, c.RunsA-c.PassA, c.RunsA, c.RunsB-c.PassB, c.RunsB)
			}
			if r.Note != "" {
				fmt.Fprintf(&b, "- %s\n", r.Note)
			}
			if appURL != "" && r.ExperimentID != "" {
				fmt.Fprintf(&b, "- experimento: %s/#/experimentos/%s\n", strings.TrimRight(appURL, "/"), r.ExperimentID)
			}
			b.WriteString("\n")
		}
	}
	if appURL != "" {
		fmt.Fprintf(&b, "Detalhes: %s/#/gates/%s\n", strings.TrimRight(appURL, "/"), g.ID)
	}
	return b.String()
}

func orDash(s string, empty bool, alt string) string {
	if empty {
		return alt
	}
	return s
}
