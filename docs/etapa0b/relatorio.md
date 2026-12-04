# Etapa 0b: relatório (04/12/2026)

**Resultado:** o veredito do experimento A/B foi posto à prova com respostas conhecidas, em quatro tipos
de falha além da latência no banco (perda de pacotes, CPU, kill do Postgres e, sem efeito, memória, kill
de um pod do pix-api e DNS). Na primeira rodada ele errou duas de três, e nos dois casos o erro estava no
app: uma cópia idêntica saiu "piorou" e uma versão claramente pior saiu "inconclusivo". Depois das
correções (PRs #35 a #39), a segunda rodada acertou **7 de 7** (6 de primeira e a cópia idêntica com as
execuções de aquecimento do #39), e os quatro ciclos completos com IA
(análise → patch → PR em rascunho → A/B na AKS) deram vereditos coerentes com o que se sabia ou com o que
a IA tinha previsto. A pendência da Etapa 0 "cópias medem ~61 ms e o alvo ~92 ms" foi explicada: não é
a cópia, é **todo Deployment recém-criado** medindo ~92 ms nas duas primeiras execuções com a falha.

Horários em UTC (Brasília = UTC−3).

## 1. O que foi testado

Alvo: `pix/pix-api` (itau-case-pix, 2 pods, Hikari 40), carga de 150 req/s por 60 s (10 s de aquecimento)
no GET por agência e conta, uma falha dos 20 aos 50 s. Cenários novos:

| Cenário | Falha | Efeito na 1ª execução (p95 da janela estável) |
|---|---|---|
| `2b3dade30ad29441` perda | 10% de perda só no caminho pix-api → pix-postgres | 1,3 → **220 ms**, 0% erro |
| `efd8c86d2c482bb0` CPU | 2 workers a 100% nos pods do pix-api | 1,3 → **51 ms**, 0% erro |
| `632ff29151cc6dbb` memória | 400 MB nos pods do pix-api | nenhum (1,3 ms) |
| `fdb6fbb8271fa1c9` kill de 1 pod | PodChaos pod-kill no pix-api | quase nenhum (0,1% erro) |
| `0c36cea83baa9b7b` kill do Postgres | pod-kill no pix-postgres | **p99 10 s** (timeouts), 1,6% erro, 1.401 descartes do k6 |
| `b4b2a81665fbfa88` DNS | DNSChaos em `pix-postgres.*` | nenhum (o pool já estava aberto) |
| `4463a5dea119af52` latência (Etapa 0) | +30 ms só no caminho até o banco | 1,3 → 61 ms |

## 2. Calibração: o veredito com resposta conhecida

Variações do pix-api criadas à mão no namespace `pix`, com rótulo e Service próprios: `pix-api-bsame`
(cópia idêntica), `pix-api-bpool2` (Hikari com 2 conexões) e `pix-api-bcpu05` (limite de 0,5 CPU).
Mesma regra do app: ≥ 5 válidas por lado, teto 10, limite prático 5%, métrica p95.

| # | Experimento | Esperado | 1ª rodada (código de 04/12 de manhã) | 2ª rodada (com #35–#38) |
|---|---|---|---|---|
| 1 | latência A/A | sem diferença | sem diferença ✅ `062ae2b98b04fcd1` (piso 0,2%) | sem diferença ✅ `87b20849e454420f` (piso 2,0%) |
| 2 | latência, B = cópia idêntica | não difere | **piorou** ❌ `80b37a6af61af192` (+0,18%) | inconclusivo ⚠️ `6f49870c35bde58d` sem aquecimento; **sem diferença** ✅ `78647ddf8b944b33` com 2 de aquecimento por lado (#39) |
| 3 | latência, B = pool 2 | piorou | **inconclusivo** ❌ `56d6ba31f7e6b82d` (0 válidas em B) | piorou ✅ `7513fb248567862c` |
| 4 | CPU A/A | sem diferença | – (abortado para atualizar o app) | sem diferença ✅ `2e3b921dec9924fd` (piso 3,9%) |
| 5 | CPU, B = 0,5 CPU | piorou | – | piorou ✅ `ff17c828c186757e` (45 → 74 ms, +65%) |
| 6 | perda A/A | sem diferença | – | sem diferença ✅ `5e23522bf4aecc5a` (piso 0,6%) |
| 7 | perda, B = pool 2 | piorou | – | piorou ✅ `858da1a82b368118` |

Sem aquecimento, a cópia idêntica dá "inconclusivo" (legítimo, os dados não deixam afirmar). Com as duas
primeiras execuções de cada lado fora da conta, dá "sem diferença". O re-teste já usa isso; num experimento
manual é preciso pedir `warmupRuns` pela API (a tela ainda não tem o campo).

## 3. Defeitos achados e corrigidos

| PR | Defeito | Evidência |
|---|---|---|
| [#35](https://github.com/mtsrodrigues4991/new-app-chaos/pull/35) | Descarte do k6 no **aquecimento** invalidava a execução inteira (~1 de 7 na Etapa 0) | 1ª execução de hoje: t=5–8 s, p95 ~3 s, 67 descartes, todos antes da janela medida |
| [#36](https://github.com/mtsrodrigues4991/new-app-chaos/pull/36) | O pix nascia **sem chaves** a cada "Ligar": o cenário media 100% de 404 (nota 0) | execução `1ae57d7d2d67e5e4`; `scripts/pix-seed.sh` agora roda no "Ligar" e no `kind-up` |
| [#37](https://github.com/mtsrodrigues4991/new-app-chaos/pull/37) | "Piorou" bastava o intervalo excluir zero, mesmo com 0,18% de diferença | calibração 2, 1ª rodada |
| [#38](https://github.com/mtsrodrigues4991/new-app-chaos/pull/38) | Versão lenta demais **trava o gerador**, todas as execuções dela saem inválidas e o resultado era "inconclusivo" | calibração 3: p95 ~1,7 s em B, ~2.400 descartes em toda execução de B |
| [#39](https://github.com/mtsrodrigues4991/new-app-chaos/pull/39) | Deployment **recém-criado** mede diferente nas 2 primeiras execuções com falha; o re-teste sempre compara cópias novas | tabela abaixo |
| [#40](https://github.com/mtsrodrigues4991/new-app-chaos/pull/40) (aberto) | Análise da IA voltou **em branco** (só o ponto de quebra) e foi salva assim | execução `abd96f9c7b649e2a` (CPU), duas vezes seguidas |
| [#41](https://github.com/mtsrodrigues4991/new-app-chaos/pull/41) (aberto) | A IA previu em **p90**, o app não tinha p90 e o re-teste decidiu pelo p95 sem avisar | ciclo 3 (§4) |

**O efeito do Deployment novo** (p95 em ms com +30 ms até o banco; p99 no ciclo 3):

| Deployment | 1ª e 2ª execuções | Depois |
|---|---|---|
| Etapa 0, cópias A dos ciclos 2, 3 e 4 | 92,7 / 92,6 / 93,7 | ~61,5 |
| `pix-api-bsame` recém-criado | 92,25 e 91,77 | ~61,4 |
| `pix-api-bsame` depois de `rollout restart` | 92,62 e 91,83 | ~61,2 |
| `pix-api-bsame` apagado e criado de novo | 92,34 e 91,65 | ~61,2 |
| Ciclo 3 de hoje, cópia B (p99) | 449,1 e 448,0 | ~214 |
| `pix-api` (o alvo) depois de reiniciado | 62,79 e 61,58 | ~61,5 (**não repetiu**) |

O mecanismo não está provado (o alvo reiniciado não repetiu). Por isso o #39 descarta pelas execuções
(duas de aquecimento por lado no re-teste), em vez de tentar adivinhar a causa.

**Medido com uma sonda (psql de um pod com rótulo próprio, NetworkChaos de 30 ms até o pix-postgres):**

| Direção | Pelo nome do Service | Pelo IP do pod |
|---|---|---|
| sem falha | 0,15 ms | – |
| `to` | 0,15 ms (**não atrasa**) | 30,2 ms |
| `from` | 30,3 ms | – |
| `both` (o que o app usa), 3 injeções seguidas | 30,3 / 30,3 / 30,2 ms | – |

Com o Cilium sem kube-proxy, a regra de ida não pega o tráfego endereçado ao IP do Service. O `both` do
app funciona porque a volta é atrasada, e o efeito é **+30 ms por ida e volta**, e não +60. O comentário em
`chaosmesh.go` já previa isso. Isso explica os 61 ms (2 idas ao banco: a consulta e o COMMIT da transação
`readOnly`) e os 31 ms da correção da Etapa 0 (1 ida).

## 4. Ciclos completos com IA

| Ciclo | Cenário | Correção da IA (patch aplicou como veio) | Previsão da IA | Medido (A → B, medianas) | Veredito | Correto? |
|---|---|---|---|---|---|---|
| 1 | kill do Postgres (1600 VUs) | Hikari `connection-timeout: 2000` ([pix#7](https://github.com/mtsrodrigues4991/itau-case-pix/pull/7)) | p99 de 10 s para < 2,5 s | p99 7.093 → **2.003 ms**; erro 0,09% → **5,87%** | **piorou** (pela guarda de erro) `420ba9bebc19b3a4` | sim, pela regra declarada: troca espera longa por erro rápido. A IA acertou o p99 e não previu os erros |
| 2 | perda 10% | `socketTimeout` + `connection-timeout` ([pix#8](https://github.com/mtsrodrigues4991/itau-case-pix/pull/8)) | "nesta falha de 10% não deve mudar nada" | p99 435,96 → 436,02 ms | **sem diferença** `af2f93061e7e2833` | sim (resposta nula prevista) |
| 3 | perda 10% | tirar `@Transactional(readOnly = true)` da consulta, 1 ida ao banco ([pix#9](https://github.com/mtsrodrigues4991/itau-case-pix/pull/9)) | p99 de ~435 para ~220 ms | p95 220,0 → 204,6 (−7%); p99 ~436 → ~214 (−51%) | **melhorou** `2a6e4c66fbe389f6` | sim (a mesma correção já provada na Etapa 0) |
| 4 | CPU (estresse no pix-api) | trocar a imagem `eclipse-temurin:17-jre-alpine` (musl) por `17-jre` (glibc) ([pix#10](https://github.com/mtsrodrigues4991/itau-case-pix/pull/10)) | p95 de ~51 para < 45 ms | p95 50,27 → 48,12 (−4,3%, IC −6,2% a −3,3%) | **inconclusivo** `9a4cd5f5e5df3b34` ("há ganho, mas menor que o limite prático") | sim: o ganho é real mas fica abaixo do dobro do piso de ruído do A/A de CPU (3,9% → 7,8%). A IA superestimou o ganho |

- Nenhum patch precisou do agente do sandbox (todos aplicaram como vieram): custo de IA nas tentativas US$ 0.
  O agente continua sem teste na nuvem; e a API recusa criar tentativa de um patch que "não aplica", então
  hoje ele só roda se o build falhar.
- O A/A do kill do Postgres (`7c82ed0616348f30`, depois do ciclo 1) mediu **piso de 33%** no p99: o
  resultado de cada execução é bimodal (~6,6 s ou ~10 s). A melhora do ciclo 1 (−72%) passa do dobro (66%),
  então o veredito não muda; mas este cenário não serve para medir ganhos pequenos.
- Com 1600 VUs (taxa × timeout) o k6 não descartou nada no kill do Postgres; com 100 VUs descartava 1.401.
- Ciclo 3: a IA disse "p90" como métrica; o app não tinha p90 e usou p95 sem avisar. Deu certo aqui, porque
  a correção era boa; o PR #41 acrescenta o p90.

**Análises da IA** (Opus 5.5, 6 chamadas): kill do Postgres e perda vieram completas, com causa nos logs e
traces e patch que aplica. **DNS**: disse corretamente que nada quebrou porque o pool já estava aberto, e as
sugestões vieram condicionais a outro cenário. **CPU**: voltou em branco duas vezes antes do PR #40; depois do #40 no ar, veio completa na 1ª tentativa (o aviso da 2ª tentativa não chegou a ser exercitado).

**Achado sem correção:** a guarda "CPU por requisição" alterna de uma execução para a seguinte entre ~0,4–0,8 e ~0,003–0,15, nos dois lados (ciclo 4), e por isso sai sempre "inconclusivo". A coleta vem do metrics-server (atualiza a cada ~15 s) e o `steadyCPU` conta como 0 os segundos sem amostra. Causa não confirmada: o cluster já estava desligando quando vi, e os dados por segundo ficaram só no banco guardado.

## 5. Horas, custo e estado final

| Item | Valor |
|---|---|
| Ligar | 10:15:19 (run 47314173734); atualizações do app 11:42 (47327607357), 13:28 (47344127945) e depois do #40/#41 (47372168007); uma atualização cancelada às 11:41 (47327457903), antes de mexer no cluster, porque o backup do banco tinha falhado (faltava `RG=new-app`) |
| Desligar | 16:55:46 (run 47380231882, sucesso). Conferido depois: `az aks show -g new-app -n new-app-chaos` → NotFound; `az group exists -n new-app-nodes` → false. Ficam no RG só ACR, identidade, IP público e storage account (como no fim da Etapa 0) |
| Horas ligadas | 6 h 40 min (teto era 12 h), ~US$ 3,70 de cluster a ~US$ 0,55/h; IA das tentativas US$ 0 (análises da IA cobradas pelo teto diário do app) |
| Mac | reiniciou por volta das 12:15; o caffeinate foi religado e os testes no cluster não pararam |

Rascunhos no pix (sem merge, como combinado): pix#7, #8, #9 e #10, cada um com o comentário do resultado.
No cluster ficaram, até o desligar, as variações `pix-api-bpool2` (e, antes, `bsame` e `bcpu05`); somem
com o cluster.

## 6. Verificado × inferido

**Verificado por ferramenta:** as tabelas das seções 2 a 4 (API do app, `kubectl`, comentários nos PRs),
a sonda de RTT, os horários do Actions.

**Inferido:** a causa do efeito do Deployment novo; que "+30 ms por ida e volta" vale para qualquer
dependência acessada pelo Service no Cilium (medido só no pix-postgres); que 7 de 7 generaliza (cada
calibração rodou uma vez).

## 7. Pendências

1. Investigar a guarda "CPU por requisição" (ver seção 4) com os dados do banco guardado.
2. Campo de aquecimento na tela de experimentos (a API já aceita `warmupRuns`).
3. Avisar quando a métrica que a IA escreveu não existe e o re-teste usa p95.
4. Cenário de kill do Postgres: o piso de 33% pede mais execuções ou outra métrica (nota, erro).
5. Agente do sandbox ainda não testado na nuvem.
6. `PR_GITHUB_TOKEN` vence em 10/12; `CODE_GITHUB_TOKEN` vencido (o pix é público, a análise segue).
