# Roteiro da demonstração (aula de terça, 08/12/2026)

**A ideia em uma frase:** o new-app-chaos põe carga e falhas na aplicação, mede com regras sem IA, usa
a IA para ler o código e levantar suspeitas, **prova** ou derruba cada suspeita com um experimento, e
leva o resultado até o PR e até a porta do merge no CI.

Duração: **~35 min de fala**, mais perguntas. Ao vivo só o que cabe em poucos minutos (uma execução,
a geração de hipóteses, um experimento curto); o que leva 20 a 45 min (re-teste, gates) já está
pronto no app e nos PRs do pix. Como operar cada tela: [operacao.md](operacao.md).

---

## Véspera (segunda, 07/12), sem ligar o cluster

- [ ] Os PRs da demo continuam abertos no pix: [#13](https://github.com/mtsrodrigues4991/itau-case-pix/pull/13)
      (gate aprova), [#14](https://github.com/mtsrodrigues4991/itau-case-pix/pull/14) (gate barra) e
      [#16](https://github.com/mtsrodrigues4991/itau-case-pix/pull/16) (correção da corrida, rascunho, com o
      comentário do re-teste).
- [ ] O "Desligar" mais recente terminou verde (o banco do app, com tudo o que foi rodado, está guardado).
- [ ] Ensaiar a fala com este roteiro e o [relatório da Etapa 0b](etapa0b/relatorio.md) (calibração 7/7).
- [ ] Saber a senha do usuário `mateus` (secret `ADMIN_PASSWORD`).

## No dia, antes da aula

| Quando | O quê |
|---|---|
| **T − 75 min** | Actions → **Azure - Ligar ambiente** → Run workflow. Esperar ficar **verde** (~20-25 min) |
| T − 50 min | Entrar no app. Conferir que as telas **Hipóteses**, **Correções** e **Gates** mostram os resultados de 05/12 (o banco voltou) |
| T − 45 min | Rodar um cenário do pix de 60 s (aquece o alvo e confere que o k6 sobe no nó spot) |
| T − 40 min | Criar o cenário da Etapa 2 sem rodar: `scripts/etapa2-cenario.sh "" 51` (contas `carga0051`-`0055`, vazias) |
| T − 35 min | Plano B: salvar em PDF (**Imprimir / salvar PDF**) as execuções que vai mostrar |
| T − 15 min | Abrir as abas abaixo, nesta ordem |

Não dispare gate nem re-teste antes da aula: eles ocupam a fila (uma medição por vez) por 20 a 45 min,
e a execução ao vivo da Etapa 2 ficaria esperando.

**Abas** (app = https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com):

1. App → **Execuções**, numa execução do pix **com falha** e análise da IA (ex.: a de +30 ms no banco).
2. App → **Cenários** → editor de um cenário novo do `pix/pix-api` (para importar a collection ao vivo),
   e o arquivo [`ITAU.postman_collection.json`](https://github.com/mtsrodrigues4991/itau-case-pix/blob/master/docs/ITAU.postman_collection.json) baixado.
3. App → **Cenários** → o cenário da Etapa 2 criado em T − 40.
4. App → **Hipóteses** → cenário "Pix: hipóteses (Etapa 3)" → a hipótese da corrida no limite com o selo
   **Corrigida** (`#/hipoteses/246be626a2405b24`, se o link não abrir, ache pela tela).
5. GitHub → [pix#16](https://github.com/mtsrodrigues4991/itau-case-pix/pull/16) (comentário do re-teste).
6. GitHub → [`nac-gate.yml` do pix](https://github.com/mtsrodrigues4991/itau-case-pix/blob/master/.github/workflows/nac-gate.yml).
7. App → **Gates** (pix#13 aprovado e pix#14 barrado).
8. GitHub → [pix#14](https://github.com/mtsrodrigues4991/itau-case-pix/pull/14) (job vermelho e comentário do gate).

---

## Na aula

### 1. O problema (2 min)

"Teste de carga e chaos engineering costumam ser manuais, rodados de vez em quando, e o resultado é
um gráfico que alguém interpreta. Aqui eles viram **prova**: uma regra sem IA decide se piorou, se a
suspeita se confirma e se o PR pode entrar. A IA só lê o código e sugere; quem decide são números."

Mostrar a arquitetura no [README](../README.md#arquitetura): app em Go + React na AKS, k6 num nó spot,
Chaos Mesh para as falhas, Claude para análise, GitHub para código e PRs.

### 2. Carga + caos + veredito + IA (5 min) — aba 1

- Gráficos por segundo (p95, RPS, erros, CPU, pods prontos) com a **faixa da falha** atrás.
- **Veredito**: SLOs editáveis e nota 0-100 inspirada no Resiliency Score do krkn, sem IA e reproduzível.
- **Medição**: imagem e commit que rodaram, números da janela estável.
- **Relatório da IA**: ponto de quebra e correções com **arquivo e linha** do pix (o link abre o GitHub
  no commit que rodou). O chat por execução, se perguntarem.

### 3. Etapa 1: tráfego realista com identidades (5 min) — aba 2

1. **Importar collection do Postman** ao vivo: 45 requisições viram 7 jornadas com 89 conferências.
2. Mostrar uma jornada: gerador `{{$celular}}`, "guardar da resposta" (`id`), conferências.
3. **Login dos usuários virtuais**: cada usuário virtual é um `carga0001`…`carga0500`; o joao vira
   "entrar como" (BOLA: "o joao não vê a chave da maria").
4. **Rotas do alvo (OpenAPI)** → Buscar: a cobertura (rotas exercitadas, respostas conferidas, rotas
   com login testadas sem login e como outro usuário).
5. Sem rodar. Resultado já medido: "maria não vê" 332/332 e "sem token = 401" 332/332 ([etapa1](etapa1/README.md)).

### 4. Etapa 2: invariantes sob carga e caos (6 min) — aba 3

1. **Rodar** o cenário logo no começo do bloco (~2,5 min) e falar enquanto roda.
2. Editor, seção **Invariantes**: "sem token nunca 2xx", "joão nunca lê a chave da maria", "conta PJ
   nunca passa de 20 chaves", "entrada inválida nunca vira 500". Tolerância zero, conferidas a cada 2-3 s
   **durante** um kill de pod e +50 ms no banco.
3. Ao vivo: gráfico **Invariantes** (verde, vermelho, cinza = sem prova durante o kill) alinhado às falhas.
4. No fim: limite de 20 **violado** (contas com 21-24 chaves), nota limitada a 69. Abrir a **prova**
   (requisição, resposta, conferência reprovada).
5. Causa no código: `PixKeyService.incluir` conta e depois insere, sem trava. Duas requisições veem 19
   chaves e as duas gravam. "A Etapa 3 encontra isso sozinha a partir do código."

### 5. Etapa 3: hipóteses a partir do código (8 min) — abas 4 e 5

1. **Gerar hipóteses a partir do código** ao vivo (2 a 5 min, segue em segundo plano). Explicar enquanto
   gera: a IA navega no código só com leitura, cita só arquivo e linha que abriu, e o app confere a citação.
2. Na hipótese da corrida (já rodada): previsão, plano (200 jornadas/s, 5 contas novas por execução,
   +20 ms entre o pix e o Postgres para alargar a janela) e **Confirmada**: o sintoma apareceu nas
   2 execuções válidas.
3. **Correção**: a IA escreveu o patch (`@Lock(PESSIMISTIC_WRITE)` na conta antes de contar), uma pessoa
   aprovou, o sandbox rodou build e testes isolado da rede interna, e o app abriu o PR em rascunho (pix#16).
4. **Re-teste**: cartão "Re-teste da correção". A versão atual reproduziu o sintoma em **5 de 5**, a
   corrigida em **0 de 5** → **Corrigida**. Na aba 5, o mesmo resultado comentado no PR.
5. **O ponto honesto**: a correção tem custo. Na mesma carga, o p95 subiu de 104 para 329 ms (o lock
   serializa as inclusões na mesma conta) e o erro caiu de 19% para ~0%. O app mede as duas coisas
   separadas: o **sintoma** sumiu, a **latência** piorou. Quem decide o trade-off é a pessoa, com números.
6. Se a geração ao vivo terminou: abrir uma hipótese nova de **segurança** e mostrar o plano
   ("entra como joao" ou "sem login"). Rodar só se sobrar tempo (~3 min).

### 6. Etapa 4: gate de release no CI (6 min) — abas 6, 7 e 8

1. Aba 6: o pix chama o gate em 5 linhas de YAML. **Nenhum segredo**: o job entra com o token OIDC do
   GitHub Actions, e o app só aceita repositórios da lista.
2. Aba 7, **Gates**: o que o gate faz sozinho, base e candidata construídas pelo mesmo pipeline, cópias
   recém-criadas lado a lado (o alvo de verdade não é tocado), execuções intercaladas com aquecimento,
   intervalo de 95% e limite prático de 5%.
3. **pix#13** (mensagem de erro mais clara): ✅ **Aprovado**, p95 92,7 → 91,9 ms, "sem diferença".
4. **pix#14** (pool do Hikari de 40 para 2, "para economizar no Postgres"): parece inofensivo no code
   review. ⛔ **Barrado**: a candidata não aguenta a carga (p95 ~1,3 s, ~3.100 requisições descartadas
   por execução). Aba 8: job vermelho e comentário no PR.
5. O gate também barra se um **SLO que passava na base reprova na candidata** (conferências da Etapa 1,
   invariantes da Etapa 2) e se o **sintoma de uma hipótese** salva como regressão volta (Etapa 3).

### 7. Fechamento (3 min)

- **O que é provado e o que não é:** a IA só suspeita. Confirmar, refutar, "corrigiu" e "barrou" saem de
  uma regra reproduzível. O veredito A/B foi calibrado com respostas conhecidas (7 de 7 na
  [Etapa 0b](etapa0b/relatorio.md)) e o ruído A/A medido (≤ 1,6%).
- **Limites:** A e B dividem o mesmo Postgres no ambiente efêmero; 5 a 6 execuções por lado pegam um
  sintoma que se repete, não um de 1 em 20; um gate leva 20 a 30 min.
- **Próximos passos:** CLI para rodar dentro do cluster do cliente, sem dados saindo
  ([pesquisa](pesquisa/cli-privado-isolado.md)), e o plano do SaaS ([pesquisa](pesquisa/plano-saas-profissional.md)).

## Depois da aula

- [ ] Actions → **Azure - Desligar ambiente** → Run workflow (guarda o banco). Conferir que ficou verde.

---

## Plano B

| Problema | O que fazer |
|---|---|
| O "Ligar" falhou ou atrasou | Mostrar pelo GitHub: comentários do gate nos [pix#13](https://github.com/mtsrodrigues4991/itau-case-pix/pull/13) e [#14](https://github.com/mtsrodrigues4991/itau-case-pix/pull/14) e do re-teste no [#16](https://github.com/mtsrodrigues4991/itau-case-pix/pull/16), os PDFs salvos e os relatórios em [etapa0](etapa0/relatorio.md) e [etapa0b](etapa0b/relatorio.md) |
| A execução da Etapa 2 não violou o limite | A corrida depende de pressão. Mostrar a execução de 05/12 (`#/execucoes/8945f6d842d338ee`: limite violado 40/40, nota 46) |
| A geração de hipóteses demorou ou falhou | Mostrar as 5 hipóteses já geradas no mesmo cenário |
| O k6 não sobe (nó spot recolhido) | Esperar 2-3 min (o pool `load` recria o nó) ou mostrar execuções salvas |
| Sessão caiu no meio | O "Ligar" ainda não tinha terminado; entrar de novo |

## Perguntas prováveis

- *Por que não deixar a IA decidir?* Porque a decisão precisa ser reproduzível e auditável. A IA erra e
  muda de resposta; o intervalo de 95% por bootstrap com semente fixa dá o mesmo resultado sempre.
- *E se a IA inventar um arquivo ou linha?* O app confere cada citação no commit lido; arquivo
  inexistente fica marcado. A hipótese só vale se o experimento reproduzir o sintoma.
- *O agente da correção pode fazer estrago?* Roda num pod sem conta de serviço, sem root, sem acesso à
  rede interna, só com ferramentas de arquivo, com teto de custo, e precisa de aprovação humana antes. O
  PR sai em rascunho; o merge é sempre de uma pessoa.
- *Cluster desligado barra os PRs?* No pix, não (`if-offline: skip`): o job passa com o aviso "o PR não
  foi medido". Em produção seria `fail`.
- *Inconclusivo?* Barra por padrão. É um resultado legítimo: os dados não bastam.
- *Fora do GitHub?* CLI `nac gate` com usuário e senha; sai 0, 1 ou 2.
- *Quanto custa?* ~US$ 0,55/h ligado, ~US$ 4/mês desligado. Cada uso da IA é uma análise, geração ou
  correção (teto de 60 por dia na nuvem).
