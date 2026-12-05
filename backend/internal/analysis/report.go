package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/patch"
)

// Content é o relatório que a IA devolve (formato garantido pelo JSON Schema abaixo).
type Content struct {
	Summary          string          `json:"summary"`
	ScoreExplanation string          `json:"scoreExplanation"`
	BreakingPoint    BreakingPoint   `json:"breakingPoint"`
	FaultFindings    []FaultFinding  `json:"faultFindings"`
	Causes           []string        `json:"causes"`
	Fixes            []Fix           `json:"fixes"`
	Regression       *RegressionPart `json:"regression,omitempty"`
}

type BreakingPoint struct {
	Found       bool   `json:"found"`
	Description string `json:"description"`
}

type FaultFinding struct {
	FaultID string `json:"faultId"`
	Finding string `json:"finding"`
}

type Fix struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// Com o código disponível: onde mudar e o trecho proposto ("" / 0 quando não se aplica).
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Code string `json:"code,omitempty"`
	URL  string `json:"url,omitempty"` // link para o arquivo no GitHub, no commit analisado
	// NewFile marca um arquivo citado que não existe no repositório (a criar).
	NewFile bool `json:"newFile,omitempty"`
	// Diff é a correção como patch (diff unificado, relativo à raiz da aplicação). Metric e
	// Expected dizem o que deve melhorar e quanto: é a métrica de um experimento A/B da correção.
	Diff     string `json:"diff,omitempty"`
	Metric   string `json:"metric,omitempty"`
	Expected string `json:"expected,omitempty"`
	// Applies diz se o patch se aplica ao commit analisado (git apply --check); nil = não
	// conferido (sem patch, ou sem git no backend). ApplyError traz o motivo quando não aplica.
	Applies    *bool  `json:"applies,omitempty"`
	ApplyError string `json:"applyError,omitempty"`
}

// CodeInfo diz qual versão do código a IA leu.
type CodeInfo struct {
	coderepo.Snapshot
	FilesRead []string `json:"filesRead"`
}

type RegressionPart struct {
	Verdict string   `json:"verdict"` // melhorou, igual, piorou
	Summary string   `json:"summary"`
	Items   []string `json:"items"`
}

// Report é o relatório salvo junto da execução.
type Report struct {
	Content        Content     `json:"content"`
	Provider       string      `json:"provider"`
	Usage          ai.Response `json:"usage"` // modelo que respondeu e tokens
	ReferenceRunID string      `json:"referenceRunId,omitempty"`
	Code           *CodeInfo   `json:"code,omitempty"`
	Score          int         `json:"score"` // nota no momento da análise
	CreatedAt      time.Time   `json:"createdAt"`
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func obj(props map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func arr(items map[string]any, desc string) map[string]any {
	return map[string]any{"type": "array", "items": items, "description": desc}
}

// Schema do relatório. A seção de regressão só existe quando há execução de referência.
func reportSchema(withRegression, withCode bool) map[string]any {
	fix := map[string]any{
		"title":  str("Correção em poucas palavras"),
		"detail": str("O que mudar e por quê, de forma concreta (configuração, código, infraestrutura)"),
	}
	fixRequired := []string{"title", "detail"}
	if withCode {
		fix["file"] = str("Arquivo a mudar (ou a criar), relativo à raiz do repositório, exatamente como aparece na árvore e nas ferramentas; vazio se a correção não é no código")
		fix["line"] = map[string]any{"type": "integer", "description": "Linha do ponto a mudar; 0 se não se aplica"}
		fix["code"] = str("Trecho de código ou configuração proposto (só o trecho alterado); vazio se não se aplica")
		fix["diff"] = str("A mesma correção como patch aplicável: diff unificado (linhas ---, +++ e @@), caminhos relativos à raiz do repositório com os prefixos a/ e b/, e pelo menos 3 linhas de contexto copiadas exatamente do arquivo; vazio se a correção não é uma mudança de arquivo do repositório")
		fix["metric"] = str("A métrica que esta correção deve melhorar, uma só: p50, p95, p99, avg, error_rate ou score; se for de um endpoint, diga qual (ex.: p95 de GET /pix-keys)")
		fix["expected"] = str("Quanto a métrica deve melhorar, com número e condição (ex.: p95 de 800 ms para menos de 300 ms com 200 req/s); é a hipótese que um experimento A/B vai conferir")
		fixRequired = append(fixRequired, "file", "line", "code", "diff", "metric", "expected")
	}
	props := map[string]any{
		"summary":          str("Resumo em 3 a 6 frases: o que foi testado, como a aplicação se comportou e o veredito."),
		"scoreExplanation": str("Por que a nota calculada ficou nesse valor, citando as falhas e os tempos de recuperação que mais pesaram."),
		"breakingPoint": obj(map[string]any{
			"found":       map[string]any{"type": "boolean", "description": "true se houve um ponto a partir do qual a aplicação deixou de cumprir os SLOs"},
			"description": str("Quando e em que condição quebrou (segundo, VUs, falha ativa, métrica que estourou). Se não quebrou, até onde foi testado sem quebrar."),
		}, "found", "description"),
		"faultFindings": arr(obj(map[string]any{
			"faultId": str("id da falha, igual ao do veredito"),
			"finding": str("Efeito observado durante e depois da falha, com números"),
		}, "faultId", "finding"), "Uma entrada por falha aplicada; vazio se não houve falhas."),
		"causes": arr(str(""), "Causas prováveis, da mais para a menos provável, cada uma apoiada em evidência da série."),
		"fixes":  arr(obj(fix, fixRequired...), "Sugestões de correção, da mais para a menos importante."),
	}
	required := []string{"summary", "scoreExplanation", "breakingPoint", "faultFindings", "causes", "fixes"}
	if withRegression {
		props["regression"] = obj(map[string]any{
			"verdict": map[string]any{"type": "string", "enum": []string{"melhorou", "igual", "piorou"}},
			"summary": str("Comparação com a execução de referência em 2 a 4 frases"),
			"items":   arr(str(""), "Diferenças relevantes, cada uma com os números das duas execuções"),
		}, "verdict", "summary", "items")
		required = append(required, "regression")
	}
	return obj(props, required...)
}

const baseInstructions = `Você é um engenheiro de confiabilidade (SRE) especialista em testes de carga e engenharia de caos.
Analisa execuções do app new-app-chaos: carga com k6 e/ou falhas injetadas no alvo (latência, perda de pacotes, estresse de CPU e memória, kill). O alvo é um container Docker (falhas com tc netem, um estressor e stop/start do container) ou um Deployment do Kubernetes (falhas com o Chaos Mesh; o kill apaga um ou todos os pods e o Deployment recria). O cenário diz qual é a plataforma. Só no Kubernetes há também falhas de IO (io_latency/io_fault, num volume do container), de DNS (dns_error: a resolução de nomes falha) e de HTTP (http_delay/http_abort nas requisições que chegam aos pods), e uma falha pode ser aplicada numa dependência do alvo (outro Deployment, ex.: o banco): na coluna "falha", tipo@namespace/deployment é a falha na dependência e tipo>namespace/deployment é a falha de rede só no caminho do alvo até ela. Nesses casos o alvo continua sendo quem recebe a carga, e o efeito medido é o que a falha da dependência causa nele. No modo "só caos" não há carga: uma sonda faz um GET por segundo num endpoint.

Como ler os dados:
- t é o segundo desde o início da execução. A coluna "falha" diz qual falha estava ativa naquele segundo.
- Latência e erro ficam vazios num segundo sem requisição concluída. "presa" > 0 significa usuários virtuais ativos e nenhuma resposta (alvo travado ou fora do ar); conte isso como indisponibilidade.
- "Resumo da execução inteira e por endpoint", quando vier, traz os percentis calculados pelo k6 sobre todas as requisições: "overall" cobre a execução toda e "steady" só as requisições iniciadas depois do aquecimento (warmupSeconds); "endpoints" são os números da janela estável por endpoint. Para dizer qual endpoint é lento ou falha, use esses números, e não a série por segundo (que mistura todos). No "Resumo numérico", p95MedianMs e p95MaxMs são a mediana e o máximo dos p95 de cada segundo, não o p95 da execução. openModel=true é carga por taxa de chegada (a vazão não depende da latência); com openModel=false a vazão cai quando a API fica lenta, então menos requisições não significa menos demanda. Se houver "warnings" (ex.: iterações descartadas), a execução não serve para comparação: diga isso. Com jornadas (cenário com "journeys"), cada iteração executa passos em sequência e "endpoints" são os passos, com "journey" e "step"; "checks" traz as conferências da resposta na janela estável (total, reprovadas e as que mais reprovaram, com a regra). Uma conferência reprovada conta como erro na taxa de erro mesmo com status 2xx: é a aplicação respondendo errado, não lenta. Uma extração que falha (o campo esperado não veio) interrompe a jornada e também conta como conferência reprovada. Com "auth" no cenário, cada usuário virtual faz login com um usuário da lista (as senhas não vêm para você) e manda o cabeçalho em todas as requisições; "login" no resumo conta os logins e os que falharam (um login que falha deixa o usuário virtual sem token, e os passos dele tendem a voltar 401). Um passo com "noAuth" vai sem o cabeçalho de propósito e um com "user" vai com o login de outro usuário (teste de acesso a recurso alheio, BOLA): nesses, 401, 403 ou 404 esperados são o comportamento correto, não falha.
- "Versão testada" diz quais imagens e qual commit rodaram. Ao comparar com a referência, confira se a versão mudou; se for a mesma, a diferença não vem do código. "mixed" significa pods com versões diferentes durante o teste.
- cpu_pct é do alvo (100 = 1 núcleo inteiro); mem_mb é a memória usada. No Kubernetes são a soma dos pods do Deployment, vindas do metrics-server, que atualiza a cada ~15 s (valores repetidos entre leituras são normais). pods_prontos/pods_total mostram quantos pods estavam prontos (pior momento do bloco).
- O veredito e a nota (0 a 100) foram calculados pelo app a partir dos SLOs do cenário, sem IA: cada falha vale 70% pelo tempo dentro dos SLOs enquanto ativa e 30% pela recuperação (cheia até 5 s, zero a partir de 60 s); com falhas, a linha de base pesa 20% e as falhas 80%. Explique a nota, não a recalcule nem a contradiga.
- Invariantes (veredito "invariants") são regras que o app conferiu durante a execução, sem tolerância: autenticação ("sem token nunca 2xx"), acesso a recurso de outro usuário (BOLA/IDOR), consistência do estado (limites, unicidade) e tratamento de erro. "violada" quer dizer que pelo menos uma resposta contrariou a regra; cada amostra ("samples") é a prova: os passos com método, caminho, status, começo da resposta e a conferência reprovada, o instante t, a fase (linha de base, durante a falha, recuperação ou fim) e a falha ativa. "inconclusiva" é falta de prova (o alvo não respondeu, 502/503/504, ou a preparação falhou), não aprovação. Uma invariante violada limita a nota a 69. Para cada invariante violada, diga quando e em que fase ela quebrou, o que a prova mostra e, se o código vier nas evidências, a causa provável com arquivo e linha (ex.: checagem e escrita sem trava, conferência de dono ausente). Uma violação que só aparece durante uma falha ou sob carga aponta para corrida, timeout tratado como sucesso ou estado parcial; diga isso como hipótese. As colunas inv_* da série são as avaliações por segundo.
- Quando vierem "Eventos do Kubernetes" e "Logs dos containers", o t de cada linha está na mesma escala da série (segundos desde o início). Cruze-os com a coluna "falha" e as métricas: diga o que o alvo e as dependências registraram durante cada falha (ex.: erro de conexão com o banco, pool esgotado, timeout, reinício, readiness falhando) e quanto tempo depois voltaram ao normal. Cite a linha ou o evento com o t. Linhas "[xN até t=...]" se repetiram N vezes. Quando vier "Telemetria da aplicação", use-a para explicar o porquê: heap e pausas de GC, threads, requisições recebidas (taxa, p95, 5xx), chamadas de saída, pool de conexões do banco (em uso, esperando conexão, tempo de espera), os traces com erro e lentos (os spans dizem onde o tempo foi gasto e qual exceção ocorreu) e o profiling (funções que mais consumiram CPU ou alocaram memória na execução inteira). Cite valores e o t. Diga quando uma métrica que ajudaria não existe. As séries de taxa e p95 do Prometheus chegam ~5 a 15 s atrasadas em relação à sonda, à série do k6 e à coluna "falha" (o histograma é registrado quando a requisição termina, e a taxa usa uma janela de 10 s): compare pelo formato e pela ordem dos eventos, não pelo segundo exato. O profiling já vem sem o custo do próprio agente de observabilidade. Os eventos do Kubernetes têm precisão de 1 s (o instante é truncado), então podem aparecer até ~1 s antes do que a série e os logs mostram; não trate essa diferença como atraso ou relógio errado. Se os logs não mostram nada durante uma falha, diga isso; não invente mensagens.

Regras:
- Responda em português do Brasil, direto, sem enrolação.
- Use só o que está nas evidências. Cite números e segundos. Quando algo for hipótese, diga que é hipótese.
- Nunca compare com execuções de outro cenário ou de outro alvo; só com a execução de referência ou o histórico do mesmo cenário que vierem nas evidências.`

const reportTask = `Escreva o relatório da execução analisada no formato pedido.`

const regressionTask = `Há uma execução de referência do mesmo cenário (marcada pelo usuário). Preencha também a seção "regression" comparando a execução analisada com ela. Se o cenário mudou entre as duas (carga, falhas ou SLOs), diga o que mudou e trate a comparação com cautela.`

// codeInstructions explica à IA como usar o código da aplicação.
func codeInstructions(b *coderepo.Browser) string {
	s := b.Snap
	where := s.Repo
	if s.Path != "" {
		where += " (subpasta " + s.Path + ")"
	}
	pinned := "Este é o topo do branch agora: a imagem testada não declara o commit, então o código pode ser diferente do que rodou. Diga isso quando uma conclusão depender de uma linha específica."
	if s.Pinned {
		pinned = "Este é o commit que estava implantado durante o teste (declarado pela imagem do alvo)."
	}
	return fmt.Sprintf(`

Código da aplicação testada: você tem acesso só de leitura ao repositório %s, branch %s, commit %s, pelas ferramentas list_dir, search_code e read_file. Os caminhos são relativos à raiz da aplicação. %s

Arquivos do repositório:
<arvore>
%s
</arvore>

Como investigar:
- Use a árvore acima para escolher o que abrir; não invente caminhos nem extensões (ex.: se existe application.yaml, não cite application.yml).
- Antes de concluir, abra com read_file pelo menos: o código que atende os endpoints testados (método e caminho do cenário), a configuração principal da aplicação (ex.: application.yaml/properties, .env de exemplo, config do servidor) e o arquivo de dependências (pom.xml, build.gradle, package.json, go.mod, requirements.txt), além de Dockerfile e compose se existirem.
- Procure o que explica o comportamento observado: threads e filas do servidor, pool de conexões e timeouts de banco ou de chamadas externas, retry e circuit breaker, cache, logs no caminho quente, limites de CPU e memória, healthcheck e tempo de partida.
- No máximo %d arquivos podem ser abertos; reler outro trecho do mesmo arquivo não conta.

Regras para citar código:
- Só cite um arquivo existente depois de abri-lo com read_file, com a linha que você viu. Se a configuração não está no arquivo, diga isso e aponte a linha onde ela entraria.
- Escreva o trecho proposto no formato e na linguagem do próprio arquivo (YAML num .yaml, properties num .properties, Java num .java).
- Antes de supor uma biblioteca ou recurso (ex.: Spring Boot Actuator, Resilience4j), confira no arquivo de dependências; se não estiver, inclua a dependência na sugestão.
- Para um arquivo que ainda não existe (ex.: Dockerfile), use o caminho onde ele deve ser criado, line 0, e diga que é um arquivo novo.
- Link de um arquivo no GitHub: %s (troque CAMINHO e N).`,
		where, s.Branch, s.Commit, pinned, b.Tree(), b.MaxReads, s.URL("CAMINHO", 0)+"#LN")
}

const codeReportTask = `Nas sugestões de correção, preencha file e line com o ponto exato no código (ou na configuração) e code com o trecho proposto.

Preencha também diff com a mesma correção como patch, porque ele será conferido com git apply e pode virar um pull request:
- Formato de diff unificado: "--- a/CAMINHO", "+++ b/CAMINHO" e blocos "@@ -linha,quantidade +linha,quantidade @@". Para arquivo novo, "--- /dev/null".
- As linhas de contexto e as linhas removidas têm que ser cópias exatas do arquivo que você abriu com read_file, com a mesma indentação. O número e a barra que o read_file mostra antes de cada linha não fazem parte do arquivo: não copie.
- Uma correção por patch, com o mínimo de linhas. Não inclua mudanças de formatação.
- Em metric e expected, diga a métrica que deve melhorar e quanto: é o que um experimento A/B vai medir depois.`

const codeChatTask = `Para perguntas sobre o código, use as ferramentas. Ao citar um arquivo, use um link markdown no formato [caminho:linha](link do GitHub).`

const chatInstructions = `

Agora você conversa com o usuário sobre a execução analisada. Responda à pergunta com base nas evidências, no relatório (se houver) e no histórico do mesmo cenário. Seja breve: parágrafos curtos e listas com "-" quando ajudar. Não use tabelas nem títulos. Se a pergunta não puder ser respondida com os dados, diga o que faltaria medir.`

// checkFix confere o arquivo citado numa correção: corrige o caminho quando a IA
// errou só a extensão ou a pasta, descarta linha fora do arquivo e não gera link
// para arquivo que não existe (marca como arquivo novo).
func checkFix(b *coderepo.Browser, f *Fix) {
	if strings.TrimSpace(f.File) == "" {
		f.File, f.Line, f.URL = "", 0, ""
		return
	}
	found, lines, ok := b.Locate(f.File)
	if !ok {
		f.NewFile, f.Line, f.URL = true, 0, ""
		return
	}
	f.File = found
	if f.Line < 0 || f.Line > lines {
		f.Line = 0
	}
	f.URL = b.Snap.URL(f.File, f.Line)
}

// Input reúne o que a análise precisa.
type Input struct {
	Current   RunData
	Reference *RunData          // execução de referência do mesmo cenário (nil se não houver ou se for a própria)
	History   []HistoryRow      // outras execuções do mesmo cenário (para o chat)
	Report    *Report           // relatório já salvo (para o chat)
	Code      *coderepo.Browser // código da aplicação (nil se o cenário não tem repositório)
}

// CodeTools são as ferramentas de leitura do código (listar, buscar, abrir) para a IA.
func CodeTools(b *coderepo.Browser) []ai.Tool {
	if b == nil {
		return nil
	}
	var out []ai.Tool
	for _, spec := range b.Specs() {
		name := spec.Name
		out = append(out, ai.Tool{Name: name, Description: spec.Description, Properties: spec.Properties, Required: spec.Required,
			Run: func(_ context.Context, in json.RawMessage) (string, error) { return b.Call(name, in) }})
	}
	return out
}

func evidence(in Input) string {
	var b strings.Builder
	b.WriteString("# Evidências\n\n")
	b.WriteString(Describe("Execução analisada", in.Current, MaxRows, DiagChars))
	if in.Reference != nil {
		b.WriteString("\n")
		// A referência vai mais resumida: o que importa é a comparação.
		b.WriteString(Describe("Execução de referência (mesmo cenário)", *in.Reference, 120, RefDiagChars))
	}
	if len(in.History) > 0 {
		fmt.Fprintf(&b, "\n## Histórico do mesmo cenário (mais recentes primeiro)\n```json\n%s\n```\n", jsonText(in.History))
	}
	if in.Report != nil {
		fmt.Fprintf(&b, "\n## Relatório já gerado para a execução analisada\n```json\n%s\n```\n", jsonText(in.Report.Content))
	}
	return b.String()
}

// Analyze gera o relatório sob demanda.
func Analyze(ctx context.Context, p ai.Provider, model string, in Input) (Report, error) {
	task := reportTask
	if in.Reference != nil {
		task += "\n" + regressionTask
	}
	system := baseInstructions
	if in.Code != nil {
		system += codeInstructions(in.Code)
		task += "\n" + codeReportTask
	}
	req := ai.Request{
		Model:     model,
		System:    system,
		Context:   evidence(in),
		Messages:  []ai.Message{{Role: "user", Content: task}},
		Schema:    reportSchema(in.Reference != nil, in.Code != nil),
		MaxTokens: 16000,
		Tools:     CodeTools(in.Code),
	}
	// O formato garante os campos, não o conteúdo: na Etapa 0b uma análise voltou com o resumo,
	// as causas e as correções vazios (só o ponto de quebra preenchido) e foi salva assim. Um
	// relatório sem resumo é refeito uma vez; se vier vazio de novo, nada é salvo.
	var resp ai.Response
	var c Content
	for attempt := 1; ; attempt++ {
		r, err := p.Generate(ctx, req)
		resp = addUsage(resp, r)
		if err != nil {
			return Report{}, err
		}
		c = Content{}
		if err := json.Unmarshal([]byte(r.Text), &c); err != nil {
			return Report{}, fmt.Errorf("a IA devolveu um relatório fora do formato: %w", err)
		}
		if strings.TrimSpace(c.Summary) != "" {
			break
		}
		if attempt == MaxAnalysisAttempts {
			return Report{}, fmt.Errorf("a IA devolveu um relatório sem resumo %d vezes seguidas; nada foi salvo, tente de novo", attempt)
		}
		log.Printf("análise: a IA devolveu um relatório sem resumo; pedindo de novo")
		// Repetir a mesma pergunta deu o mesmo relatório vazio (Etapa 0b, duas vezes seguidas):
		// a segunda leva o aviso do que faltou.
		req.Messages = []ai.Message{{Role: "user", Content: task + "\n\n" + emptyReportRetry}}
	}
	if in.Reference == nil {
		c.Regression = nil
	}
	rep := Report{Content: c, Provider: p.Info().ID, Usage: resp, Score: in.Current.Verdict.Score, CreatedAt: time.Now().UTC()}
	if in.Reference != nil {
		rep.ReferenceRunID = in.Reference.Run.ID
	}
	if in.Code != nil {
		rep.Code = &CodeInfo{Snapshot: in.Code.Snap, FilesRead: append([]string{}, in.Code.Read...)}
		for i := range rep.Content.Fixes {
			checkFix(in.Code, &rep.Content.Fixes[i])
			checkPatch(ctx, in.Code, &rep.Content.Fixes[i])
		}
	}
	return rep, nil
}

// emptyReportRetry vai junto da tarefa quando o primeiro relatório voltou vazio.
const emptyReportRetry = "Atenção: uma tentativa anterior devolveu o relatório só com o ponto de quebra, e com o resumo, a explicação da nota, as falhas, as causas e as correções vazios. Preencha todos os campos. Se a aplicação aguentou a falha, diga isso no resumo e explique a nota; as falhas aplicadas têm sempre uma entrada em faultFindings."

// MaxAnalysisAttempts é quantas vezes a análise é pedida quando a IA devolve o relatório vazio.
const MaxAnalysisAttempts = 2

// addUsage soma o consumo de duas chamadas (o modelo fica o da última).
func addUsage(a, b ai.Response) ai.Response {
	b.InputTokens += a.InputTokens
	b.OutputTokens += a.OutputTokens
	b.CacheReadTokens += a.CacheReadTokens
	b.ToolCalls += a.ToolCalls
	if b.Model == "" {
		b.Model = a.Model
	}
	return b
}

// Chat responde a última pergunta de history (que deve terminar com uma mensagem do usuário).
func Chat(ctx context.Context, p ai.Provider, model string, in Input, history []ai.Message) (string, ai.Response, error) {
	system := baseInstructions
	if in.Code != nil {
		system += codeInstructions(in.Code)
	}
	system += chatInstructions
	if in.Code != nil {
		system += "\n" + codeChatTask
	}
	resp, err := p.Generate(ctx, ai.Request{
		Model:     model,
		System:    system,
		Context:   evidence(in),
		Messages:  history,
		MaxTokens: 8000,
		Tools:     CodeTools(in.Code),
	})
	if err != nil {
		return "", resp, err
	}
	return strings.TrimSpace(resp.Text), resp, nil
}

// checkPatch confere se o patch de uma correção se aplica ao commit analisado. A sugestão vira
// "aplica" ou "não aplica" antes de alguém gastar tempo com ela.
func checkPatch(ctx context.Context, b *coderepo.Browser, f *Fix) {
	f.Applies, f.ApplyError = nil, ""
	f.Diff = strings.TrimSpace(f.Diff)
	if f.Diff == "" {
		return
	}
	f.Diff += "\n"
	no := false
	if _, err := patch.Parse(f.Diff); err != nil {
		f.Applies, f.ApplyError = &no, err.Error()
		return
	}
	err := patch.Check(ctx, b.Snap.Root, f.Diff)
	switch {
	case errors.Is(err, patch.ErrNoGit):
		f.ApplyError = err.Error() // não conferido: Applies fica nil
	case err != nil:
		f.Applies, f.ApplyError = &no, err.Error()
	default:
		yes := true
		f.Applies = &yes
	}
}

// CodeInstructions explica à IA o código da aplicação (para outros pacotes que pedem correções).
func CodeInstructions(b *coderepo.Browser) string { return codeInstructions(b) }

// PatchRules são as regras do patch de uma correção (diff unificado conferido com git apply).
const PatchRules = codeReportTask

// CheckFix confere o arquivo e a linha citados numa correção e o patch dela contra o commit lido.
func CheckFix(ctx context.Context, b *coderepo.Browser, f *Fix) {
	checkFix(b, f)
	checkPatch(ctx, b, f)
}
