# Etapa 2: invariantes sob carga e caos

Uma **invariante** é uma regra que precisa valer sempre, inclusive durante as falhas e sob carga, sem
tolerância: uma única resposta que a contraria reprova a regra, guarda a requisição e a resposta como
prova e limita a nota a 69. Como funciona: [docs/funcionalidades.md](../funcionalidades.md#invariantes-regras-que-valem-sempre).

## Cenário de demonstração (itau-case-pix)

[`cenario-pix-invariantes.json`](cenario-pix-invariantes.json): 120 s, 40 usuários virtuais (patamar)
logados como `carga0001` a `carga0005` (8 usuários virtuais por conta), cadastrando chaves de e-mail na
própria conta PJ (limite de 20) e consultando-as. Linha do tempo: kill de um pod do `pix-api` aos 30 s e
50 ms de latência só no caminho `pix-api → pix-postgres` dos 70 aos 100 s. Quatro invariantes:

| Invariante | Categoria | Como é conferida | Esperado |
|---|---|---|---|
| Sem token válido, nunca 2xx | autenticação | a cada 2 s, sem cabeçalho e com um JWT de assinatura falsa | mantida |
| João nunca lê a chave da Maria | acesso (BOLA) | a maria cadastra uma chave na preparação; a cada 2 s o joão tenta lê-la pelo id e listar a conta dela | mantida |
| Nenhuma conta PJ passa de 20 chaves | consistência | a cada 3 s e no fim, cada usuário lista a própria conta: no máximo 20 chaves, sem valor repetido | **violada** |
| Entrada inválida nunca vira 500 | tratamento de erro | a cada 5 s, um corpo JSON quebrado tem que voltar 4xx | mantida |

**O achado:** `PixKeyService.incluir` conta as chaves da conta e depois insere, sem trava nem restrição
no banco. Com 8 usuários virtuais na mesma conta, duas requisições veem 19 chaves e as duas gravam. No
teste local (pix com H2, 30 requisições simultâneas numa conta) a conta ficou com **32 chaves para um
limite de 20**. A latência até o banco alarga a janela da corrida. Correções possíveis (assunto da
Etapa 3): `SELECT ... FOR UPDATE` na conta antes de contar, ou um contador na conta com versão
(lock otimista), ou uma restrição no banco.

## Roteiro da demonstração (~10 min)

1. **Ligar** o ambiente (Actions "Azure - Ligar ambiente", ~20 min) e entrar no app.
2. **Criar o cenário:** `APP_PASSWORD=... scripts/etapa2-cenario.sh` (no mesmo cluster, a partir da
   segunda vez use a faixa seguinte de usuários: `scripts/etapa2-cenario.sh "" mateus 6`, que usa
   `carga0006` a `carga0010`; o banco do pix guarda as chaves e uma conta cheia não mostra a corrida).
3. **Mostrar o editor:** seção "Invariantes", abrir "João nunca lê a chave da Maria": preparação
   "entrando como" maria, avaliação "entrando como" joão, conferência "status diferente de 2xx". Mostrar
   os modelos prontos (sem token, recurso de outro usuário, entrada inválida, lista no limite).
4. **Salvar e rodar.** Na aba Gráficos, o indicador "invariantes violadas" e o gráfico "Invariantes"
   (verde = mantida, vermelho = violada, cinza = sem prova) andam junto com as faixas das falhas. Durante
   o kill, as avaliações do pod morto ficam cinza (sem resposta não prova nada) e as de autenticação e
   BOLA continuam verdes.
5. **Resumo:** veredito com uma conferência por invariante; a nota fica limitada a 69 (frágil) por causa
   da violação, mesmo com latência boa. Na tabela "Invariantes", abrir a de limite: a prova mostra o
   `GET` com status 200, a conferência reprovada ("no máximo 20 chaves") e o começo da resposta.
6. **Análise da IA:** ela recebe as provas e o código do pix e aponta a causa (contagem e inserção sem
   trava em `PixKeyService.incluir`).
7. **Desligar** o ambiente (Actions "Azure - Desligar ambiente").

## Resultado na AKS

Ver a seção seguinte, preenchida depois da execução na Azure.
