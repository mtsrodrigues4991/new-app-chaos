package hypothesis

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/analysis"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/verdict"
)

// GenInput é o que a IA recebe para levantar hipóteses.
type GenInput struct {
	Scenario scenario.Scenario
	Code     *coderepo.Browser
	// Dependencies são os Deployments que podem receber falhas (Kubernetes; vazio no Docker).
	Dependencies []scenario.Dependency
	// Baseline é uma execução terminada do cenário, para calibrar os limites (nil = nenhuma).
	Baseline *experiment.RunData
	// Previous são as hipóteses já levantadas para o cenário (para não repetir).
	Previous []Hypothesis
}

// Limites da geração.
const (
	MinHypotheses = 3
	MaxHypotheses = 6
	// MaxGenAttempts: uma resposta sem nenhuma hipótese é pedida de novo uma vez.
	MaxGenAttempts = 2
)

// Formato da resposta da IA. Mapas viram listas de {name, value} (o formato estrito não aceita
// chaves livres) e tudo é obrigatório, com vazio quando não se aplica.
type wireKV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type wireStep struct {
	Name    string   `json:"name"`
	Method  string   `json:"method"`
	Path    string   `json:"path"`
	Body    string   `json:"body"`
	Headers []wireKV `json:"headers"`
	Once    bool     `json:"once"`
	User    string   `json:"user"`
	NoAuth  bool     `json:"noAuth"`
	Set     []wireKV `json:"set"`
	Extract []struct {
		Name string `json:"name"`
		From string `json:"from"`
		Path string `json:"path"`
	} `json:"extract"`
	Asserts []struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Path   string `json:"path"`
		Op     string `json:"op"`
		Value  string `json:"value"`
	} `json:"asserts"`
}

type wireJourney struct {
	Name   string     `json:"name"`
	Weight int        `json:"weight"`
	Steps  []wireStep `json:"steps"`
}

type wireInvariant struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	Description  string     `json:"description"`
	When         string     `json:"when"`
	EverySeconds int        `json:"everySeconds"`
	Setup        []wireStep `json:"setup"`
	Check        []wireStep `json:"check"`
}

type wireFault struct {
	ID                   string   `json:"id"`
	Type                 string   `json:"type"`
	StartSeconds         int      `json:"startSeconds"`
	DurationSeconds      int      `json:"durationSeconds"`
	Params               []wireKV `json:"params"`
	DependencyNamespace  string   `json:"dependencyNamespace"`
	DependencyDeployment string   `json:"dependencyDeployment"`
	LinkOnly             bool     `json:"linkOnly"`
}

type wirePlan struct {
	Mode    string `json:"mode"`
	Profile struct {
		Type            string `json:"type"`
		Rate            int    `json:"rate"`
		VUs             int    `json:"vus"`
		DurationSeconds int    `json:"durationSeconds"`
		WarmupSeconds   int    `json:"warmupSeconds"`
	} `json:"profile"`
	Keep        []string           `json:"keep"`
	Users       []wireKV           `json:"users"`
	UsersPerRun int                `json:"usersPerRun"`
	Journeys    []wireJourney      `json:"journeys"`
	Invariants  []wireInvariant    `json:"invariants"`
	Faults      []wireFault        `json:"faults"`
	ProbePath   string             `json:"probePath"`
	Criteria    []oracle.Criterion `json:"criteria"`
	Repetitions int                `json:"repetitions"`
}

type wireHypothesis struct {
	Axis       string `json:"axis"`
	Title      string `json:"title"`
	Suspicion  string `json:"suspicion"`
	Prediction string `json:"prediction"`
	Evidence   []struct {
		File    string `json:"file"`
		Line    int    `json:"line"`
		Snippet string `json:"snippet"`
	} `json:"evidence"`
	Plan wirePlan `json:"plan"`
}

type wireResult struct {
	Overview   string           `json:"overview"`
	Hypotheses []wireHypothesis `json:"hypotheses"`
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "enum": vals, "description": desc}
}
func obj(props map[string]any) map[string]any {
	req := make([]string, 0, len(props))
	for k := range props {
		req = append(req, k)
	}
	sort.Strings(req)
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}
func arr(items map[string]any, desc string) map[string]any {
	return map[string]any{"type": "array", "items": items, "description": desc}
}

func faultTypes(sc scenario.Scenario) []string {
	var out []string
	for t := range scenario.FaultDefaults {
		if t.KubernetesOnly() && sc.Target.EffectivePlatform() != scenario.PlatformKubernetes {
			continue
		}
		out = append(out, string(t))
	}
	sort.Strings(out)
	return out
}

func metricNames() []string {
	var out []string
	for m := range oracle.Metrics() {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func genSchema(sc scenario.Scenario) map[string]any {
	kv := obj(map[string]any{"name": str(""), "value": str("")})
	step := obj(map[string]any{
		"name":    str("Nome curto do passo"),
		"method":  enum("", "GET", "POST", "PUT", "PATCH", "DELETE"),
		"path":    str("Caminho começando com /, com coringas {{variavel}} ou {{$gerador}}"),
		"body":    str("Corpo (JSON como texto), vazio se não há"),
		"headers": arr(kv, "Cabeçalhos; vazio se não há"),
		"once":    boolean("true para rodar só na primeira iteração de cada usuário virtual"),
		"user":    str("\"Entrar como\": nome de um usuário do login do cenário ou de plan.users; o passo vai com o token dele em vez do token do usuário virtual (teste de acesso a recurso de outra pessoa). Vazio = o usuário virtual"),
		"noAuth":  boolean("true manda o passo SEM o cabeçalho de login (teste de rota que deveria exigir token)"),
		"set":     arr(kv, "Variáveis definidas antes da requisição, com coringas"),
		"extract": arr(obj(map[string]any{"name": str("variável"), "from": enum("", "json", "header"), "path": str("campo do JSON (id, dados.itens[0].id) ou nome do cabeçalho")}), "O que guardar da resposta"),
		"asserts": arr(obj(map[string]any{
			"name":   str("Nome curto da conferência"),
			"source": enum("", "status", "json", "body", "header"),
			"path":   str("Campo do JSON ou nome do cabeçalho; vazio para status e body"),
			"op":     enum("", "equals", "contains", "matches", "not_empty", "empty", "exists"),
			"value":  str("Valor esperado (status: lista \"403,404\" ou classe \"4xx\")"),
		}), "Conferências do comportamento CORRETO: reprovam quando a suspeita é verdadeira"),
	})
	fault := obj(map[string]any{
		"id":                   str("Id curto da falha, citado nos critérios (ex.: f1)"),
		"type":                 enum("Tipo da falha", faultTypes(sc)...),
		"startSeconds":         integer("Início, em segundos desde o começo da execução (depois do aquecimento)"),
		"durationSeconds":      integer("Duração em segundos"),
		"params":               arr(kv, "Parâmetros da falha (nomes do krkn/Chaos Mesh); vazio usa os padrões"),
		"dependencyNamespace":  str("Namespace da dependência onde aplicar a falha; vazio = no próprio alvo"),
		"dependencyDeployment": str("Deployment da dependência; vazio = no próprio alvo"),
		"linkOnly":             boolean("Só latency/packet_loss: true aplica a falha no alvo, só no tráfego que vai para a dependência"),
	})
	crit := obj(map[string]any{
		"metric":  enum("Métrica", metricNames()...),
		"scope":   enum("Trecho: steady (janela estável do k6), fault (enquanto a falha esteve ativa; recovery_seconds é o depois), run (execução inteira)", "steady", "fault", "run"),
		"fault":   str("Id da falha (scope fault); vazio nos outros"),
		"request": str("Scope steady: \"MÉTODO /caminho\" exatamente como no cenário do experimento, \"Jornada › Passo\", ou o nome de uma jornada (só checks_failed/checks_failed_pct). Em invariant_violations (scope run ou fault): o id ou o nome da invariante. Vazio = todas"),
		"op":      enum("Comparação", "gt", "gte", "lt", "lte"),
		"value":   map[string]any{"type": "number", "description": "Limite (ms, %, segundos ou contagem)"},
	})
	inv := obj(map[string]any{
		"id":           str("Id curto da invariante, citado no critério invariant_violations (ex.: i1)"),
		"name":         str("A regra em poucas palavras (ex.: \"maria não lê a chave do joão\")"),
		"kind":         enum("Categoria", "auth", "access", "consistency", "errors", "custom"),
		"description":  str("O que se quer provar, em uma frase"),
		"when":         enum("during: a cada everySeconds durante a execução; end: uma vez no fim; both: as duas", "during", "end", "both"),
		"everySeconds": integer("Intervalo entre avaliações (2 a 5); 0 = o padrão"),
		"setup":        arr(step, "Passos que rodam uma vez antes (ex.: o dono cria o recurso que o outro vai tentar ler); o que extraem vale no check"),
		"check":        arr(step, "Passos de cada avaliação, com as conferências do comportamento CORRETO: uma conferência reprovada é uma violação"),
	})
	plan := obj(map[string]any{
		"mode": enum("load (só carga), chaos (só falhas, com sonda) ou both", "load", "chaos", "both"),
		"profile": obj(map[string]any{
			"type":            enum("Formato da carga", "ramp", "plateau", "spike"),
			"rate":            integer("Requisições (ou jornadas) por segundo no pico; sempre > 0 (taxa de chegada)"),
			"vus":             integer("VUs pré-alocados: taxa × tempo de resposta esperado em segundos, com folga"),
			"durationSeconds": integer("Duração da execução (60 a 300 s na maioria dos casos)"),
			"warmupSeconds":   integer("Aquecimento fora da janela estável (10 a 20 s)"),
		}),
		"users":       arr(kv, "Usuários do alvo (name = usuário, value = senha) acrescentados ao login só para o \"entrar como\"; use os de teste que o código ou o seed mostram. Vazio se não precisa"),
		"usersPerRun": integer("Com login no cenário: quantos usuários da lista cada execução usa, andando para a próxima faixa a cada execução (contas novas sempre). Use quando o sintoma depende de estado que se esgota (limite de chaves por conta, cadastro único); os usuários virtuais se repartem entre eles (ex.: 40 VUs e 5 usuários = 8 por conta, para concorrência na mesma conta). 0 = o do cenário"),
		"keep":        arr(str(""), "Requisições do cenário base mantidas: \"MÉTODO /caminho\" de um endpoint ou o nome de uma jornada; vazio = todas"),
		"journeys":    arr(obj(map[string]any{"name": str("Nome da jornada"), "weight": integer("Peso relativo"), "steps": arr(step, "Passos em ordem")}), "Jornadas novas, só deste experimento"),
		"invariants":  arr(inv, "Invariantes só deste experimento: regras conferidas por um cliente próprio durante a carga e as falhas, com prova; vazio se não precisa"),
		"faults":      arr(fault, "Falhas do experimento (uma por vez, sem sobreposição); vazio = nenhuma"),
		"probePath":   str("Endpoint da sonda no modo chaos (ex.: /actuator/health); vazio = o do cenário"),
		"criteria":    arr(crit, "O sintoma: a suspeita se confirma numa execução quando TODOS os critérios valem"),
		"repetitions": integer("Execuções válidas que decidem (2 ou 3)"),
	})
	h := obj(map[string]any{
		"axis":       enum("Eixo", string(Performance), string(Resilience), string(Security)),
		"title":      str("A suspeita em poucas palavras (ex.: \"Pool do banco pequeno para 300 req/s\")"),
		"suspicion":  str("O que no código levanta a suspeita e por quê, em 2 a 4 frases, citando arquivo e linha"),
		"prediction": str("O que deve acontecer no experimento se a suspeita for verdadeira, com números (é o que os critérios medem)"),
		"evidence":   arr(obj(map[string]any{"file": str("Arquivo relativo à raiz, como nas ferramentas"), "line": integer("Linha que você viu com read_file"), "snippet": str("Trecho curto copiado do arquivo")}), "Trechos do código que sustentam a suspeita"),
		"plan":       plan,
	})
	return obj(map[string]any{
		"overview":   str("Visão geral em 3 a 5 frases: como a aplicação está montada e onde estão os riscos"),
		"hypotheses": arr(h, fmt.Sprintf("De %d a %d suspeitas, da mais para a menos importante, cobrindo os três eixos quando o código der motivo", MinHypotheses, MaxHypotheses)),
	})
}

const genInstructions = `Você é um engenheiro sênior de confiabilidade (SRE) e de segurança de aplicações. Trabalha no new-app-chaos, um "motor de prova": a IA lê o código e levanta SUSPEITAS, e cada suspeita vira um EXPERIMENTO executável que roda contra o alvo de verdade (carga com k6, falhas injetadas e conferências das respostas). Quem confirma ou refuta é o experimento, por uma regra sem IA, então o seu trabalho é escrever suspeitas que um experimento consiga provar ou derrubar.

Três eixos:
- performance: o que fica lento ou caro sob carga. Ex.: consulta N+1, pool de conexões ou de threads pequeno para a taxa, lock ou synchronized no caminho quente, consulta sem índice, serialização cara, log síncrono no caminho quente, cache ausente.
- resilience: o que se comporta mal quando uma dependência falha ou fica lenta. Ex.: chamada sem timeout (a requisição espera a dependência inteira), pool sem connectionTimeout, retry sem limite ou sem backoff, ausência de circuit breaker, healthcheck que não olha a dependência, partida lenta depois de um kill.
- security: o que responde o que não devia, provado com requisições normais da própria API. Ex.: rota sem checagem de dono (um usuário lê ou altera recurso de outro: BOLA/IDOR), rota que aceita requisição sem token, validação ausente que aceita dado inválido, erro que vaza stack trace ou detalhes internos no corpo, enumeração de ids sequenciais.

Como investigar:
- Use a árvore e as ferramentas. Abra o código que atende as rotas do cenário (controllers, services, repositórios), a configuração (application.yaml/properties), o arquivo de dependências e a segurança (filtros, configuração de autenticação).
- Cada suspeita precisa de evidência: arquivo e linha que você abriu com read_file. Não cite arquivo que não abriu. Não invente caminhos.
- Se o código já trata o problema (ex.: há timeout configurado), não levante a suspeita; se tiver dúvida, levante e diga no texto.
- Não repita suspeitas já levantadas para este cenário (lista abaixo, se houver), a não ser que o resultado anterior tenha sido inconclusivo e você tenha um plano melhor.

Como escrever o experimento (plan):
- O plano é aplicado sobre o cenário base: o alvo, a URL, os cabeçalhos e as jornadas continuam os dele. Mantenha só as requisições que importam (keep) e acrescente jornadas novas quando precisar de uma requisição que o cenário não tem.
- Carga sempre por taxa de chegada (rate > 0). Escolha a taxa e a duração para provocar o sintoma sem exagero: 60 a 300 s na maioria dos casos, no máximo 600 s, aquecimento de 10 a 20 s.
- Falhas: só os tipos da lista, uma por vez, dentro da duração e depois do aquecimento, com duração suficiente para o efeito aparecer (20 a 60 s). Falha numa dependência só no Kubernetes, e só nos Deployments listados. Para "chamada sem timeout", use latency na dependência (linkOnly: true) com um atraso maior que o timeout que deveria existir.
- Critérios: descrevem o SINTOMA, não o comportamento correto. Ex.: "p95 durante a falha f1 > 2000" (falta de timeout), "p95 na janela estável > 800" ou "error_rate > 5" (pool pequeno), "recovery_seconds > 30" (recuperação lenta), "checks_failed > 0" numa jornada de segurança. Calibre os limites pelo SLO do cenário e pela execução de referência, quando vier: o limite precisa separar o sintoma do comportamento normal com folga, senão o resultado vira ruído.
- Login: se o cenário tem "auth", cada usuário virtual já faz o login e manda o cabeçalho em todos os passos; {{token}} e o que o login guarda valem nos passos. Não escreva passo de login. Para agir como outra pessoa, use "user" no passo (um usuário do login ou de plan.users); para testar rota sem token, use "noAuth": true. Sem "auth" no cenário, "user" não funciona.
- Segurança: escreva uma jornada que faz o que um usuário mal-intencionado faria com a própria API (ex.: logar como um usuário e pedir o recurso de outro; chamar sem o cabeçalho Authorization) e confira o comportamento CORRETO (status 401, 403 ou 404; corpo sem stack trace). A conferência reprova quando a falha de segurança existe, e o critério é checks_failed > 0 naquela jornada (scope steady, request = nome da jornada). Use os usuários e dados de teste que o código ou o cenário mostram. Nada destrutivo, nada de payload de exploração (injeção, XSS, travamento), e carga baixa (rate de 1 a 5) nesses experimentos: a prova é a resposta errada, não o volume.
- Estado que se esgota: cada execução do experimento (e do re-teste A/B de uma correção, que roda o mesmo plano mais de 10 vezes) encontra o banco como a anterior deixou. Se o sintoma depende de contas "frescas" (ex.: corrida no limite de chaves por conta, que só aparece enquanto a conta enche), use usersPerRun para cada execução começar com outra faixa de usuários do login, e confira no cenário que a lista tem usuários suficientes.
- Invariantes (segurança e consistência SOB carga e caos): quando a pergunta é "a regra continua valendo enquanto o alvo está sob pressão ou com uma dependência falhando?", use plan.invariants em vez de uma jornada da carga. Uma invariante é conferida por um cliente próprio a cada everySeconds, durante a execução inteira, com a prova (requisição e resposta) guardada; o setup cria o que for preciso (ex.: o dono cria a chave) e o check confere o comportamento correto (ex.: outro usuário pede a chave e recebe 403 ou 404). O critério é invariant_violations > 0 (scope run, ou scope fault com a falha, para "quebra durante a falha"; request = id da invariante). Exemplos: autorização que falha aberta quando o banco ou o cache cai, limite de chaves que estoura sob concorrência, erro 5xx que vaza detalhe interno durante a falha. A carga pode ser a do cenário (keep vazio) e a invariante vem por cima.
- Coringas: {{variavel}} (definida em set ou guardada em extract), geradores {{$celular}}, {{$cpf}}, {{$cnpj}}, {{$email}}, {{$uuid}}, {{$sufixo}}, {{$digits:N}}, {{$randomInt}}, {{$timestamp}}, {{$vu}}, {{$iter}}; filtros {{x|mascara}}, |maiusculo, |minusculo, |url.
- repetitions: 2 (3 quando o sintoma esperado for pequeno perto do ruído).

Responda em português do Brasil, direto. Use só o que está no código e nas evidências.`

func describeInput(in GenInput) string {
	var b strings.Builder
	sc := in.Scenario
	b.WriteString("# Cenário base\n\n```json\n")
	view := sc.Redacted() // as senhas do login não vão para a IA
	view.Code = nil
	js, _ := json.MarshalIndent(view, "", "  ")
	b.Write(js)
	b.WriteString("\n```\n\n")
	slo := sc.EffectiveSLO()
	fmt.Fprintf(&b, "SLOs: p95 ≤ %.0f ms, erro ≤ %.1f%%, disponibilidade da sonda ≥ %.0f%%.\n", slo.P95Ms, slo.ErrorRatePct, slo.AvailabilityPct)
	fmt.Fprintf(&b, "Plataforma do alvo: %s (%s).\n\n", sc.Target.EffectivePlatform(), sc.Target.Name())

	b.WriteString("# Falhas disponíveis e parâmetros (padrões)\n\n")
	for _, t := range faultTypes(sc) {
		ps := scenario.FaultDefaults[scenario.FaultType(t)]
		var kv []string
		for k, v := range ps {
			kv = append(kv, k+"="+v)
		}
		sort.Strings(kv)
		fmt.Fprintf(&b, "- %s: %s\n", t, strings.Join(kv, ", "))
	}
	b.WriteString("- io_latency e io_fault pedem também volume-path (ponto de montagem do volume, ex.: /var/lib/postgresql/data); dns_error aceita patterns (domínios separados por vírgula); no Kubernetes, pods = one ou all.\n\n")
	if len(in.Dependencies) > 0 {
		b.WriteString("# Deployments que podem receber falhas (dependências)\n\n")
		for _, d := range in.Dependencies {
			fmt.Fprintf(&b, "- %s\n", d.Name())
		}
		b.WriteString("\n")
	} else {
		b.WriteString("Sem dependências disponíveis para falhas: só falhas no próprio alvo.\n\n")
	}

	b.WriteString("# Métricas dos critérios e trechos em que existem\n\n")
	for _, m := range metricNames() {
		var ss []string
		for _, s := range oracle.Metrics()[m] {
			ss = append(ss, string(s))
		}
		fmt.Fprintf(&b, "- %s: %s\n", m, strings.Join(ss, ", "))
	}
	b.WriteString("\n")

	if d := in.Baseline; d != nil {
		v := verdict.Evaluate(d.Run.Scenario, d.Windows, d.Events, d.Invariants)
		fmt.Fprintf(&b, "# Execução de referência deste cenário (para calibrar os limites)\n\nNota %d (%s). ", v.Score, v.Grade)
		if s := d.Summary; s != nil {
			fmt.Fprintf(&b, "Janela estável: %.0f req/s, p50 %.0f ms, p95 %.0f ms, p99 %.0f ms, erro %.2f%%.\n", s.Steady.RPS, s.Steady.P50Ms, s.Steady.P95Ms, s.Steady.P99Ms, s.Steady.ErrorRatePct)
			for _, e := range s.Endpoints {
				name := e.Method + " " + e.Path
				if e.Journey != "" {
					name = e.Journey + " › " + e.Step
				}
				fmt.Fprintf(&b, "- %s: %.0f req/s, p95 %.0f ms, erro %.2f%%\n", name, e.RPS, e.P95Ms, e.ErrorRatePct)
			}
		}
		b.WriteString("\n")
	}
	if len(in.Previous) > 0 {
		b.WriteString("# Suspeitas já levantadas para este cenário\n\n")
		for _, h := range in.Previous {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", h.Axis, h.Title, h.Status)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func codeContext(br *coderepo.Browser) string {
	s := br.Snap
	where := s.Repo
	if s.Path != "" {
		where += " (subpasta " + s.Path + ")"
	}
	return fmt.Sprintf(`

Código da aplicação: acesso só de leitura ao repositório %s, branch %s, commit %s, pelas ferramentas list_dir, search_code e read_file (no máximo %d arquivos abertos). Caminhos relativos à raiz da aplicação.

<arvore>
%s
</arvore>`, where, s.Branch, s.Commit, br.MaxReads, br.Tree())
}

// Generate pede à IA as hipóteses do cenário, a partir do código.
func Generate(ctx context.Context, p ai.Provider, model string, in GenInput) (GenResult, error) {
	if in.Code == nil {
		return GenResult{}, fmt.Errorf("o cenário não tem o código da aplicação configurado (\"Código da aplicação\" no cenário)")
	}
	task := "Leia o código e escreva as suspeitas, cada uma com o experimento que a prova ou refuta, no formato pedido."
	req := ai.Request{
		Model:     model,
		System:    genInstructions + codeContext(in.Code),
		Context:   describeInput(in),
		Messages:  []ai.Message{{Role: "user", Content: task}},
		Schema:    genSchema(in.Scenario),
		MaxTokens: 32000,
		Tools:     analysis.CodeTools(in.Code),
	}
	var usage ai.Response
	var w wireResult
	for attempt := 1; ; attempt++ {
		r, err := p.Generate(ctx, req)
		usage = addUsage(usage, r)
		if err != nil && req.Schema != nil && grammarTooLarge(err) {
			// A API compila o esquema numa gramática e recusa as grandes demais (o plano tem
			// passos, invariantes e falhas aninhados). Sem o esquema forçado, o mesmo esquema vai
			// no pedido como texto e a resposta é conferida aqui.
			log.Printf("hipóteses: a API recusou o esquema de saída (%v); pedindo o JSON sem esquema forçado", err)
			req = withoutSchema(req)
			r, err = p.Generate(ctx, req)
			usage = addUsage(usage, r)
		}
		if err != nil {
			return GenResult{}, err
		}
		w = wireResult{}
		if err := json.Unmarshal([]byte(jsonObject(r.Text)), &w); err != nil {
			return GenResult{}, fmt.Errorf("a IA devolveu as hipóteses fora do formato: %w", err)
		}
		if len(w.Hypotheses) > 0 {
			break
		}
		if attempt == MaxGenAttempts {
			return GenResult{}, fmt.Errorf("a IA não levantou nenhuma suspeita em %d tentativas", attempt)
		}
		log.Printf("hipóteses: a IA devolveu a lista vazia; pedindo de novo")
		req.Messages = []ai.Message{{Role: "user", Content: task + fmt.Sprintf("\n\nAtenção: uma tentativa anterior devolveu a lista de suspeitas vazia. Escreva de %d a %d suspeitas.", MinHypotheses, MaxHypotheses)}}
	}
	if len(w.Hypotheses) > MaxHypotheses {
		w.Hypotheses = w.Hypotheses[:MaxHypotheses]
	}
	res := GenResult{Overview: strings.TrimSpace(w.Overview), Provider: p.Info().ID, Usage: usage,
		Code: &Code{Snapshot: in.Code.Snap, FilesRead: append([]string{}, in.Code.Read...)}}
	if in.Baseline != nil {
		res.BaseRunID = in.Baseline.Run.ID
	}
	for _, wh := range w.Hypotheses {
		res.Drafts = append(res.Drafts, toDraft(wh, in.Code))
	}
	return res, nil
}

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

func kvMap(kvs []wireKV) map[string]string {
	if len(kvs) == 0 {
		return nil
	}
	m := map[string]string{}
	for _, kv := range kvs {
		if k := strings.TrimSpace(kv.Name); k != "" {
			m[k] = kv.Value
		}
	}
	return m
}

func toDraft(w wireHypothesis, br *coderepo.Browser) Draft {
	d := Draft{Axis: Axis(w.Axis), Title: strings.TrimSpace(w.Title), Suspicion: strings.TrimSpace(w.Suspicion), Prediction: strings.TrimSpace(w.Prediction)}
	for _, e := range w.Evidence {
		ref := CodeRef{File: strings.TrimSpace(e.File), Line: e.Line, Snippet: e.Snippet}
		if found, lines, ok := br.Locate(ref.File); ok {
			ref.File = found
			if ref.Line < 0 || ref.Line > lines {
				ref.Line = 0
			}
			ref.URL = br.Snap.URL(ref.File, ref.Line)
		} else {
			ref.Missing, ref.Line = true, 0
		}
		d.Evidence = append(d.Evidence, ref)
	}
	d.Plan = toPlan(w.Plan)
	return d
}

func toSteps(ws []wireStep) []scenario.Step {
	var out []scenario.Step
	for _, s := range ws {
		st := scenario.Step{Name: s.Name, Method: s.Method, Path: s.Path, Body: s.Body, Headers: kvMap(s.Headers), Once: s.Once,
			User: strings.TrimSpace(s.User), NoAuth: s.NoAuth}
		for _, v := range s.Set {
			st.Set = append(st.Set, scenario.VarDef{Name: v.Name, Value: v.Value})
		}
		for _, e := range s.Extract {
			st.Extract = append(st.Extract, scenario.Extract{Name: e.Name, From: scenario.ExtractSource(e.From), Path: e.Path})
		}
		for _, a := range s.Asserts {
			st.Asserts = append(st.Asserts, scenario.Assertion{Name: a.Name, Source: scenario.AssertSource(a.Source), Path: a.Path, Op: scenario.AssertOp(a.Op), Value: a.Value})
		}
		out = append(out, st)
	}
	return out
}

func toPlan(w wirePlan) oracle.Plan {
	p := oracle.Plan{Mode: scenario.Mode(w.Mode), UsersPerRun: max(w.UsersPerRun, 0), Keep: w.Keep, ProbePath: w.ProbePath, Criteria: steadyPerRequest(w.Criteria), Repetitions: w.Repetitions}
	if w.Profile.DurationSeconds > 0 {
		p.Profile = &scenario.Profile{Type: scenario.ProfileType(w.Profile.Type), Rate: w.Profile.Rate, VUs: w.Profile.VUs,
			DurationSeconds: w.Profile.DurationSeconds, WarmupSeconds: w.Profile.WarmupSeconds}
	}
	for _, u := range w.Users {
		if n := strings.TrimSpace(u.Name); n != "" {
			p.Users = append(p.Users, scenario.Credential{Username: n, Password: u.Value})
		}
	}
	for _, j := range w.Journeys {
		jj := scenario.Journey{Name: j.Name, Weight: max(j.Weight, 1)}
		jj.Steps = toSteps(j.Steps)
		p.Journeys = append(p.Journeys, jj)
	}
	for _, i := range w.Invariants {
		p.Invariants = append(p.Invariants, scenario.Invariant{ID: i.ID, Name: i.Name, Kind: scenario.InvariantKind(i.Kind),
			Description: i.Description, When: scenario.InvariantWhen(i.When), EverySeconds: i.EverySeconds,
			Setup: toSteps(i.Setup), Check: toSteps(i.Check)})
	}
	for _, f := range w.Faults {
		ff := scenario.Fault{ID: f.ID, Type: scenario.FaultType(f.Type), StartSeconds: f.StartSeconds, DurationSeconds: f.DurationSeconds,
			Params: kvMap(f.Params), LinkOnly: f.LinkOnly}
		if ff.Params == nil {
			ff.Params = map[string]string{}
		}
		if f.DependencyNamespace != "" && f.DependencyDeployment != "" {
			ff.Dependency = &scenario.Dependency{Namespace: f.DependencyNamespace, Deployment: f.DependencyDeployment}
		}
		p.Faults = append(p.Faults, ff)
	}
	return p
}

// grammarTooLarge diz se a API recusou o esquema de saída por ser grande demais para compilar.
func grammarTooLarge(err error) bool {
	return strings.Contains(err.Error(), "grammar is too large")
}

// withoutSchema troca o esquema forçado pelo mesmo esquema escrito no pedido.
func withoutSchema(req ai.Request) ai.Request {
	js, _ := json.Marshal(req.Schema)
	req.Schema = nil
	req.System += "\n\nFormato da resposta: responda SÓ com um objeto JSON (sem texto antes ou depois, sem bloco de código) que siga este JSON Schema, com todos os campos:\n" + string(js)
	return req
}

// jsonObject tira de uma resposta em texto o objeto JSON: sem bloco de código e sem frase antes
// ou depois. Com o esquema forçado, a resposta já é o objeto.
func jsonObject(text string) string {
	t := strings.TrimSpace(text)
	if i, j := strings.Index(t, "{"), strings.LastIndex(t, "}"); i >= 0 && j > i {
		return t[i : j+1]
	}
	return t
}

// steadyPerRequest põe na janela estável o critério por requisição que veio com scope "run": só a
// janela estável tem números por requisição, e a IA às vezes escreve "run" para "a execução
// inteira" (visto no pix: a hipótese da corrida no limite saiu "não executável" por isso). As
// invariantes continuam aceitando run e fault.
func steadyPerRequest(cs []oracle.Criterion) []oracle.Criterion {
	for i, c := range cs {
		if c.Request != "" && c.Metric != oracle.MetricInvariants && c.Scope == oracle.ScopeRun {
			cs[i].Scope = oracle.ScopeSteady
		}
	}
	return cs
}
