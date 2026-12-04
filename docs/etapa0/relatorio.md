# Etapa 0: relatório (noite de 03 para 04/12/2026)

**Resultado:** o ciclo de correção fechou na AKS de verdade, com o itau-case-pix, e se reproduziu. Duas
tentativas da mesma correção (tirar o `@Transactional(readOnly = true)` da consulta por filtros) terminaram
em **"melhorou"**: p95 de ~61 ms para ~31 ms (cerca de −49%), com piso de ruído de 1,6%. Antes disso,
dois ciclos não chegaram a um resultado medido e cada um revelou um defeito real de integração, corrigido
em PR (#32 e #33). O cluster ficou ligado 3,75 h no total e foi apagado no fim.

Horários em UTC (Brasília = UTC−3).

## 1. Veredito por critério

| Critério | Veredito |
|---|---|
| Fase 0: "Ligar" consertado e smoke test na AKS | ok |
| Fase 1: Cilium, NetworkPolicy + Pod Security no sandbox e no efêmero, teste de isolamento | ok (0 divergências, com controle positivo) |
| Fase 1: Services, Ingress e Chaos Mesh sem kube-proxy | ok |
| Fase 2: imagem do pix privada no GHCR, construída pelo CI, puxada pelo cluster | ok (com desvio: o build roda no new-app-chaos, ver §4) |
| Fase 3: A/A antes do A/B | ok (5 A/A; o 3º foi contaminado, ver §3) |
| Fase 3: ciclo fechado (um resultado válido do app, comentado no PR) | ok: ciclos 2, 3 e 4 |
| Fase 3: a correção melhorou | ok: ciclos 3 e 4, ganho ~30× o piso |
| Fase 3: reproduzido (2 ciclos, IDs distintos, decisões que não se contradizem) | ok: ciclos 3 e 4 |
| Nada sobra no cluster depois de cada ciclo | parcial: Deployments e Services das cópias somem; o apelido `pix-postgres` (ExternalName) fica, por desenho |
| Fase 4: docs | ok (este PR) |
| Desligar e `az aks show` "não encontrado" | ok |

## 2. Evidência reconferível

| Item | Evidência |
|---|---|
| Causa da falha do "Ligar" | run 47223791467 (tentativas 1 e 2): `setup-helm@v4` sem versão instalou Helm **v4.3.2**; `helm upgrade cert-manager` falhou com conflito de server-side apply com `admissionsenforcer` em `.webhooks[webhook.cert-manager.io].namespaceSelector` |
| PRs no new-app-chaos | [#28](https://github.com/mtsrodrigues4991/new-app-chaos/pull/28) Helm 3 · [#29](https://github.com/mtsrodrigues4991/new-app-chaos/pull/29) Cilium/sandbox/efêmero · [#30](https://github.com/mtsrodrigues4991/new-app-chaos/pull/30) build em outro repositório · [#31](https://github.com/mtsrodrigues4991/new-app-chaos/pull/31) token de leitura vencido · [#32](https://github.com/mtsrodrigues4991/new-app-chaos/pull/32) `max_connections` · [#33](https://github.com/mtsrodrigues4991/new-app-chaos/pull/33) tag de A por tentativa |
| PR no pix (preparação) | [itau-case-pix#2](https://github.com/mtsrodrigues4991/itau-case-pix/pull/2) (Dockerfile com `USER 10001`, `nac-build.yml`) |
| Ligar | 47228978226 (Fase 0, 23:37–23:48) · 47232511866 (Cilium, 00:00–00:13) · atualizações do app com o cluster ligado: 47236947901, 47243500705, 47250160890 |
| Desligar | 47231108387 (23:51–23:57) · **47258179939 (03:18–03:25)**; `az aks show` → `ResourceNotFound` às 23:58:29 e às 03:25:23; grupo `new-app-nodes` também não existe mais |
| Smoke test (Fase 0) | cenário `d23cc00d50822245`, execução `37cdd662a04a627a`: 2.700 req, 0% erro, falha de latência aplicada (21,2 s) e revertida (35,6 s) |
| Cilium sem kube-proxy | DaemonSet `cilium` 4/4, sem DaemonSet `kube-proxy`; Services (ClusterIP, ExternalName), Ingress (login HTTPS pelo smoke do "Ligar") e Chaos Mesh (NetworkChaos aplicada e revertida em todas as execuções do cenário) funcionando |
| Teste de isolamento | [`isolamento-2026-12-04.txt`](isolamento-2026-12-04.txt) (00:14–00:16), saída bruta de `scripts/etapa0-isolamento.sh`: 0 divergências |
| Pacote privado | build de teste 47235536427 (`nac-etapa0-teste`); token anônimo do GHCR negado, manifest anônimo HTTP 403, página pública do pacote HTTP 404; pod no efêmero com `ghcr-pull` baixou a imagem (`sha256:ff39759…`) sob Pod Security restricted |
| Análise da IA | execução `fec641204c90a80b`, 3 correções com patch que aplica; a escolhida foi a nº 1 ("Consulta sem transação explícita", `PixKeyService.java:119`) |
| Ciclo 1 | tentativa `29d592fea40141a1`, [pix#3](https://github.com/mtsrodrigues4991/itau-case-pix/pull/3), builds 47239649911 (A) e 47240097698 (B); falhou: cópia B em CrashLoop ([comentário](https://github.com/mtsrodrigues4991/itau-case-pix/pull/3#issuecomment-7397587187)) |
| Ciclo 2 | tentativa `ef358921b38dbeba`, [pix#4](https://github.com/mtsrodrigues4991/itau-case-pix/pull/4), builds 47244381478 e 47244545171, experimento `ec00f203bd9520f8`: inconclusivo ([comentário](https://github.com/mtsrodrigues4991/itau-case-pix/pull/4#issuecomment-7398729369)) |
| Ciclo 3 | tentativa `5f025f7868f66a7e`, [pix#5](https://github.com/mtsrodrigues4991/itau-case-pix/pull/5), builds 47251189001 e 47251327072, experimento `562bb571ead2da20`, A `sha256:ed83c6eb…`, B `sha256:4645a1c1…`: **melhorou** ([comentário](https://github.com/mtsrodrigues4991/itau-case-pix/pull/5#issuecomment-7399526224)) |
| Ciclo 4 | tentativa `91661ea439364c42`, [pix#6](https://github.com/mtsrodrigues4991/itau-case-pix/pull/6), builds 47255696110 e 47255819641, experimento `ae709bea58ab21e6`, A `sha256:4b830f1f…`, B `sha256:f24eb556…`: **melhorou** ([comentário](https://github.com/mtsrodrigues4991/itau-case-pix/pull/6#issuecomment-7399906895)) |
| Namespace efêmero | `kubectl get all` antes dos ciclos 2 e 3: "No resources found"; depois dos ciclos 2, 3 e 4: só `service/pix-postgres` (ExternalName) |

## 3. A/A e A/B

Cenário `4463a5dea119af52` ("Etapa 0 - pix carga + latência no banco"): GET por agência e conta,
150 req/s por 60 s (10 s de aquecimento), +30 ms só no caminho pix-api → pix-postgres dos 20 aos 50 s.
Métrica principal declarada antes: **p95** da janela estável. Regra do app: ≥ 5 válidas por lado,
teto 10, intercaladas, IC 95% por bootstrap, limite prático 5%.

| Experimento | Tipo | Válidas A/B | Inválidas (motivo) | Mediana A | Mediana B | IC 95% da diferença | Piso | Decisão |
|---|---|---|---|---|---|---|---|---|
| `c0cec8b769762fd0` | A/A 1 | 5/5 | 0 | 91,42 ms | 91,40 ms | −0,70% a +0,22% | 0,70% | sem diferença |
| `96ad6d9e545556dc` | A/A 2 | 5/6 | 1 (k6 descartou 110 req) | 92,06 | 92,09 | −0,03% a +0,29% | 0,29% | sem diferença |
| `88f3707376f8c6f6` | A/A 3 | 10/10 | 0 | 61,82 | 63,29 | −46,5% a +48,8% | 48,8% | inconclusivo (contaminado: rodou junto com o ciclo 1, com o Postgres sem conexões livres) |
| `e6445816ef0e593a` | A/A 4 | 5/6 | 1 (k6 descartou 64) | 91,93 | 92,00 | −0,02% a +0,30% | 0,30% | sem diferença |
| `f24a4b8f9949dd57` | A/A 5 (logo antes dos ciclos 3 e 4) | 5/6 | 1 (k6 descartou 97) | 91,91 | 91,95 | −0,07% a +1,64% | 1,64% | sem diferença |
| `ec00f203bd9520f8` | A/B ciclo 2 | 0/9 | 11 (10× versões diferentes nos pods de A; 1× k6 descartou 102) | – | – | – | 0,30% | inconclusivo |
| `562bb571ead2da20` | A/B ciclo 3 | 6/6 | 2 (k6 descartou 79 e 77) | 61,38 | 31,41 | −49,3% a −23,6% | 1,64% | **melhorou** |
| `ae709bea58ab21e6` | A/B ciclo 4 | 5/5 | 2 (k6 descartou 114 e 76) | 61,87 | 31,21 | −50,4% a −0,5% | 1,64% | **melhorou** |

Guardas nos dois "melhorou": taxa de erro e nota sem diferença; CPU por requisição inconclusiva.

- Cinco A/A **não medem a taxa de falso positivo**: dizem só que, nestes cinco, o cenário não acusou
  diferença onde não havia (o 3º não conta, estava contaminado). O ruído da nota 0-100 não foi medido
  (pediria um A/A à parte com a nota como métrica).
- O ganho medido (~49%) é ~30× o piso de 1,6%. A IA previu "p95 de ~92 ms para menos de 65 ms".
- **As cópias não reproduzem o p95 absoluto do alvo:** a cópia A (mesmo código do alvo) mede ~61 ms, e o
  alvo de verdade ~92 ms. A e B são comparadas entre si e a diferença vale; o número absoluto das cópias
  não é o do alvo. Hipótese não verificada: a falha de latência "só no caminho até a dependência" não
  atrasa os dois sentidos quando o tráfego passa pelo apelido ExternalName.
- O k6 descartou requisições em ~1 de cada 7 execuções (sempre no começo), e essas saíram inválidas.

## 4. O que falhou, por quê, e o que mudou

- **Ciclo 1:** a cópia B entrou em CrashLoop. Sozinha, a mesma imagem sobe. Causa: cada pod do pix abre
  40 conexões (Hikari 40), e alvo + cópia A já somavam 160 contra `max_connections` 100
  (`psql`: `FATAL: sorry, too many clients already`). PR #32: `max_connections=300` e 1 Gi no pix-postgres.
- **Ciclo 2:** as execuções do lado A saíram inválidas ("pods com versões diferentes"). A tag
  `nac-base-<commit>` foi reconstruída com outro digest, e um nó com a tag em cache subiu a imagem antiga
  ao lado da nova. A trava funcionou (nada inválido entrou na conta). PR #33: a tag de A leva o id da tentativa.
- **Análise da IA falhou** com `GitHub recusou o GITHUB_TOKEN (401)`: o `CODE_GITHUB_TOKEN` está vencido.
  PR #31: o deploy confere o token e segue sem ele se o GitHub recusar (o pix é público).
- **Desvio da Fase 2 (de propósito):** o pix é **público**, e a documentação do GitHub diz que um pacote
  publicado pelo `GITHUB_TOKEN` de um workflow herda a visibilidade do repositório: nasceria público, sem
  volta. Como você pediu para usar só o `PR_GITHUB_TOKEN`, o build roda em
  `.github/workflows/nac-build.yml` **do new-app-chaos** (só aceita repositórios do mesmo dono), com o
  cenário apontando `buildRepo`/`buildBranch` (PR #30). Copiar o token para um secret do pix por um
  workflow foi bloqueado pela trava de permissões, e não insisti.
- **O agente do sandbox não rodou** em nenhuma tentativa: o patch da IA aplicou como veio, então só
  checkout, build e testes (`mvn -B -q verify`) rodaram no sandbox. Custo de IA por tentativa: US$ 0.

**Mudanças de infra e como desfazer**

| Mudança | Como desfazer |
|---|---|
| Helm 3.22.1 fixo no "Ligar" e no CI | tirar o `with: version` do `setup-helm` (volta o conflito com o Helm 4) |
| Cilium (`network_data_plane`/`network_policy`) | tirar as duas linhas do `network_profile`; vale no próximo "Ligar" |
| Sandbox e efêmero ligados na nuvem | sem o secret `PR_GITHUB_TOKEN`, o `azure-deploy.sh` não liga |
| Variável `AUTO_DOWN=true` | `gh variable delete AUTO_DOWN` |
| `pix-postgres` com `max_connections=300` e 1 Gi | `deploy/targets/pix-postgres.yaml` |
| Secret de pull `ghcr-pull` no efêmero (criado a cada "Ligar") | some com o cluster |

Segredos criados: nenhum novo. Usados (só os nomes): `PR_GITHUB_TOKEN`, `ADMIN_PASSWORD`,
`ANTHROPIC_API_KEY`, `CODE_GITHUB_TOKEN` (recusado). No pix ficou o `nac-build.yml` do PR #2, que espera um
secret `NAC_GHCR_TOKEN` que não existe e não é usado: pode ser apagado.

## 5. Horas e custo

| Sessão | Ligou | Apagou | Horas |
|---|---|---|---|
| Fase 0 | 23:37:05 (run 47228978226) | 23:57:58 (run 47231108387) | 0,35 |
| Fases 1 a 3 | 00:00:45 (run 47232511866) | 03:25:09 (run 47258179939) | 3,41 |
| **Total** | | | **3,75 h ≈ US$ 2,10** (a ~US$ 0,55/h) |

Confirmação: `az aks show -g new-app -n new-app-chaos` → `ResourceNotFound` às 03:25:23; o grupo
`new-app-nodes` não existe; no `new-app` sobram só a base (registry, identidade, IP e storage).

## 6. Verificado nesta sessão × inferido

**Verificado por ferramenta:** tudo nas tabelas das seções 2, 3 e 5 (logs do Actions, API do app,
`kubectl`, `az`, GHCR anônimo e comentários nos PRs).

**Inferido ou não verificado:** que o pacote nasceria público com o `GITHUB_TOKEN` do pix (documentação do
GitHub, não testado, de propósito); a razão do p95 absoluto menor nas cópias; o funcionamento do agente
de edição na nuvem (não foi acionado); taxa de falso positivo do cenário.

## 7. Riscos e pendências para a Etapa 1

1. Renovar o `CODE_GITHUB_TOKEN` (vencido). O `PR_GITHUB_TOKEN` vence em 7 dias a partir de 03/12.
2. Os PRs em rascunho pix#3 a #6 são da mesma correção: feche os que não quiser (o app não faz merge).
3. O apelido ExternalName fica no namespace efêmero entre ciclos (some no próximo início do backend).
4. Cópias com p95 absoluto diferente do alvo: investigar antes de usar o número das cópias como "o p95 do alvo".
5. O k6 descarta requisições no começo em ~1 de 7 execuções: dá para aumentar os VUs pré-alocados do cenário.
6. O "Ligar" com o cluster já ligado devolve o último backup do banco: faça o backup antes (está no CLAUDE.md).
7. O `PR_GITHUB_TOKEN` também é o pull secret do efêmero: um token de escrita mora num Secret de lá
   (pods não o leem, mas é um segredo de escrita dentro do cluster). Um token só com `read:packages` para o pull seria melhor.
8. O agente do sandbox ainda não rodou na nuvem; o próximo teste dele precisa de um patch que não aplique.
