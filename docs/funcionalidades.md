# Funcionalidades em detalhe

Referência completa do que o new-app-chaos faz hoje. Para rodar, veja o [README](../README.md); para operar o ambiente da Azure passo a passo, o [guia de operação](operacao.md).

## Alvos

Lista os containers Docker rodando (nome, imagem, portas, rede) e cria um cenário a partir de um deles.

## Cenários

Editor por formulário com alvo, URL base, endpoints (método, caminho, corpo, peso) ou jornadas (ver abaixo) e perfil de carga pronto (rampa, patamar ou pico) com prévia. Salvos em SQLite.

O perfil tem dois modelos de carga:

- **Usuários virtuais** (padrão): cada VU espera a resposta antes do próximo pedido. Se a API fica lenta, a carga cai junto. Bom para achar o ponto de quebra; ruim para comparar duas versões, porque a mais rápida recebe mais carga.
- **Taxa de chegada:** requisições por segundo fixas (executor `ramping-arrival-rate` do k6), responda a API rápido ou devagar. É o modelo para comparar antes e depois. Pede também os **VUs pré-alocados**, o teto de requisições simultâneas: taxa × tempo de resposta esperado em segundos, com folga. Se faltar VU, o k6 descarta requisições e a execução avisa que não serve para comparação.

O **aquecimento** (segundos, opcional) tira das medições da janela estável as requisições iniciadas no começo do teste, quando JIT, pools e caches ainda estão enchendo.

### Jornadas (tráfego realista)

Em vez da lista de endpoints, o cenário pode usar **jornadas**: receitas que o usuário virtual segue passo a passo. A cada iteração, ele sorteia uma jornada pelo peso (ex.: 70% consulta, 20% cadastro, 10% ciclo completo) e executa os passos em ordem, com dados próprios. Cada passo tem quatro partes:

1. **Antes de enviar, defina:** variáveis com coringas, como `celular = {{$celular}}`.
2. **O que enviar:** método, caminho, corpo e cabeçalhos, com coringas (`/api/v1/pix-keys/{{id}}`).
3. **Guardar da resposta:** um campo do JSON (`id`, `dados.itens[0].id`) ou um cabeçalho (`Location`) vira variável para os passos seguintes. Se o valor não vier, a jornada para ali e isso conta como conferência reprovada.
4. **Conferir:** status (`200`, `200,201` ou `2xx`), campo do JSON, corpo ou cabeçalho, com "igual a", "diferente de", "contém", "casa a expressão", "não está vazio", "está vazio" ou "existe"; em listas do JSON, também "tem no máximo N itens" e "sem repetidos". `[*]` confere todos os itens de uma lista (`[*].tipoChave igual a cnpj`). Status "diferente de 2xx" é o "nunca 2xx" dos testes de segurança. Com uma conferência de status, ela substitui o critério padrão: um passo que espera 422 passa com 422.

Coringas: `{{variavel}}`; geradores novos a cada uso `{{$celular}}`, `{{$cpf}}`, `{{$cnpj}}` (com dígitos verificadores válidos), `{{$email}}`, `{{$uuid}}`, `{{$sufixo}}`, `{{$digits:8}}`, `{{$randomInt}}`, `{{$timestamp}}`, `{{$vu}}`, `{{$iter}}`; filtros `{{cnpj|mascara}}` (CPF, CNPJ e celular com pontuação), `|maiusculo`, `|minusculo`, `|url`. Um passo marcado "só na primeira iteração" (ex.: login) roda uma vez por usuário virtual, e o que ele guarda vale para as iterações seguintes.

**Conferência reprovada conta como erro**, mesmo com status 200: entra na taxa de erro, no erro por passo e no veredito. Há um SLO próprio, **conferências aprovadas** (padrão 99%), avaliado a cada segundo e na execução inteira. A tela da execução mostra a taxa de aprovação e a lista das conferências que reprovaram (passo, regra e % das vezes), e a IA recebe o mesmo.

**Login dos usuários virtuais** (opcional, vale para jornadas e para a lista de endpoints): para aplicações que pedem login. Informe a lista de usuários (`usuario:senha`, um por linha, até 2000; o botão "Gerar uma sequência" cria `carga0001` a `carga0500` de uma vez), a requisição de login (com `{{usuario}}` e `{{senha}}`, o que guardar da resposta e o que conferir) e o cabeçalho mandado em cada requisição (ex.: `Authorization: Bearer {{token}}`). O usuário virtual n entra com o n-ésimo usuário da lista (a lista recomeça se houver mais usuários virtuais que usuários), faz o login uma vez e de novo se uma resposta vier 401. O que o login guarda (ex.: `{{token}}`, `{{conta}}` tirada de `contas[0].numeroConta`) vale em todos os passos, então cada usuário virtual mexe só nos próprios dados. Os logins não entram nos números dos passos; a tela da execução mostra quantos houve e quantos falharam.

**Usuários por execução** (0 = todos): para alvo com estado que se esgota. Com N > 0, cada execução usa só N usuários da lista, a partir de onde a anterior parou (a faixa anda N a cada execução do cenário, contando as de experimentos, hipóteses e gates, e dá a volta no fim da lista); os usuários virtuais se repartem entre esses N. Ex.: com `carga0001` a `carga0500`, 40 usuários virtuais e N = 5, cada execução põe 8 usuários virtuais em cada uma de 5 contas novas, o que mantém a concorrência na mesma conta e evita que a execução seguinte encontre as contas cheias. A faixa de cada execução fica registrada no cenário dela (`offset`).

Dois controles por passo servem para testes de segurança: **Sem login** manda a requisição sem o cabeçalho (ex.: conferir que sem token a resposta é 401) e **Entrar como** manda com o login de outro usuário (ex.: conferir que o joao não vê a chave da maria, teste de BOLA). Os usuários da lista "só para entrar como" fazem login só para isso e nunca viram usuário virtual. As senhas não vão para a IA: ela recebe o cenário com as senhas trocadas por `***` e só as primeiras credenciais.

Com taxa de chegada, cada chegada é uma **jornada inteira**: a taxa é de jornadas por segundo, e os VUs pré-alocados precisam cobrir a duração de uma jornada. Os passos ganham números próprios como os endpoints (até 60) e servem de métrica nos experimentos A/B.

**Importar collection do Postman** (v2.0/v2.1): cada pasta de primeiro nível vira uma jornada, e os passos de outras pastas de que ela depende (ex.: o POST que cria o `id` usado na consulta) entram no começo dela, para cada jornada rodar sozinha. O importador não executa os scripts: ele reconhece os padrões comuns. `pm.collectionVariables.set('celular', ...)` na pré-requisição vira gerador pelo nome e pela expressão (`celularMascarado` vira `{{celular|mascara}}`); `pm.response.to.have.status(N)` e `pm.expect(<campo do JSON>).to.eql/include/match/...` viram conferências; `pm.collectionVariables.set('id', pm.response.json().id)` vira "guardar da resposta"; autenticação Bearer e API key no cabeçalho viram cabeçalho. Com autenticação Bearer na collection e um login que guarda o token, o login vira o **login dos usuários virtuais** (o usuário da collection entra na lista), as requisições marcadas "No Auth" ficam "sem login", e o login de um segundo usuário cujo token vai no cabeçalho de outras requisições vira um usuário "só para entrar como", com esses passos entrando como ele. O que não dá para traduzir (template literal, conferência dentro de `if`, tempo de resposta) aparece como aviso. Na collection do itau-case-pix, 45 requisições viram 7 jornadas com 89 conferências e 4 avisos; o login da maria vira o login dos usuários virtuais e o do joao, "entrar como" na jornada "Login e dono por recurso".

### Rotas do alvo (OpenAPI) e cobertura

Na seção **Rotas do alvo (OpenAPI)** do cenário, busque a documentação no próprio alvo (padrão `/v3/api-docs`, o caminho do springdoc; precisa estar aberta, sem login; no modo nuvem só dos alvos permitidos) ou importe um arquivo OpenAPI 3.x ou Swagger 2.0, em JSON ou YAML. O catálogo fica salvo no cenário e não muda a carga: ele mede a **cobertura**, recalculada enquanto você edita:

- **Rotas exercitadas:** quantas rotas do catálogo algum passo (ou endpoint, ou o login dos usuários virtuais) chama. O caminho do passo casa com a rota sem a query; `{id}` da rota casa com qualquer trecho, `/itens/novo` ganha de `/itens/{id}`, e um prefixo a mais na URL (ex.: `/app/api/...`) é aceito.
- **Respostas:** em verde os códigos que algum passo confere (`2xx` quando o passo usa o critério padrão de sucesso), em cinza os documentados que nenhum passo confere.
- **Rotas com login testadas sem login e com o login de outro usuário:** para as rotas que a documentação marca com segurança, se algum passo vai "sem login" ou "entra como" outro usuário. É o mapa do que falta para os testes de 401 e de BOLA.
- **Fora do catálogo:** passos cujo caminho não casa com nenhuma rota (rota não documentada ou caminho errado).

"Mostrar só o que falta" filtra as rotas sem passo, com resposta sem conferência ou com login sem teste sem login. A IA recebe o resumo da cobertura junto com a execução (o catálogo inteiro não vai). No pix, a collection importada exercita as 6 rotas, todas as 5 com login são testadas como outro usuário e 1 delas sem login.

## Invariantes (regras que valem sempre)

Um SLO tem tolerância (p95 ≤ 500 ms em 99% dos segundos). Uma **invariante** não tem: é uma regra que precisa valer o tempo todo, inclusive durante as falhas e sob carga, e uma única resposta que a contraria basta para reprová-la. Exemplos: "sem token válido, nunca 2xx", "o joão nunca lê a chave da maria" (BOLA/IDOR), "uma conta nunca passa do limite de chaves", "entrada inválida nunca vira 500".

Cada invariante tem uma **categoria** (autenticação, acesso a recurso de outro usuário, consistência do estado, tratamento de erro ou outra), uma **preparação** opcional que roda uma vez (ex.: a maria cadastra uma chave e o id fica guardado) e os **passos de avaliação**, que são passos de jornada com as mesmas conferências, "sem login" e "entrar como". O editor tem modelos prontos (sem token, usuário que lê o recurso de outro, entrada inválida, lista dentro do limite e sem repetidos) para ajustar ao alvo.

- **Quando:** durante a execução (a cada N s, padrão 2 s, do início ao fim, em todos os modos, inclusive só caos), só no fim (depois que as falhas foram revertidas e a carga parou, esperando o alvo responder por até 60 s) ou os dois. A avaliação do fim é a que prova o estado depois do caos ("nenhuma conta ficou com mais de 20 chaves").
- **Quem confere:** o próprio backend, em Go, com a mesma semântica de coringas e conferências do script do k6 (`internal/stepexec`), e não o k6: cada avaliação precisa da prova individual, a requisição e a resposta.
- **Resultado de cada avaliação:** mantida, **violada** (o alvo respondeu e uma conferência reprovou; a resposta é a prova) ou **sem prova** (sem resposta, 502, 503 ou 504, ou a preparação ou o login falharam). Indisponibilidade é assunto dos SLOs: ela não prova nem refuta a regra.
- **Na tela da execução:** um indicador "invariantes violadas" ao vivo, um gráfico de avaliações por segundo (mantidas, violadas, sem prova) alinhado às faixas das falhas, e na aba Resumo uma tabela por invariante com a fase em que quebrou (linha de base, durante a falha, recuperação, fim), a falha ativa e as provas: as primeiras 5 violações e 3 avaliações sem prova, com método, caminho, status, usuário, começo da resposta e a conferência reprovada.
- **No veredito:** cada invariante vira uma conferência própria ("invariante: <nome>"), aprovada só se não houve violação e houve pelo menos 3 avaliações mantidas (ou a do fim, para as "só no fim"); um segundo com violação conta como fora dos SLOs; e **qualquer invariante violada limita a nota a 69 (frágil)**, qualquer que seja a latência. O gate de release (Etapa 4) e os experimentos leem essas conferências.
- **Na IA:** o veredito com as provas e as colunas `inv_*` na série por segundo; ela explica quando e em que fase a regra quebrou e aponta a causa provável no código.

Exemplo no itau-case-pix (Etapa 2): com usuários de carga criando chaves na mesma conta ao mesmo tempo, a invariante "conta PJ nunca passa de 20 chaves" quebra, porque o serviço conta as chaves e depois insere, sem trava (`PixKeyService.incluir`): duas requisições veem 19 e as duas gravam. Cenário e roteiro em [docs/etapa2/](etapa2/).

## Execução

O backend sobe um container `grafana/k6` na mesma rede do alvo, lê as métricas já agregadas por segundo pelo dashboard embutido do k6 e transmite ao vivo (Server-Sent Events). Dá para abortar. Uma execução por vez.

## Gráficos ao vivo e histórico

Latência p50/p95/p99, RPS, VUs ativos, respostas por código HTTP, taxa de erro, CPU e memória do container alvo. Tudo agregado por segundo e salvo, então execuções antigas podem ser reabertas.

## Medição da execução

Quando a execução termina, o cartão **Medição** (aba Resumo) mostra o que serve para comparar duas execuções:

- **Versão testada:** a imagem e o identificador do conteúdo (digest do registry ou id da imagem local) do alvo e das dependências usadas nas falhas, lidos no início da execução. O commit aparece quando é declarado: pelo rótulo OCI `org.opencontainers.image.revision` da imagem (Docker) ou pela anotação de mesmo nome no pod (Kubernetes; o `kind-up.sh` preenche os dois quando a pasta do alvo não tem mudança local). Sem declaração, a tela diz "não declarado" em vez de supor. Pods com versões diferentes durante o teste ficam marcados.
- **Números da execução inteira, da janela estável e por endpoint:** requisições, vazão, erro, p50, p95, p99 e máximo, calculados pelo k6 sobre todas as requisições do trecho (e não sobre os percentis de cada segundo). A janela estável e os endpoints contam só as requisições iniciadas depois do aquecimento. Até 20 endpoints têm números próprios; os demais entram só nos totais.
- **Avisos:** a execução diz quando não serve para comparação (carga em VUs, requisições descartadas por falta de VU, nenhuma requisição na janela estável).

A IA recebe a versão e esses números junto das outras evidências.

## Experimentos A/B (antes e depois, com estatística)

Um experimento roda o mesmo cenário contra duas versões e decide, sem IA, se a versão B **melhorou**, **piorou**, **não difere** ou se o resultado é **inconclusivo**.

- **Quem implanta é você.** A é o alvo do cenário; B é outro container ou Deployment com a versão candidata. Sem B, é um **teste A/A** (a mesma versão dos dois lados), que mede o ruído do cenário naquele ambiente. Faça um antes do primeiro A/B.
- **Execuções repetidas e intercaladas:** A B, B A, A B... O experimento decide a partir de 5 execuções válidas por versão e para assim que a decisão deixa de ser "inconclusivo", ou no teto (10 por versão, ajustável). Enquanto ele roda, nenhuma outra execução entra; se já houver uma rodando, ele espera a vez.
- **Métrica principal escolhida antes:** p50, p90, p95, p99 ou média de latência, taxa de erro (da janela estável, de todos os endpoints ou de um só) ou a nota de resiliência (cenários com falhas).
- **Regra de decisão** (pacote `internal/stats`): intervalo de 95% da diferença das medianas, por bootstrap com semente fixa, contra um limite prático (padrão: 5% da mediana de A).
  - *Sem diferença:* o intervalo inteiro cabe dentro do limite prático.
  - *Melhorou:* o intervalo exclui zero para o lado bom e o ganho passa do limite prático.
  - *Piorou:* o intervalo exclui zero para o lado ruim e a perda passa do limite prático, ou uma métrica de guarda piorou. Uma piora real mas menor que o limite (por exemplo, 0,2% puxado por uma execução fora da curva) dá "inconclusivo", como o ganho pequeno.
  - *Inconclusivo:* todo o resto. É um resultado legítimo: os dados não bastam.
- **Guardas:** taxa de erro, nota de resiliência e CPU do alvo por requisição. Baixar o p95 dobrando os erros não é ganho.
- **Piso de ruído:** o teste A/A registra o quanto a métrica varia sem nenhuma mudança. Num A/B, um ganho menor que duas vezes esse piso vira "inconclusivo", e a tela avisa quando o cenário nunca teve um A/A.
- **O que invalida uma execução:** não concluir, falha que não foi aplicada e revertida, requisições descartadas pelo gerador depois do aquecimento (descartes só no aquecimento, comuns com o alvo ainda frio, não contam), nenhuma requisição na janela estável ou pods com versões diferentes. Ela é registrada com o motivo e não entra na conta. Se a imagem de um lado mudar no meio do experimento, o resultado é "inconclusivo". **Exceção, o gerador saturado:** se um lado prende todos os VUs (o k6 descarta requisições depois do aquecimento) em pelo menos 5 execuções e o outro nunca, com 5 válidas, o lado que satura é o pior ("piorou" se for B, "melhorou" se for A). Sem isso, uma versão lenta demais para a carga pedida terminaria "inconclusivo" justamente quando a diferença é maior.
- **Exige carga por taxa de chegada** nas métricas de latência e erro: com carga em VUs a versão mais rápida receberia mais carga.
- A execução de um experimento mostra de qual experimento e de que lado ela é. As do lado B não entram no histórico que o chat da IA usa (são de outro alvo).

## Correções automáticas: da sugestão ao PR em rascunho

Com o código da aplicação configurado no cenário, cada correção do relatório da IA vem também como **patch** (diff unificado), com a métrica que deve melhorar e o quanto.

- **Patch conferido:** o backend roda `git apply --check` contra o commit analisado e mostra "aplica" ou "não aplica" ao lado da sugestão.
- **Tentar esta correção:** registra uma tentativa de transformar a sugestão num pull request. **Nada roda antes de uma pessoa aprovar** (com o login ligado, só o administrador aprova ou recusa; fica registrado quem pediu e quem decidiu).
- **Limites de escopo, conferidos sobre o diff e não sobre o prompt:** até 5 arquivos e 200 linhas; nada em pipelines de CI, arquivos de segredo, código de autenticação ou migrações de banco; em arquivo de teste só se acrescenta (apagar ou alterar um teste existente barra a tentativa); mudança em arquivo de dependências não barra, mas é destacada para quem aprova e no PR. Valem para o patch sugerido e para tudo que o agente escrever.
- **Sandbox** (só no Kubernetes, namespace próprio): cada rodada é um pod sem conta de serviço, sem root e com Pod Security "restricted", em quatro passos:
  1. *checkout:* baixa o commit testado e tenta aplicar o patch como veio;
  2. *agente:* só roda se o patch não aplicou ou se o build da rodada anterior falhou. É o Claude Code em modo restrito, só com ferramentas de arquivo (não executa comandos nem acessa a rede), ignorando o `CLAUDE.md` e os hooks do repositório, com teto de custo. É o único passo que vê a chave da Anthropic;
  3. *build e testes:* a imagem e o comando configurados no cenário (ex.: `maven:3.9-eclipse-temurin-17` e `mvn -B -q verify`). Não vê credencial nenhuma;
  4. *relatório:* escreve o diff e o resultado no log, que é por onde o backend lê.
  A rede do namespace só sai para o DNS e para a internet em 80/443 (as faixas privadas ficam bloqueadas, o que isola os alvos, o banco do app, a observabilidade e os metadados da nuvem). Isso depende de o cluster aplicar NetworkPolicy: na AKS quem aplica é o Cilium; o roteiro `scripts/etapa0-isolamento.sh` confere com saída bruta (resultado em `docs/etapa0/`).
- **Até 3 rodadas e US$ 3 por tentativa.** Se o build ou os testes falham, o agente recebe o fim do log e tenta de novo. Sem build verde, nenhum PR é aberto.
- **Publicação sem modelo:** com o build verde, um passo determinístico do backend cria o branch `nac/fix-<id>` com um commit sobre o commit testado e abre o PR **em rascunho**, com a evidência (execução, commit, comando de teste, hipótese de ganho, quem aprovou). Usa o `PR_GITHUB_TOKEN`, um token de escrita separado do de leitura, que o agente nunca vê. O app não faz merge, não aprova PR e não reescreve branch.
- **Auditoria:** cada tentativa guarda o patch sugerido, as instruções dadas ao agente, o diff e o log de cada rodada, o custo e o resultado. Tentativas interrompidas por reinício do backend não são retomadas.
- **Configuração:** no cenário, em "Código da aplicação", a imagem de build e o comando de teste. No ambiente, `PR_GITHUB_TOKEN` no `.env` (token fine-grained com Contents e Pull requests em leitura e escrita, só nos repositórios alvo). O `make kind-up` já liga o sandbox; na Azure o "Ligar" liga o sandbox e o re-teste sempre que o secret `PR_GITHUB_TOKEN` existe.

### Depois do PR: re-testar e comentar o resultado

Se o cenário também disser como o CI do repositório constrói a imagem (o workflow e onde ela é publicada), o ciclo continua sozinho depois do PR:

1. **Build no CI do repositório alvo.** O app dispara o workflow `nac-build.yml` do repositório (modelo em `deploy/target-ci/`) duas vezes: para o commit que rodou no teste (versão A) e para o branch do PR (versão B). As duas imagens saem do mesmo pipeline, e as credenciais de build e de registry ficam no repositório, fora do alcance do app e do agente.
2. **Cópias A e B.** As duas versões sobem num namespace separado, como cópias do Deployment do alvo em que só a imagem muda. O Deployment de referência nunca é tocado. As dependências não são copiadas: as cópias falam com as mesmas, por apelidos com os nomes que o alvo já usa (ex.: `pix-postgres`).
3. **Experimento A/B** contra as cópias, com a métrica que a correção disse que melhoraria (na dúvida, p95) e a mesma regra estatística dos outros experimentos. As **duas primeiras execuções de cada lado são de aquecimento** e não entram na conta: um Deployment recém-criado mede diferente nas primeiras execuções com falha (na Etapa 0b, ~92 ms nas duas primeiras e ~61 ms depois, com a mesma imagem), e as cópias são sempre recém-criadas.
4. **Comentário no PR** com a decisão, as medianas, o intervalo de 95%, as guardas e o piso de ruído. Se o re-teste não chegar a um resultado, o PR recebe um comentário dizendo que o ganho não foi medido.
5. **Limpeza.** As cópias são apagadas em qualquer desfecho, e de novo na subida do backend se ele caiu no meio.

**O workflow de build pode estar em outro repositório** ("Repositório do workflow" e "Branch do workflow" no cenário). É o caso do itau-case-pix: ele é público, e um pacote publicado pelo `GITHUB_TOKEN` de um workflow herda a visibilidade do repositório (ficaria público, sem volta). Por isso o build roda no `.github/workflows/nac-build.yml` do new-app-chaos, que recebe também o input `repo`, só aceita repositórios do mesmo dono e publica com o `PR_GITHUB_TOKEN` (pacote privado).

**Isolamento do namespace efêmero** (lá roda o código de um PR): Pod Security `restricted` (as cópias saem sem root, sem escalada de privilégio e sem capabilities) e NetworkPolicy: entram só o k6 e o backend do app; saem só o DNS e as dependências listadas em `ephemeral.allowEgressTo` do chart (na Azure, o Postgres do pix). Sem internet, sem os alvos de verdade, sem o Grafana e sem os metadados da nuvem. Na Azure, o Secret de pull `ghcr-pull` desse namespace é criado a partir do `PR_GITHUB_TOKEN`.

**A dependência compartilhada precisa comportar o alvo e as duas cópias.** No pix, cada pod abre 40 conexões com o banco; com o alvo (2 pods) e as cópias A e B (2 pods cada), são 240. Por isso o `pix-postgres` sobe com `max_connections=300`.

Limites: só alvos no Kubernetes; o alvo precisa ser autocontido (um Deployment que usa Secret, ConfigMap ou volume do namespace dele é recusado, em vez de copiado pela metade); o cenário precisa de carga por taxa de chegada. No cenário: "Workflow de build" e "Imagem publicada". No ambiente: o `PR_GITHUB_TOKEN` precisa também da permissão de disparar workflows (Actions, ou o escopo `workflow` num token clássico), e o cluster precisa conseguir baixar a imagem (pacote público, ou um Secret de pull no namespace efêmero, informado em `EPHEMERAL_PULL_SECRET`).

## Gate de release no CI

O mesmo experimento A/B, agora como **porta do merge**: o CI do repositório da aplicação pede, o app mede, e o job passa ou falha.

1. **Pedido.** O workflow do repositório chama o reutilizável deste repositório (`.github/workflows/nac-gate.yml`), que compila e roda o CLI `nac gate`. Num pull request, repositório, commit base, commit head e número do PR saem do evento.
2. **Login sem segredo.** O job pede ao GitHub um token OIDC (permissão `id-token: write`, audiência `new-app-chaos`); o app confere a assinatura com as chaves públicas do GitHub, a validade e se o repositório está em `GATE_OIDC_REPOS` (`gate.oidcRepos` no chart). O token só abre as rotas do gate, e um repositório só pede e só enxerga os próprios gates. Fora do GitHub Actions, o CLI entra com `NAC_USER`/`NAC_PASSWORD`.
3. **Quais cenários.** Os do repositório marcados com **"Usar no gate de release"** (em "Código da aplicação" do cenário), ou os que o workflow listar (`scenarios:`, por id ou nome). No máximo 5.
4. **Medição.** Base (A) e head (B) são construídas pelo mesmo pipeline (o mesmo `nac-build` do re-teste, as duas ao mesmo tempo), sobem como cópias recém-criadas no namespace efêmero e são comparadas num experimento com as duas primeiras execuções de cada lado como aquecimento. Métrica: p95 com carga, nota sem ela. Os gates entram em fila: um por vez.
5. **Decisão, sem IA:**
   - **barra** se a métrica principal ou uma guarda (erro, nota, CPU por requisição) **piorou**, pela mesma regra do experimento (intervalo de 95%, limite prático de 5%, piso de ruído do último A/A);
   - **barra** se um **SLO do veredito passa na base e reprova na candidata** na maioria das execuções válidas: latência, erro, conferências das jornadas e invariantes. É regressão de comportamento, mesmo com o p95 igual;
   - **inconclusivo barra** por padrão (`inconclusive: pass` muda);
   - um SLO que **já reprovava na base** não barra (não é culpa do PR), mas aparece no relatório;
   - o primeiro cenário que barra encerra o gate (os outros só gastariam cluster).
6. **Resultado.** O CLI sai com **0 (aprovado), 1 (barrado) ou 2 (sem decisão:** build, cluster, abortado). O relatório vai no resumo do job, num comentário do PR e na tela **Gates** do app, com link para cada experimento. Com "Require status checks to pass" no branch, o merge espera o gate.

Cancelar o job (um push novo no PR, por exemplo) aborta o gate e o experimento, e as cópias são apagadas. Se o app estiver desligado, `if-offline: fail` (padrão) falha o job e `if-offline: skip` passa com um aviso de que o PR **não foi medido**: é o que o itau-case-pix usa, porque o cluster da demo fica desligado fora dos testes.

Exemplo, no repositório da aplicação:

```yaml
name: Gate de release
on:
  pull_request:
    branches: [master]
permissions:
  contents: read
  id-token: write
concurrency:
  group: nac-gate-${{ github.event.pull_request.number }}
  cancel-in-progress: true
jobs:
  gate:
    uses: mtsrodrigues4991/new-app-chaos/.github/workflows/nac-gate.yml@main
    with:
      app-url: https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com
      if-offline: skip
```

Ou, de qualquer terminal: `NAC_USER=... NAC_PASSWORD=... nac gate --url https://app --repo dono/repo --base <sha> --head <sha> [--pr 7] [--scenario consulta]`.

Limites: os mesmos do re-teste (alvo no Kubernetes, autocontido, carga por taxa de chegada, build configurado no cenário); todos os cenários de um gate usam o mesmo build. Um gate de um cenário de 60 s leva ~20-30 min (build ~4 min, 14 execuções no mínimo).
## Hipóteses a partir do código (motor de prova)

A IA lê o código da aplicação e levanta **suspeitas**; cada suspeita vem com um **experimento executável** que a confirma ou a derruba contra o alvo de verdade. A IA só suspeita e explica: quem decide é uma regra sem IA, sobre números medidos.

- **Gerar hipóteses** (cenário com "Código da aplicação"): a IA navega no código com as mesmas ferramentas de leitura da análise e devolve de 3 a 6 suspeitas, da mais para a menos importante, nos três eixos: **desempenho** (consulta N+1, pool pequeno, lock no caminho quente), **resiliência** (chamada sem timeout, retry sem limite, falta de circuit breaker, recuperação lenta) e **segurança** (rota sem checagem de dono, rota sem token, validação ausente, erro que vaza detalhe interno). Cada uma traz o trecho do código com link (arquivo e linha conferidos no commit lido; arquivo inexistente fica marcado), o que deve acontecer se for verdade e o plano. A geração roda em segundo plano e recebe, para calibrar os limites, a execução de referência (☆) do cenário ou a última concluída, e as dependências do alvo no cluster.
- **O plano** é aplicado sobre o cenário base (alvo, URL, cabeçalhos e jornadas continuam os dele): perfil de carga (sempre por taxa de chegada), requisições mantidas, jornadas novas (ex.: logar como um usuário e pedir o recurso de outro, conferindo que a resposta é 403/404), falhas da linha do tempo e **critérios**. Os critérios descrevem o **sintoma**, não o comportamento certo: "p95 da janela estável > 800 ms", "p95 durante a falha f1 > 2000 ms", "recuperação depois da falha > 30 s", "conferências reprovadas na jornada X > 0". Métricas: p50, p90, p95, p99, média, taxa de erro e vazão (janela estável ou durante a falha), conferências reprovadas, segundos travados, sondas com falha, tempo de recuperação e nota. O p95 durante a falha é a mediana dos p95 de cada segundo em que ela esteve ativa (instantes reais).
- **Login no plano:** se o cenário tem login (Etapa 1), o plano pode usar um passo "entrar como" (outro usuário do cenário) ou "sem login" e pode trazer **usuários extras** (vítimas), que entram no login do cenário só para "entrar como" e nunca viram usuário virtual. A IA vê o cenário sem as senhas.
- **Tela "Hipóteses"** (menu lateral): escolha o cenário, gere e acompanhe; cada hipótese mostra o eixo, o trecho de código, a previsão, o plano legível (com o JSON editável), as execuções com o que cada critério mediu e a decisão. A execução de um experimento aparece marcada como "Experimento da hipótese".
- **O plano pode ser editado** antes de rodar; a tela registra quem mudou o plano da IA. Um plano que não roda no cenário (requisição que não existe, falha fora da duração, namespace bloqueado pelas travas do ambiente) fica "não executável", com o motivo.
- **Rodar o experimento:** as execuções entram numa fila (uma por vez, esperando a vez se o app estiver ocupado) e ficam marcadas com a hipótese. Cada execução é avaliada pelos critérios: reproduz quando **todos** valem. A decisão sai de 2 execuções válidas (ajustável até 5): **confirmada** se o sintoma apareceu em todas, **refutada** se em nenhuma, **inconclusiva** se apareceu em umas e não em outras ou se faltaram execuções válidas (até 2 a mais repõem as inválidas). Uma execução é inválida se não terminou, se uma falha do plano não foi aplicada e revertida ou se não houve requisição medida. O gerador de carga saturado (requisições descartadas depois do aquecimento) não invalida: para uma suspeita de lentidão ou erro, o alvo não acompanhar a carga é o próprio sintoma.
- **Corrigir uma hipótese confirmada** ("Propor correção"): a IA lê o mesmo commit em que levantou a suspeita, recebe a suspeita, o plano, os critérios e o que foi medido na execução que reproduziu o sintoma, e escreve um patch mínimo (conferido com `git apply` contra esse commit). Vira uma tentativa de correção como as da análise: espera aprovação, passa pelo sandbox (build e testes) e abre o PR em rascunho.
- **Re-teste pelo oráculo da hipótese:** depois do PR, as versões atual (A) e corrigida (B) sobem no ambiente efêmero e rodam o **experimento da hipótese** (não o cenário base), com 5 execuções válidas por lado (teto 6) mais 2 de aquecimento. Os **mesmos critérios** são aplicados às execuções de A e de B: **corrigida** se o sintoma apareceu em A e sumiu em todas as válidas de B; **não corrigida** se continuou em B; **inconclusivo** se oscilou ou se nem A reproduziu (a cópia nova não mostrou o problema). O resultado aparece na hipótese (tabela por execução dos dois lados), na tentativa de correção e no comentário do PR, junto da comparação estatística da métrica.
- **Contas novas a cada execução:** o plano pode pedir `usersPerRun` (ver "Usuários por execução" no login), para um sintoma que depende de estado que se esgota: a corrida no limite de chaves por conta só aparece enquanto a conta enche, e o re-teste A/B de uma correção roda o mesmo plano mais de 10 vezes.
- **Invariantes no plano (Etapa 2):** o plano pode trazer invariantes só do experimento (ex.: "maria não lê a chave do joão", conferida a cada 2 s durante a carga e as falhas, com a prova guardada), somadas às do cenário. O critério `invariant_violations` conta as violações na execução inteira (scope `run`) ou só enquanto uma falha esteve ativa (scope `fault`); `request` escolhe a invariante pelo id ou pelo nome. Sem avaliação conclusiva no trecho, o critério fica "não deu para medir". A IA usa invariantes para perguntas de segurança e consistência **sob pressão** (autorização que falha aberta quando o banco cai, limite que estoura sob concorrência).
- **Cenário de regressão:** o experimento de uma hipótese pode ser salvo como cenário normal ("Regressão: ..."), para rodar de novo, num experimento A/B ou no **gate de release**. No gate, além da estatística e dos SLOs, os critérios da hipótese são aplicados às duas versões: o gate **barra** se o sintoma aparece na candidata e não na base (o problema voltou); se aparece nas duas, é registrado como pré-existente e não barra.
- **API:** `POST /api/scenarios/{id}/hypotheses` (gera), `GET /api/hypotheses?scenarioId=`, `GET /api/hypotheses/{id}` (com o cenário derivado e a posição na fila), `PUT /api/hypotheses/{id}/plan`, `POST /api/hypotheses/{id}/run`, `/abort`, `/dismiss`, `/regression-scenario`, `/fix` (propõe a correção), `GET /api/hypothesis-generations?scenarioId=`. Código em `backend/internal/oracle` (plano, critérios e decisão) e `backend/internal/hypothesis` (geração, fila, correção e re-teste). Cenário de demonstração e roteiro: [docs/etapa3](etapa3/README.md).

## Caos

Três modos por cenário (só carga, só caos, carga + caos). No editor, as falhas são blocos numa linha do tempo: arraste para mover, puxe as bordas para mudar a duração (setas do teclado também funcionam). Uma falha por vez neste marco. Falhas e parâmetros (nomes iguais aos do krkn):

- **Latência** (`latency`, `jitter` em ms) e **perda de pacotes** (`loss` em %): `tc netem` aplicado por um container auxiliar que entra na rede do alvo. Vale para o tráfego que sai do alvo, ou seja, as respostas da API.
- **CPU** (`cpu-load-percentage`, `cpu-workers`) e **memória** (`memory-vm-bytes`, ex. `256m`, `1g`, `80%`): um binário estático (`backend/cmd/stressor`) é copiado para dentro do alvo e executado lá, então a carga conta no limite do próprio container. Nada precisa ser instalado na imagem do alvo.
- **Kill/restart:** derruba o container no início do bloco e o sobe de novo no fim.
- Toda falha é revertida no fim do bloco, ao abortar e, se o backend reiniciar no meio, na subida seguinte. Se uma falha não puder ser aplicada ou revertida, a execução para e é marcada como falha.
- No modo só caos, uma **sonda** faz um GET por segundo no endpoint escolhido (ex. `/health`) e mostra latência, disponibilidade e erros, junto com CPU e memória do alvo.
- As faixas das falhas aparecem atrás de todos os gráficos, e os instantes reais de aplicação e reversão ficam salvos com a execução.

## Veredito (sem IA, reproduzível)

Cada cenário tem SLOs editáveis, com sugestão de p95 ≤ 500 ms e erro ≤ 1% nos modos com carga e disponibilidade da sonda ≥ 99% no modo só caos. Cada segundo da execução fica dentro ou fora deles, e a nota de resiliência (0 a 100) segue a ideia do Resiliency Score do krkn:

- cada falha vale 70% pelo tempo dentro dos SLOs enquanto ativa e 30% pela recuperação (cheia até 5 s, zero a partir de 60 s; recuperado = 3 s seguidos dentro dos SLOs);
- com falhas, a nota é 20% linha de base (tempo fora das falhas) + 80% média das falhas; sem falhas, é a porcentagem dos segundos dentro dos SLOs;
- 90 ou mais = resiliente, 70 a 89 = atenção, abaixo de 70 = frágil. Pesos em `backend/internal/verdict`.
- Segundos sem nenhuma resposta (alvo fora do ar) aparecem como lacuna nos gráficos e contam como fora dos SLOs. O timeout por requisição é configurável (padrão 10 s). A exceção é a partida: segundos sem resposta antes da primeira, ainda dentro do aquecimento (usuários virtuais entrando), ficam fora do SLO "p95 da carga".
- Invariantes: um segundo com violação conta como fora dos SLOs, cada invariante é uma conferência própria e uma violação limita a nota a 69 (ver [Invariantes](#invariantes-regras-que-valem-sempre)).

## Análise com IA, sob demanda

O botão "Analisar com IA" manda as evidências da execução (cenário, veredito, falhas com instantes reais, série por segundo com carga, sonda, CPU e memória) e salva um relatório com resumo, ponto de quebra, explicação da nota, efeito de cada falha, causas prováveis e correções.

- **Regressão:** marque uma execução como referência do cenário (☆ no veredito). As próximas análises do mesmo cenário trazem a comparação com ela. Nunca compara com outro cenário ou alvo.
- **Chat** em cada execução: a IA vê a execução, o relatório, a referência e o histórico do mesmo cenário. A conversa fica salva.
- **Código da aplicação:** no cenário, informe o repositório no GitHub (`dono/repo` ou URL), a branch e, se quiser, uma subpasta. Na análise e no chat a IA baixa o commit que estava implantado durante o teste, quando a imagem do alvo o declara (ver "Medição da execução"); sem isso, baixa o topo da branch e o relatório avisa que pode não ser o código que rodou. A cópia fica em cache (os três commits usados por último de cada repositório). A IA, navega no código só com leitura (listar pastas, buscar, abrir até 30 arquivos por análise) e as correções apontam arquivo e linha com link para o GitHub e o trecho proposto. O relatório registra o commit lido. Repositório privado precisa de `GITHUB_TOKEN` no `.env`. Sem repositório, nada muda.
- **Relatório imprimível:** o botão "Imprimir / salvar PDF" na execução gera um relatório em A4, sempre em tema claro, com números, veredito, falhas, gráficos e a análise da IA (sem o chat).
- **Configurações:** escolhe provedor e modelo (padrão Claude Opus 5.5; Sonnet 5.5 e Haiku 5.5 são mais baratos). A camada de provedor (`backend/internal/ai`) é trocável.

## Kubernetes

O app também roda dentro de um cluster KIND local (`make kind-up`). Lá o alvo é um **Deployment** (namespace + nome) em vez de um container:

- **Carga:** o k6 roda como um Job no namespace do app (`nac-k6-<execução>`); o backend lê o dashboard do k6 pelo IP do pod.
- **Falhas pelo Chaos Mesh:** latência e perda viram `NetworkChaos`, CPU e memória viram `StressChaos` e o kill vira `PodChaos pod-kill`. Cada falha tem a opção **um pod (sorteado) ou todos os pods**; o padrão é todos, e no kill é um. O recurso é criado no início do bloco, o app espera o Chaos Mesh confirmar a injeção e apaga no fim. O `duration` do recurso é o bloco + 30 s, uma rede de segurança se o backend cair.
- **Recursos:** CPU e memória somadas de todos os pods do Deployment (metrics-server, que atualiza a cada ~15 s) e um gráfico de **pods prontos x existentes**, que mostra a recuperação depois de um kill. A IA recebe as mesmas colunas.
- No kill do Kubernetes o pod é apagado no início do bloco e o Deployment recria sozinho; o bloco é o tempo em que a recuperação é observada (no Docker o container fica parado até o fim do bloco).
- **Falhas em dependências (fase B):** cada falha tem "Aplicar em": o alvo ou outro Deployment do cluster usado por ele (ex.: `pix/pix-postgres`). A carga continua no alvo e o veredito mede o efeito nele. Latência e perda podem ficar **só no caminho do alvo até a dependência** (NetworkChaos com `target` e `direction: both`, porque o alvo fala com a dependência pelo IP do Service e a regra só casa o IP dos pods na volta): o resto do tráfego segue normal.
- **Falhas só do Kubernetes (fase B):**
  - **Atraso de disco** e **erro de disco** (`IOChaos`): num volume do container (`volume-path`, ex.: `/var/lib/postgresql/data`; o Postgres do pix já sobe com esse volume), com `delay`, `errno` (5 = EIO) e `percent` das operações. Só aparece em operações que vão ao disco: um `SELECT` que o banco já tem em cache não sente, então use carga com escritas. O Postgres do pix guarda os dados num PVC, que sobrevive ao kill do pod.
  - **Erro de DNS** (`DNSChaos`): a resolução de nomes falha para os domínios em `patterns` (ex.: `pix-postgres.*`; vazio = todos). Só afeta conexões novas: um pool já aberto (ex.: Hikari com o banco) continua funcionando.
  - **Atraso HTTP** e **aborto HTTP** (`HTTPChaos`): nas requisições que chegam aos pods, filtradas por `port`, `path` e `method`. Não vale para HTTPS. Exigem o módulo `ebtables` no kernel dos nós, que o **WSL2 não tem**: no KIND sobre o WSL2 elas não são aplicadas.
  - As cores seguem o efeito: atrasos usam a cor da latência e erros a da perda; o rótulo do bloco diz qual é a falha e, se for numa dependência, onde (`@ pix-postgres`, ou `→ pix-postgres` só no caminho).
- **Falha que não confirma:** se o Chaos Mesh não confirma a injeção em 45 s (ou até o fim do bloco, se ele for mais curto), a falha fica marcada como "falhou" (com o erro do Chaos Mesh) e a execução segue com as próximas. O recurso é apagado em segundo plano, sem atrasar as próximas falhas, e, se o Chaos Mesh não o liberar, o app tira o finalizer dele para não deixar nada preso no cluster.
- **Logs e eventos na análise (fase C):** durante a execução o app coleta o log dos containers do alvo e das dependências usadas nas falhas (um stream do log de cada container, aberto assim que o pod aparece e mantido até ele terminar, então um pod apagado pelo kill fica com as linhas até o fim; a instância anterior de um container que reiniciou também entra) e, no fim, os eventos do Kubernetes desses namespaces (Killing, Unhealthy, BackOff...; do Chaos Mesh só Applied, Recovered e erros). Os eventos têm precisão de 1 s, então podem aparecer até ~1 s antes. No Docker entra o log do container alvo. Tudo fica salvo com a execução, aparece em "Logs e eventos" na tela dela (com a falha ativa em cada linha) e vai para a IA resumido: linhas iguais a menos de números juntadas, prioridade para erros, conexões, partidas e paradas, até ~40 mil caracteres.
- **Onde as falhas podem entrar:** o alvo e as dependências nunca podem estar num namespace de sistema (`kube-system` e outros `kube-*`, `chaos-mesh`, `observability`, `cert-manager`, `traefik`, `ingress-nginx`, `gatekeeper-system`, `openshift-*`, `local-path-storage`) nem no do próprio app: a API recusa o cenário ao salvar e ao disparar. Com `ALLOWED_TARGET_NAMESPACES` (valor `guard.allowedTargetNamespaces` do chart), só os namespaces listados são aceitos. O valor `rbac.targetNamespaces` do chart vai além: o backend só recebe permissão de criar falhas nesses namespaces (Role por namespace no lugar do ClusterRole), e o próprio Kubernetes recusa o resto.
- O modo Docker não mudou: `docker compose up` continua igual.

## Observabilidade opcional (Grafana)

Ligue com `make kind-up OBS=1` no KIND. Na Azure ela já vem ligada por padrão (opção do botão Ligar).
```
- O Grafana abre pelo próprio app, em http://localhost:3000/grafana/ (sem login e sem port-forward): o backend repassa para o Grafana do cluster. Há um botão **Grafana** na barra lateral, e cada execução no Kubernetes tem **Abrir no Grafana**, já no intervalo da execução e no serviço alvo.
- Instala a imagem [grafana/otel-lgtm](https://github.com/grafana/docker-otel-lgtm) no namespace `observability`: OpenTelemetry Collector, Prometheus, Tempo, Loki, Pyroscope e Grafana num pod só (~1-2 GB de RAM; dados em emptyDir). Na primeira vez o nó baixa ~1 GB.
- O pix-api passa a carregar o **OpenTelemetry Java agent** e o **Pyroscope Java agent**, sem reconstruir a imagem: um initContainer copia os jars (imagem `deploy/agents`, construída na sua máquina) e o `JAVA_TOOL_OPTIONS` os carrega. Saem métricas da JVM, HTTP e pool do banco a cada 5 s, traces e profiling de CPU e alocação.
- No fim de cada execução no Kubernetes, o backend espera ~10 s e lê da stack, para o alvo e as dependências usadas nas falhas:
  - **Prometheus:** heap, pausas de GC, threads, requisições recebidas (taxa, p95, 5xx), chamadas de saída, pool de conexões (em uso, esperando, tempo de espera), além da lista das outras métricas existentes.
  - **Tempo:** os traces com erro e os lentos (> 200 ms), com os spans que mais pesaram (SQL, exceção).
  - **Pyroscope:** as funções que mais consumiram CPU e as que mais alocaram memória.
- Tudo aparece em "Telemetria da aplicação" na tela da execução, com gráficos e as faixas das falhas, e vai para a IA.
- Rodar `./scripts/kind-up.sh` de novo sem `OBS=1` tira os agentes do pix-api e desliga a leitura (a stack continua instalada; apague com `kubectl delete ns observability`).
- Outros alvos: com `otel.enabled=true` no `deploy/targets/<alvo>.yaml`, o chart passa as variáveis `OTEL_*` (serviço, endpoint OTLP); `otel.java=true` adiciona os agentes. Os svc-* da Dorigao têm a própria instrumentação e ainda não foram ligados.
