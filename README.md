<div align="center">

# 🔥 new-app-chaos

**Teste de carga + chaos engineering + IA, numa tela só.**

Suba carga com k6, injete falhas no meio do teste e receba uma nota de resiliência
e uma análise da IA dizendo o que quebrou, por quê e onde corrigir no código.

[![CI](https://github.com/mtsrodrigues4991/new-app-chaos/actions/workflows/ci.yml/badge.svg)](https://github.com/mtsrodrigues4991/new-app-chaos/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-Vite-61DAFB?logo=react&logoColor=black)
![k6](https://img.shields.io/badge/k6-0.54-7D64FF?logo=k6&logoColor=white)
![Chaos Mesh](https://img.shields.io/badge/Chaos%20Mesh-2.8-E6522C)
![Azure](https://img.shields.io/badge/Azure-AKS-0078D4?logo=microsoftazure&logoColor=white)

<sub>Nome provisório.</sub>

</div>

---

## O que ele faz

| | |
|---|---|
| 📈 **Carga** | Monte os endpoints, ou jornadas com passos em sequência, login dos usuários virtuais, dados gerados e conferências da resposta (importe a collection do Postman), e o perfil (rampa, patamar, pico), em usuários virtuais ou em requisições por segundo fixas. O k6 roda e os gráficos aparecem ao vivo: latência p50/p95/p99, RPS, erros, CPU e memória do alvo. |
| 💥 **Caos** | Arraste falhas numa linha do tempo: latência, perda de pacotes, CPU, memória e kill. No Kubernetes também falhas de disco, DNS e HTTP, inclusive em dependências como o Postgres. |
| 🎯 **Veredito** | SLOs editáveis e uma nota de resiliência de 0 a 100 (inspirada no Resiliency Score do krkn), sem IA e reproduzível. |
| 🛡️ **Invariantes** | Regras que valem sempre, conferidas durante as falhas e sob carga: sem token nunca 2xx, um usuário nunca lê o recurso de outro (BOLA), limite e unicidade do estado. Cada violação guarda a requisição e a resposta como prova e limita a nota. |
| 🤖 **IA** | Relatório sob demanda com ponto de quebra, causas e correções que apontam arquivo e linha do seu repositório. Compara com uma execução de referência e tem chat por execução. |
| ⚖️ **Antes e depois** | Experimento A/B: o mesmo teste contra duas versões, repetido e intercalado, com decisão estatística (melhorou, piorou, sem diferença ou inconclusivo) e teste A/A para medir o ruído do ambiente. |
| 🔧 **Correção** | Uma sugestão da IA vira um patch conferido e, depois que uma pessoa aprova, um PR em rascunho: aplicado num pod isolado, com o build e os testes do repositório passando antes. Depois o app re-testa a versão do PR contra a atual e comenta o resultado estatístico no PR. O merge é sempre seu. |
| 🚦 **Gate de release** | No CI de um PR (GitHub Action reutilizável ou o CLI `nac gate`), a candidata é comparada com a base nos cenários do repositório: aprova, ou barra se piorou ou se quebrou um SLO que passava (conferências e invariantes incluídas). Login do CI sem segredo (token OIDC do GitHub Actions) e histórico no app. |
| 🔭 **Observabilidade** | Opcional: Grafana com Prometheus, Loki, Tempo e Pyroscope. Heap, GC, traces lentos e profiling entram na análise. |

Detalhes de cada funcionalidade em [docs/funcionalidades.md](docs/funcionalidades.md).

---

## Comece aqui

| Você quer... | Vá para |
|---|---|
| **Operar o ambiente que já existe na Azure**: ligar, entrar, rodar as etapas 1 a 4, ver o gate e desligar | 📘 [Guia de operação passo a passo](docs/operacao.md) |
| **Apresentar** o projeto (roteiro da aula de 08/12/2026, com preparação, falas e plano B) | 🎤 [Roteiro da demonstração](docs/demo.md) |
| Rodar na sua máquina ou montar a Azure do zero | [Como rodar](#como-rodar), abaixo |
| Entender cada funcionalidade em detalhe | [docs/funcionalidades.md](docs/funcionalidades.md) |

Cenários e resultados de cada etapa: [etapa0](docs/etapa0/relatorio.md), [etapa0b](docs/etapa0b/relatorio.md),
[etapa1](docs/etapa1/README.md), [etapa2](docs/etapa2/README.md), [etapa3](docs/etapa3/README.md).

---

## Como rodar

Escolha onde quer rodar:

| Modo | Onde | Alvos | Falhas | Melhor para |
|---|---|---|---|---|
| 🐳 **[Docker](#docker-local)** | Sua máquina | Containers Docker | 5 básicas | Começar em 1 minuto |
| ☸️ **[Kubernetes local](#kubernetes-local-kind)** | Sua máquina (KIND) | Deployments | 5 básicas + disco, DNS, HTTP, dependências | Testar o modo Kubernetes completo |
| ☁️ **[Azure](#azure-aks)** | AKS, URL pública com login | Deployments | Igual ao Kubernetes local | Demonstrar para outras pessoas |

> Em todos os modos, a IA precisa de uma chave da Anthropic. Sem ela, todo o resto funciona.

### Docker (local)

**Requisitos:** Docker com Compose.

```bash
git clone https://github.com/mtsrodrigues4991/new-app-chaos.git && cd new-app-chaos
cp .env.example .env          # opcional: preencha ANTHROPIC_API_KEY para a IA
docker compose up --build
```

| Endereço | O que é |
|---|---|
| http://localhost:3000 | Interface. Comece em **Alvos → Criar cenário** no `demo-api` |
| http://localhost:8080/api/health | Backend |
| http://localhost:8081/items | API de exemplo ([collection do Postman](examples/demo-api/postman_collection.json)) |

<details>
<summary>Dicas e problemas comuns</summary>

- **Zerar os dados:** `docker compose down -v` (o histórico fica no volume `app-data`).
- **Primeira execução demora:** o backend baixa a imagem `grafana/k6` (cerca de 1 minuto).
- **Erro "o kernel desta máquina não tem o módulo netem":** rode `sudo modprobe sch_netem`. Para valer a cada boot no WSL, adicione `sch_netem` em `/etc/modules-load.d/`.
- **Repositório privado na análise:** coloque no `.env` um `GITHUB_TOKEN` fine-grained só com *Contents: Read-only*. Repositórios públicos não precisam de token.
- **Custo da IA:** uma execução de 1 minuto manda uns 6 mil tokens. As longas são agrupadas e ficam perto de 20 mil.

</details>

### Kubernetes local (KIND)

**Requisitos:** Docker, `make`, `git` e cerca de 6 GB de RAM livres (no WSL, ajuste `memory=` no `.wslconfig`).

```bash
make kind-tools        # instala kind, kubectl e helm em ~/.local/bin (só na primeira vez)
make kind-up           # cria o cluster com Chaos Mesh, o app e todos os alvos
make kind-up OBS=1     # o mesmo, com a stack Grafana (mais ~2 GB de RAM)
```

Abra http://localhost:3000. Para o Grafana, use o botão **Grafana** na barra lateral (http://localhost:3000/grafana/).

| Comando | O que faz |
|---|---|
| `make kind-app` | Reconstrói e reinstala só o app, depois de mudar o código |
| `make kind-down` | Apaga o cluster e o banco que estava nele |
| `make test` | Testes do backend e checagem de tipos do frontend |

**Alvos instalados**, com a URL base para usar no cenário:

| Alvo | Namespace | URL base |
|---|---|---|
| demo-api | `demo` | `http://demo-api.demo:8080` |
| pix-api + pix-postgres | `pix` | `http://pix-api.pix:8080` ([itau-case-pix](https://github.com/mtsrodrigues4991/itau-case-pix)) |
| svc-pedido, svc-pagamento, svc-catalogo | `dorigao` | `http://svc-pedido.dorigao:8080` (`/api/pedido`, `/api/pagamento`, `/api/catalogo`) |

O banco do pix nasce vazio; o `make kind-up` e o "Ligar" cadastram chaves de exemplo na conta 1234/12345678 (`scripts/pix-seed.sh`), a que os cenários do pix consultam.

<details>
<summary>Opções e problemas comuns</summary>

- **Porta 3000 ocupada:** pare o compose (`docker compose down`) ou use `UI_PORT=3001 make kind-up`.
- **Usar um clone que você já tem:** `PIX_DIR=~/itau-case-pix make kind-up`. Os outros repositórios são clonados em `.targets/`.
- **Instalar só alguns alvos:** `TARGETS="demo-api pix" make kind-up`.
- **Chaves:** o script lê só `ANTHROPIC_API_KEY` e `GITHUB_TOKEN` do `.env` e cria um Secret no cluster.
- **Conferir uma falha por fora:** `kubectl get networkchaos,stresschaos,podchaos -A` durante a execução.
- **Falhas HTTP no WSL2:** não são aplicadas, porque o kernel do WSL2 não tem o módulo `ebtables`. Na Azure funcionam.
- **Desligar o Grafana:** rode `make kind-up` sem `OBS=1`. Para apagar a stack, use `kubectl delete ns observability`.

</details>

### Azure (AKS)

O ambiente fica na Azure com HTTPS e login, e liga e desliga por botões no GitHub Actions. O passo a passo completo de uso, das etapas 1 a 4, está no [guia de operação](docs/operacao.md). Ligado custa cerca de **US$ 0,55/h**. Desligado sobra só a base (IP fixo, registry e estado), cerca de **US$ 4/mês**.

**Para ligar:** em **Actions → Azure - Ligar ambiente → Run workflow**. Leva uns 20 minutos; espere o run ficar verde antes de usar o app (no último passo o backend reinicia com o histórico guardado). O endereço aparece no resumo da execução:

> https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com

**Para desligar:** em **Actions → Azure - Desligar ambiente → Run workflow**. A variável de repositório `AUTO_DOWN=true` (ligada desde 03/12/2026) desliga sozinho todo dia às 2h (Brasília).

**Login:** o usuário `mateus` usa a senha do secret `ADMIN_PASSWORD`. Ele cria contas para convidados em **Usuários**, dentro do app. O login também protege a API e o Grafana.

**Histórico:** o "Desligar" guarda o banco do app na storage account e o "Ligar" devolve. Rodar o "Ligar" com o cluster já ligado devolve o último backup e perde o que rodou depois dele; guarde antes com `scripts/azure-db-backup.sh backup <storage account>`. O banco do pix volta zerado a cada subida.

<details>
<summary>Configurar do zero numa assinatura nova</summary>

1. No Azure Cloud Shell, rode [`scripts/azure-setup.sh`](scripts/azure-setup.sh). Ele cria a identidade do GitHub Actions (OIDC, dona só do resource group) e mostra a cota de vCPU da região.
2. Troque `AZURE_CLIENT_ID`, `AZURE_TENANT_ID` e `AZURE_SUBSCRIPTION_ID` nos workflows `azure-up.yml` e `azure-down.yml`.
3. Crie os secrets do repositório:

   | Secret | Obrigatório | Para quê |
   |---|---|---|
   | `ADMIN_PASSWORD` | sim | Senha do administrador |
   | `ANTHROPIC_API_KEY` | para a IA | Análise e chat |
   | `CODE_GITHUB_TOKEN` | não | IA lendo repositórios privados (só leitura; se o GitHub recusar, o app segue sem ele) |
   | `PR_GITHUB_TOKEN` | para as correções | Token clássico com `repo`, `workflow` e `write:packages`: abre o PR em rascunho, dispara o `nac-build` e baixa as imagens privadas do GHCR. Liga o sandbox e o re-teste na nuvem. Nunca entra num pod |
   | `APP_USERS` | não | Contas extras, uma por linha, no formato `nome:senha` |

4. Rode **Azure - Ligar ambiente**.

</details>

<details>
<summary>Recursos criados na Azure</summary>

| Recurso | Nome | Fica quando desliga? |
|---|---|---|
| Resource group | `new-app` | ✅ |
| IP público + DNS | `new-app-chaos-ingress` | ✅ |
| Container Registry | `newappchaos<sufixo>` | ✅ |
| Storage (estado do Terraform e backup do HTTPS) | `nacstate<sufixo>` | ✅ |
| Identidade do cluster | `new-app-chaos-cluster` | ✅ |
| Orçamento (alerta de US$ 30) | `new-app-chaos` | ✅ |
| AKS (Free) | `new-app-chaos` | ❌ |
| ↳ pool `apps`: app e alvos | 2× Standard_D4as_v4 | ❌ |
| ↳ pool `obs`: Grafana | 1× Standard_D2as_v4 | ❌ |
| ↳ pool `load`: k6 (spot) | 1× Standard_D2as_v4 | ❌ |
| VMs e discos do AKS | RG `new-app-nodes` | ❌ |

Com o cluster ligado: `az aks get-credentials -g new-app -n new-app-chaos`.
A infraestrutura está em [`infra/azure`](infra/azure) (Terraform) e a instalação em [`scripts/azure-deploy.sh`](scripts/azure-deploy.sh).

</details>

### Desenvolvimento sem Docker

<details>
<summary>Backend e frontend direto na máquina</summary>

```bash
# backend (Go 1.25+). As falhas precisam do stressor e de uma imagem com tc
# (a do próprio backend serve: docker compose build backend).
cd backend && go build -o /tmp/stressor ./cmd/stressor
STRESSOR_PATH=/tmp/stressor TOOLS_IMAGE=new-app-chaos-backend go run ./cmd/server

# frontend (Node 22+)
cd frontend && npm install && npm run dev
```

</details>

---

## Arquitetura

```mermaid
flowchart LR
  U([Navegador]) --> F[Frontend<br/>React + Vite]
  F --> B[Backend Go<br/>API + SSE + SQLite]
  B -->|Job / container| K6[k6]
  B -->|tc, stressor, kill<br/>ou Chaos Mesh| T[(Alvo e<br/>dependências)]
  K6 --> T
  B -->|métricas, logs, traces| G[Grafana stack<br/>opcional]
  B -->|evidências + código| AI[Claude]
  B -.->|lê o código| GH[GitHub]
```

<details>
<summary>Estrutura de pastas</summary>

```
backend/             API em Go
  cmd/server/        ponto de entrada
  cmd/nac/           CLI do gate de release (nac gate)
  cmd/stressor/      gerador de CPU/memória copiado para dentro do alvo
  internal/api/      rotas REST, stream ao vivo (SSE) e limites de uso
  internal/auth/     login, sessões e usuários
  internal/runner/   orquestra cada execução, nas plataformas Docker e Kubernetes
  internal/chaos/    falhas no Docker (tc netem, stressor, kill)
  internal/chaosmesh/ falhas no Kubernetes via Chaos Mesh
  internal/verdict/  SLOs e nota de resiliência
  internal/stepexec/ jornadas: passos, coringas e conferências (mesma semântica do script do k6)
  internal/invariant/ invariantes conferidas durante a execução, com prova
  internal/postman/, internal/openapi/  importação de collection e catálogo de rotas
  internal/stats/, internal/experiment/  regra de decisão e experimentos A/B
  internal/patch/, internal/sandbox/, internal/fix/, internal/ghpr/  correção: patch, sandbox, PR, build no CI
  internal/abtest/, internal/ephemeral/  re-teste: cópias A e B no namespace efêmero
  internal/oracle/, internal/hypothesis/  hipóteses: plano, critérios, decisão, correção e re-teste
  internal/gate/     gate de release
  internal/analysis/ evidências, relatório e chat da IA
  internal/ai/       provedor de IA trocável (Claude no MVP)
  internal/coderepo/ leitura do código da aplicação no GitHub
  internal/store/    SQLite
frontend/            React + TypeScript + Vite
examples/demo-api/   API de exemplo
deploy/              KIND, charts Helm, alvos e observabilidade
infra/azure/         Terraform da Azure
scripts/             kind-up/down e azure-*
docs/                guia de operação, roteiro da demo, funcionalidades e resultados por etapa
.github/workflows/   CI, Ligar/Desligar a Azure, nac-build (imagens do alvo) e nac-gate (gate reutilizável)
```

</details>

---

## Roadmap e backlog

### ✅ Feito

- **MVP (Docker):** esqueleto, carga com k6 e gráficos ao vivo, 5 falhas numa linha do tempo arrastável, veredito com nota, análise e chat com IA, relatório imprimível e IA lendo o código no GitHub.
- **MVP2 (Kubernetes local):** KIND + Helm, falhas pelo Chaos Mesh, falhas em dependências, disco, DNS e HTTP, logs e eventos do Kubernetes na IA, stack Grafana opcional, visual novo.
- **MVP plus (Azure):** AKS com URL pública, HTTPS e login, liga e desliga pelo GitHub Actions, k6 em nó spot separado e Grafana isolado dos alvos.
- **Fase 0 da [análise de evolução](docs/analise-evolucao.md), medição confiável:** carga por taxa de chegada, aquecimento, números da execução inteira e por endpoint, versão testada (imagem e commit) em cada execução, IA lendo o commit que rodou e trava de namespaces. Resultado medido em [docs/resultados/fase-0-medicao-confiavel.md](docs/resultados/fase-0-medicao-confiavel.md).
- **Fase 1, antes e depois com estatística:** experimentos A/B e A/A com execuções intercaladas, regra de decisão sem IA (intervalo de 95% por bootstrap, limite prático, guardas e piso de ruído). Prova em [docs/resultados/fase-1-experimentos.md](docs/resultados/fase-1-experimentos.md).
- **Fase 2, da sugestão ao PR:** patch conferido, tentativa com aprovação, sandbox e PR em rascunho. Provada com um PR real: [itau-case-pix#1](https://github.com/mtsrodrigues4991/itau-case-pix/pull/1).
- **Fase 3, re-teste depois do PR:** build das versões A e B, cópias A e B, experimento e comentário no PR.
- **Etapa 0, o ciclo na nuvem:** AKS com Cilium aplicando a rede do sandbox e do namespace efêmero (teste de isolamento com controle positivo), imagens do alvo privadas no GHCR e o ciclo rodando na AKS com o itau-case-pix. Resultado em [docs/etapa0/](docs/etapa0/).
- **Etapa 0b, calibração:** o veredito A/B posto à prova com respostas conhecidas em vários tipos de falha: 7 de 7 corretos depois das correções, e quatro ciclos completos com IA na AKS. Resultado em [docs/etapa0b/](docs/etapa0b/relatorio.md).

- **Etapa 1, fase 1, jornadas:** passos em sequência com variáveis, geradores (celular, CPF, CNPJ, e-mail...), valores guardados da resposta e conferências; conferência reprovada conta como erro e tem SLO próprio; importação de collection do Postman. Detalhes em [docs/funcionalidades.md](docs/funcionalidades.md#jornadas-tráfego-realista).
- **Etapa 1, fase 2, login dos usuários virtuais:** cada usuário virtual entra com um usuário da lista (ex.: `carga0001` a `carga0500` do pix) e manda o token em todas as requisições; passos "sem login" e "entrar como" outro usuário para testes de 401 e BOLA; a importação do Postman traz o login da collection.
- **Etapa 1, fase 3, rotas do alvo (OpenAPI):** catálogo importado do alvo (`/v3/api-docs`) ou de arquivo, com a cobertura do cenário: rotas exercitadas, respostas conferidas e rotas com login testadas sem login e como outro usuário.
- **Etapa 4, gate de release:** `nac gate` + workflow reutilizável `.github/workflows/nac-gate.yml`, decisão sem IA (piora estatística ou SLO que passa na base e reprova na candidata), login do CI pelo token OIDC do GitHub Actions e histórico em "Gates". Detalhes em [docs/funcionalidades.md](docs/funcionalidades.md#gate-de-release-no-ci).

- **Etapa 2, invariantes sob carga e caos:** regras sem tolerância (autenticação, BOLA, consistência, tratamento de erro) conferidas pelo backend durante a execução e no fim, com a prova de cada violação, a fase e a falha ativa; viram conferências do veredito e limitam a nota. Detalhes em [docs/funcionalidades.md](docs/funcionalidades.md#invariantes-regras-que-valem-sempre).
- **Etapa 3, fase 1, hipóteses a partir do código:** a IA lê o código e levanta suspeitas nos três eixos (desempenho, resiliência, segurança), cada uma com um experimento executável; o experimento roda contra o alvo e a hipótese sai confirmada, refutada ou inconclusiva por uma regra sem IA. Detalhes em [docs/funcionalidades.md](docs/funcionalidades.md#hipóteses-a-partir-do-código-motor-de-prova).
- **Etapa 3, fase 2:** tela "Hipóteses" (gerar, ler o trecho de código, editar o plano, rodar e ver a decisão) e login nos planos ("entrar como", "sem login", usuários vítima).
- **Etapa 3, fase 3:** hipótese confirmada vira correção (a IA escreve o patch a partir do que foi medido) e o re-teste A/B roda o experimento da hipótese, julgado pelos mesmos critérios: corrigida, não corrigida ou inconclusivo.
- **Etapa 3, fase 4:** invariantes da Etapa 2 dentro dos planos (critério `invariant_violations`, na execução ou durante a falha) e cenário de regressão no gate de release: o sintoma da hipótese voltar na candidata barra o PR.
- **Etapas 1 a 4 testadas na AKS (05/12/2026):** jornadas com login e BOLA; limite de chaves do pix violado sob carga e caos; a corrida achada pela IA no código, confirmada, corrigida ([pix#16](https://github.com/mtsrodrigues4991/itau-case-pix/pull/16), sintoma 5/5 → 0/5) e re-testada; gate aprovando [pix#13](https://github.com/mtsrodrigues4991/itau-case-pix/pull/13) e barrando [pix#14](https://github.com/mtsrodrigues4991/itau-case-pix/pull/14).

### 📋 Backlog

**Próximo**
- [ ] **MVP3: VMs.** Rodar carga e caos em máquinas virtuais via SSH.

**Produto**
- [ ] Curva de carga desenhável (arrastar os pontos do gráfico de VUs)
- [ ] Falhas combinadas (mais de uma ao mesmo tempo)
- [ ] Falhas de banda e falhas na entrada (ingress)
- [ ] Falhas de disco e DNS também no modo Docker
- [ ] Listas mais ricas e editor de cenário estilo editor de vídeo
- [ ] Instrumentação OpenTelemetry nos alvos svc-* da Dorigao

**Nuvem**
- [x] Histórico persistente na Azure: o banco é guardado na storage account ao desligar e devolvido ao ligar (`scripts/azure-db-backup.sh`). Sem backup periódico: o que rodou desde o último "Desligar" se perde se o cluster for apagado por fora
- [ ] Acesso de visualizador: quem não tem login vê execuções escolhidas, só leitura (para divulgar resultados)
- [ ] Domínio próprio
- [ ] Perfis de acesso (hoje quem entra pode tudo)
- [ ] AWS (EKS)
- [ ] krkn como motor opcional para falhas de nó e zona

**Plataforma** (pesquisas em [docs/pesquisa](docs/pesquisa/))
- [x] CLI do gate no CI (`nac gate` e o workflow reutilizável)
- [ ] CLI completo para rodar dentro do cluster do cliente, sem dados saindo ([pesquisa](docs/pesquisa/cli-privado-isolado.md))
- [ ] Métricas do Prometheus/OpenTelemetry do próprio cliente
- [ ] Gate também no GitLab e integração com Argo Rollouts/Flagger
- [ ] Collection Ansible para orquestrar caos, gate e rollback
- [ ] Outros provedores de IA
- [ ] Open source (Apache-2.0) e SaaS ([plano](docs/pesquisa/plano-saas-profissional.md))

---

<sub>Especificação completa (visão, arquitetura e modelo de dados) em [docs/especificacao.md](docs/especificacao.md).</sub>
