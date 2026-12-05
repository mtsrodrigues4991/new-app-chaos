# Guia de operação: passo a passo no ambiente que já existe

Este guia é para quem vai **operar** o new-app-chaos na Azure, com tudo já criado: a assinatura, o
resource group `new-app`, os workflows do GitHub Actions, os secrets e o itau-case-pix como alvo.
Não precisa instalar nada para os passos 1 a 3; os scripts das etapas 2 e 3 pedem um terminal
(passo 0). Para montar o ambiente do zero numa assinatura nova, veja o [README](../README.md#azure-aks).

O roteiro da apresentação está em [demo.md](demo.md).

**Resumo:** ligar no GitHub Actions (~20 min) → entrar no app → rodar o que quiser (etapas 1 a 4) →
**desligar** no GitHub Actions. Ligado custa ~US$ 0,55/h.

---

## 0. O que você precisa

| Para | Precisa de |
|---|---|
| Ligar, desligar, ver o gate nos PRs | Acesso de escrita ao [new-app-chaos](https://github.com/mtsrodrigues4991/new-app-chaos) e ao [itau-case-pix](https://github.com/mtsrodrigues4991/itau-case-pix) |
| Usar o app | Um usuário do app: `mateus` (senha = secret `ADMIN_PASSWORD`) ou uma conta criada por ele em **Usuários** |
| Scripts das etapas 2 e 3 (opcional) | Terminal com `git`, `curl`, `python3` e um clone deste repositório. Com `az` e `kubectl` logados, os scripts leem a senha do admin sozinhos; sem eles, passe `APP_PASSWORD=...` |

Para o `kubectl` apontar para o cluster (só com ele ligado):

```bash
az login                                              # uma vez
az aks get-credentials -g new-app -n new-app-chaos --overwrite-existing
kubectl get pods -A | head                            # confere
```

---

## 1. Ligar o ambiente

1. Abra **[Actions → Azure - Ligar ambiente](https://github.com/mtsrodrigues4991/new-app-chaos/actions/workflows/azure-up.yml)**.
2. **Run workflow** (branch `main`; deixe "Instalar o Grafana" marcado) → **Run workflow**.
3. Espere o run ficar **verde** (~20 a 25 min). Não use o app antes do fim: no último passo
   ("Devolver o histórico guardado") o backend reinicia com o banco guardado no último "Desligar", e
   isso derruba sessões e execuções em andamento.
4. O endereço aparece no resumo do run: **https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com**

O que volta depois de ligar:

- **Volta igual:** cenários, execuções, experimentos, hipóteses, correções e gates (o banco do app é
  guardado no "Desligar" e devolvido no "Ligar"), o HTTPS e o endereço.
- **Volta zerado:** o banco do **pix** (só com as chaves de exemplo da conta 1234/12345678). Por isso
  as contas `carga*` começam vazias a cada subida.

> ⚠️ **"Ligar" com o cluster já ligado** atualiza o app, mas devolve o **último backup** do banco: o que
> rodou desde o último "Desligar" se perde. Antes, guarde o banco:
> `RG=new-app scripts/azure-db-backup.sh backup <storage account nacstate…>`.

Se o run falhar: abra o passo vermelho. O mais comum é falta de VM spot para o pool `load` (o k6);
rode o "Ligar" de novo. Se ficar pela metade, rode **Desligar** antes de tentar outra vez.

## 2. Entrar no app

1. Abra o endereço e entre com o usuário e a senha.
2. Para convidar alguém: **Usuários** (barra lateral, só o administrador) → criar conta. Todos podem
   tudo; o login também protege a API e o Grafana.
3. **Configurações:** o modelo da IA (padrão Claude Opus 5.5). A IA tem teto de 60 usos por dia na
   nuvem (análises, mensagens de chat, gerações de hipóteses e correções).

Menu lateral:

| Tela | Para quê |
|---|---|
| **Alvos** | Deployments dos namespaces `demo`, `pix` e `dorigao`; "Criar cenário" a partir de um |
| **Cenários** | Carga, jornadas, login, invariantes, falhas, SLOs e código da aplicação |
| **Execuções** | Histórico; cada execução tem gráficos ao vivo, resumo, veredito, IA e chat |
| **Experimentos** | A/B e A/A com decisão estatística |
| **Hipóteses** | Etapa 3: suspeitas da IA a partir do código, experimentos, correção e re-teste |
| **Correções** | Tentativas de correção (patch → aprovação → sandbox → PR em rascunho → re-teste) |
| **Gates** | Etapa 4: os gates de release pedidos pelo CI |
| **Grafana** | Métricas, logs, traces e profiling (se ligado) |

Alvo usado em todos os exemplos: `pix/pix-api`, URL base `http://pix-api.pix:8080`. O pix exige login:
usuários de carga `carga0001` a `carga0500` (senha `carga123`, uma conta PJ cada, limite de **20 chaves**),
e `maria`/`maria123` e `joao`/`joao123` para os testes de acesso.

## 3. Primeira execução (para conferir que tudo funciona)

1. **Cenários** → abra qualquer cenário do pix já salvo (ex.: o do gate, que tem "Usar no gate de
   release" marcado) → **Rodar**.
2. A tela da execução mostra os gráficos ao vivo (latência, RPS, erros, CPU, memória, pods) e, ao
   terminar, a aba **Resumo** com o veredito (nota 0-100), a medição e as conferências.
3. **Analisar com IA** gera o relatório com causas e correções que apontam arquivo e linha do pix.
   **Imprimir / salvar PDF** gera o relatório em A4.

---

## 4. Etapa 1: tráfego realista (jornadas, login, cobertura)

Detalhes: [funcionalidades.md → Jornadas](funcionalidades.md#jornadas-tráfego-realista).

**Pelo editor (recomendado para mostrar):**

1. **Alvos** → `pix/pix-api` → **Criar cenário**. URL base `http://pix-api.pix:8080`.
2. Em **Jornadas** → **Importar collection do Postman** → o arquivo
   [`docs/ITAU.postman_collection.json`](https://github.com/mtsrodrigues4991/itau-case-pix/blob/master/docs/ITAU.postman_collection.json)
   do itau-case-pix. Viram 7 jornadas com 89 conferências; o login da maria vira o **login dos
   usuários virtuais** e o do joao vira "entrar como" (teste de BOLA).
3. Em **Login dos usuários virtuais**, "Gerar uma sequência" (`carga0001`…`carga0500` / `carga123`) e
   mantenha a maria e o joao como "só para entrar como". Cabeçalho `Authorization: Bearer {{token}}`.
4. Em **Rotas do alvo (OpenAPI)** → **Buscar no alvo** (`/v3/api-docs`) → **Buscar**: aparece a cobertura (rotas
   exercitadas, respostas conferidas, rotas com login testadas sem login e como outro usuário).
5. Perfil: patamar, taxa de chegada (ex.: 30 jornadas/s, 20 VUs pré-alocados), 60 s, 10 s de aquecimento.
   Salvar → **Rodar**.
6. No resumo: logins feitos e falhos, taxa de conferências aprovadas (SLO próprio, 99%) e a lista das
   conferências que reprovaram.

**Pronto para usar:** [`docs/etapa1/cenario-pix-login-bola.json`](etapa1/cenario-pix-login-bola.json)
(jornadas "Ciclo da chave" e "Minhas chaves", com "maria não vê" e "sem token = 401"). Para criá-lo
sem o editor, veja [docs/etapa1/README.md](etapa1/README.md).

## 5. Etapa 2: invariantes sob carga e caos

Detalhes: [funcionalidades.md → Invariantes](funcionalidades.md#invariantes-regras-que-valem-sempre)
e [docs/etapa2](etapa2/README.md).

```bash
# cria o cenário com as 4 invariantes, roda (~2,5 min) e imprime o veredito
scripts/etapa2-cenario.sh --run "" 51          # contas carga0051 a carga0055
```

- O segundo argumento é a **faixa** de usuários. Cada repetição no mesmo cluster precisa de contas
  vazias: use a faixa seguinte (56, 61, 66...). Evite 1 a 50 (Etapa 1 e gate) e 200 a 500 (Etapa 3).
- Sem o `--run`, só cria o cenário; rode pela tela para mostrar ao vivo.
- **Esperado:** "Nenhuma conta PJ passa de 20 chaves" **violada** (contas com 21-24 chaves), as outras
  três mantidas, nota limitada a 69 ou menos. Na aba Resumo, a tabela **Invariantes** mostra a prova
  (requisição, resposta e conferência reprovada).

## 6. Etapa 3: hipóteses a partir do código

Detalhes: [funcionalidades.md → Hipóteses](funcionalidades.md#hipóteses-a-partir-do-código-motor-de-prova)
e [docs/etapa3](etapa3/README.md).

O cenário **"Pix: hipóteses (Etapa 3)"** já existe no app, com a hipótese da corrida no limite
**confirmada**, a correção (PR em rascunho [pix#16](https://github.com/mtsrodrigues4991/itau-case-pix/pull/16))
e o re-teste **"Corrigida"**. Para usar o que existe, vá direto ao passo 2.

1. *(só se precisar de um cenário novo)* `scripts/etapa3-cenario.sh --gerar` cria o cenário e gera as
   hipóteses (2 a 5 min, 1 uso de IA).
2. **Hipóteses** → escolha o cenário → **Gerar hipóteses a partir do código** (as novas se somam às antigas). A IA
   devolve de 3 a 6 suspeitas em desempenho, resiliência e segurança, com o trecho do código (link
   para arquivo e linha) e um plano executável.
3. Abra uma hipótese → confira o plano (pode **Editar o plano (JSON)**; o plano pronto da corrida está
   em [`docs/etapa3/plano-corrida-limite.json`](etapa3/plano-corrida-limite.json)) → **Rodar experimento** (~3 min, 2 execuções). Decisão sem IA: **confirmada**, **refutada** ou **inconclusiva**.
4. Hipótese confirmada → **Propor correção** (1 a 3 min, 1 uso de IA) → em **Correções**, **Aprovar e rodar**
   (só o administrador) → sandbox com build e testes (5 a 10 min) → PR em rascunho no pix.
5. O **re-teste** começa sozinho depois do PR: builds no CI, cópias A e B no namespace efêmero e o
   experimento da hipótese dos dois lados (**35 a 45 min**). Resultado no cartão "Re-teste da
   correção" da hipótese, na tentativa e num comentário no PR: **corrigida**, **não corrigida** ou
   **inconclusivo**.
6. **Salvar como cenário de regressão** e marcar "Usar no gate de release": se um PR futuro trouxer o
   sintoma de volta, o gate barra.

## 7. Etapa 4: gate de release no CI

Detalhes: [funcionalidades.md → Gate](funcionalidades.md#gate-de-release-no-ci).

O itau-case-pix já chama o gate em todo PR para `master`
([`.github/workflows/nac-gate.yml`](https://github.com/mtsrodrigues4991/itau-case-pix/blob/master/.github/workflows/nac-gate.yml)),
com `if-offline: skip`: com o cluster **desligado** o job passa com o aviso "o PR não foi medido".

Com o cluster **ligado**:

1. Abra um PR no pix (ou, num PR aberto, **Checks → Gate de release → Re-run all jobs**).
2. O job "Gate de release" entra com o token OIDC do GitHub (sem segredo) e pede o gate ao app.
3. No app, **Gates** mostra as etapas: construindo base e candidata → subindo as cópias → medindo
   (~20 a 30 min por cenário; um gate por vez, os outros esperam na fila).
4. Resultado: job **verde** (aprovado) ou **vermelho** (barrado), relatório no resumo do job, comentário
   no PR e a linha em **Gates** com link para o experimento.

PRs de demonstração, deixados abertos de propósito:

| PR | Mudança | Resultado medido em 05/12 |
|---|---|---|
| [pix#13](https://github.com/mtsrodrigues4991/itau-case-pix/pull/13) | mensagem de erro mais clara | ✅ **Aprovado** (p95 92,7 → 91,9 ms) |
| [pix#14](https://github.com/mtsrodrigues4991/itau-case-pix/pull/14) | pool do Hikari de 40 para 2 conexões | ⛔ **Barrado** (candidata satura: p95 ~1,3 s, ~3.100 requisições descartadas por execução) |

Fora do GitHub Actions, o mesmo gate pelo CLI (sai 0 = aprovado, 1 = barrado, 2 = sem decisão):

```bash
cd backend && go build -o /tmp/nac ./cmd/nac
NAC_USER=mateus NAC_PASSWORD=... /tmp/nac gate --url https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com \
  --repo mtsrodrigues4991/itau-case-pix --base <sha da base> --head <sha do PR> [--pr 14]
```

## 8. Desligar (sempre)

1. **[Actions → Azure - Desligar ambiente](https://github.com/mtsrodrigues4991/new-app-chaos/actions/workflows/azure-down.yml)** → **Run workflow**.
2. Ele guarda o banco do app na storage account e apaga o cluster (~10 min). Sobram só a base
   (IP, registry, estado), cerca de US$ 4/mês.
3. Rede de segurança: com `AUTO_DOWN=true` (variável do repositório) o "Desligar" roda sozinho todo
   dia às **02:00 de Brasília**. Não conte com ele: desligue ao terminar.

Espere uma execução, um re-teste ou um gate terminar antes de desligar: o que estiver rodando se perde.

---

## Tempos e custos de referência

| Ação | Tempo | IA |
|---|---|---|
| Ligar | 20 a 25 min | — |
| Execução de 60 s | ~1,5 min | — |
| Análise da IA / mensagem no chat | 30 s a 2 min | 1 uso |
| Experimento A/B (5 a 10 execuções por lado) | 15 a 30 min | — |
| Gerar hipóteses | 2 a 5 min | 1 uso |
| Experimento de uma hipótese | ~3 min | — |
| Propor correção + sandbox + PR | 10 a 15 min | 1 uso + agente (até US$ 3) |
| Re-teste A/B da correção | 35 a 45 min | — |
| Gate de um cenário | 20 a 30 min | — |
| Desligar | ~10 min | — |

## Problemas comuns

| Sintoma | O que fazer |
|---|---|
| Login some ou execução cai uns 12 min depois de o app responder | O "Ligar" ainda não terminou (o backend reinicia no último passo). Espere o run ficar verde |
| Login do app não aceita a senha | A senha é a do secret `ADMIN_PASSWORD` no momento do último "Ligar" |
| Jornadas de cadastro reprovam no pix ("cria" com conferência reprovada) | Contas `carga*` já com 20 chaves. Use outra faixa de usuários ou "Usuários por execução" |
| Execução avisa "requisições descartadas" | O alvo não acompanhou a taxa pedida: aumente os VUs pré-alocados ou baixe a taxa. Num experimento, conta como saturação |
| Job do gate verde com "o PR não foi medido" | O cluster estava desligado (`if-offline: skip`). Ligue e use "Re-run all jobs" |
| Gate parado em "na fila" | Outro gate, experimento ou re-teste está rodando; um por vez |
| A IA não responde | Teto diário (60) atingido, ou `ANTHROPIC_API_KEY` ausente/vencida |
| Correção não abre PR | Build ou testes falharam no sandbox nas 3 rodadas, ou o patch saiu do escopo (até 5 arquivos e 200 linhas, sem CI/segredos/autenticação/migrações). O log de cada rodada está em **Correções** |
