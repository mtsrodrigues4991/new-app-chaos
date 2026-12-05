# Etapa 3: hipóteses a partir do código

A IA lê o código do alvo e levanta **suspeitas** nos três eixos (desempenho, resiliência, segurança).
Cada suspeita vem com um **experimento executável** (carga, falhas, conferências e invariantes) e
com **critérios** que descrevem o sintoma. Quem confirma ou refuta é uma regra sem IA, sobre o que
foi medido. Uma hipótese confirmada vira **correção** (patch → sandbox → PR em rascunho), e o
re-teste A/B roda **o mesmo experimento** nas versões atual e corrigida, julgado pelos **mesmos
critérios**: corrigida, não corrigida ou inconclusivo. Salva como cenário de regressão, a hipótese
entra no **gate de release**: se o sintoma voltar num PR, o gate barra.

Como funciona em detalhe: [docs/funcionalidades.md](../funcionalidades.md#hipóteses-a-partir-do-código-motor-de-prova).

## Cenário base (itau-case-pix)

`scripts/etapa3-cenario.sh` cria o cenário a partir do da Etapa 2, com três diferenças:

- **login com `carga0011` a `carga0500` e 5 usuários por execução**: cada execução começa com
  5 contas novas (8 usuários virtuais por conta). Sem isso, a segunda execução encontraria as
  contas já cheias, e a corrida no limite de chaves só aparece enquanto a conta enche;
- **sem a invariante de limite**, que olha contas fixas. A IA tem que achar o problema no código;
- **código configurado** para a correção automática e o re-teste: `mvn -B -q verify` em
  `maven:3.9-eclipse-temurin-17`, build pelo `nac-build.yml` do new-app-chaos e imagem privada
  `ghcr.io/mtsrodrigues4991/itau-case-pix`.

Plano pronto para a corrida no limite, caso a IA não levante essa suspeita ou proponha um plano pior:
[`plano-corrida-limite.json`](plano-corrida-limite.json). Cole no "Editar plano" de qualquer
hipótese de desempenho ou de consistência. Ele faz 5 contas por execução, cadastra chaves a 200
jornadas/s com 40 usuários virtuais (8 por conta) por 40 s, com +20 ms de latência entre o pix e o
Postgres desde o segundo 0 e sem aquecimento, e confere a lista da própria conta (`count_max 20` e
`unique`). O sintoma é `checks_failed > 0` na jornada "Confere o limite". Por que assim (teste na
AKS em 05/12): as contas enchem no primeiro segundo, então a pressão tem que estar lá desde o
início. A 20 jornadas/s a hipótese saiu refutada (0 de 2); a 200 sem latência, inconclusiva (1 de 2);
com a latência, que alarga a janela entre o `count` e o `insert`, **confirmada** (2 de 2, as 10 contas
com 21 a 24 chaves).

## Tempos (para planejar a aula)

| Passo | Tempo |
|---|---|
| Gerar hipóteses | 2 a 5 min (1 uso de IA) |
| Rodar um experimento (2 execuções de 60 s + intervalo) | ~3 min |
| Propor correção | 1 a 3 min (1 uso de IA) |
| Aprovar → sandbox (build e testes) → PR | 5 a 10 min |
| Re-teste A/B (2 builds no CI + 2×(2 aquecimento + 5 a 6) execuções) | 35 a 45 min |
| Gate com o cenário de regressão | ~35 min |

O re-teste e o gate não cabem ao vivo. Rode tudo **antes** da aula e, na demonstração, faça ao
vivo só a geração e um experimento. Depois, mostre o ciclo já completo.

## Roteiro da demonstração (~12 min)

O roteiro da aula inteira, com todas as etapas, está em [docs/demo.md](../demo.md).

1. **Antes da aula** (no mesmo dia, cluster ligado):
   - `scripts/etapa3-cenario.sh --gerar` (cria o cenário e gera as hipóteses);
   - rode a hipótese da corrida no limite (ou cole o plano pronto e rode), proponha a correção,
     aprove, espere o PR e o re-teste; salve como cenário de regressão e marque "gate".
2. **Mostrar a geração ao vivo** (menu **Hipóteses**, escolher o cenário, "Gerar hipóteses"). Enquanto
   gera, explicar: a IA navega no código com as mesmas ferramentas da análise (listar, buscar, abrir)
   e só cita arquivo e linha que abriu. O app confere cada citação no commit.
3. **Uma hipótese de segurança** (eixo security): o trecho de código, a previsão e o plano com
   "entra como joao" ou "sem login". Rodar ao vivo (~3 min, carga baixa).
4. **A hipótese da corrida** (já rodada): decisão "Confirmada, o sintoma apareceu nas 2 execuções
   válidas", com a tabela de execuções e o que cada critério mediu (ex.: 4 conferências reprovadas
   em "no máximo 20 chaves").
5. **A correção**: abrir a tentativa (patch, sandbox, PR em rascunho no pix) e o cartão **Re-teste
   da correção** na hipótese, com A ("sintoma em 5 de 5") e B ("não apareceu em nenhuma"). O selo
   fica **Corrigida**. No PR, o comentário traz a tabela estatística e o "Sintoma da hipótese:
   ✅ Corrigida".
6. **O gate**: o cenário de regressão no gate de release (Etapa 4). Se um PR futuro tirar a trava, o
   sintoma volta só na candidata e o gate barra com "o sintoma da hipótese voltou na candidata".
7. **Desligar** o ambiente (Actions "Azure - Desligar ambiente").

## O que a demonstração prova (e o que não prova)

- A IA **só suspeita**. Confirmar, refutar e "corrigiu" saem de números medidos por uma regra que
  não usa IA e que se pode reproduzir. Uma suspeita que aparece numa execução e some na outra fica
  **inconclusiva**, não confirmada.
- O re-teste mede **o sintoma**, não só a métrica: uma correção que melhora o p95 mas deixa a
  corrida não passa como "corrigida".
- Limites: o ambiente efêmero divide o banco com o alvo (A e B usam o mesmo Postgres), então o
  estado do banco é a fonte de ruído principal (daí os usuários por execução). E 5 a 6 execuções por
  lado detectam um sintoma que se repete, não um que aparece em 1 de 20.

## Resultado na AKS (05/12/2026)

- **Geração:** 5 hipóteses citando o código do pix em ~2 min, entre elas a corrida no limite de 20 chaves.
- **Experimento da corrida:** a 20 jornadas/s, refutada (0 de 2); a 200 sem latência, inconclusiva
  (1 de 2); a 200 com +20 ms até o banco desde o segundo 0, **confirmada** (2 de 2, contas com 21 a 24
  chaves). Esse é o [plano pronto](plano-corrida-limite.json).
- **Correção:** a IA propôs `@Lock(PESSIMISTIC_WRITE)` na conta antes de contar as chaves; build e testes
  passaram no sandbox; PR em rascunho [itau-case-pix#16](https://github.com/mtsrodrigues4991/itau-case-pix/pull/16).
- **Re-teste A/B pelo oráculo da hipótese:** sintoma em **5 de 5** execuções da versão atual e em **0 de 5**
  da corrigida → **Corrigida**. A comparação estatística da métrica saiu "piorou": p95 104 → 329 ms, porque
  o lock serializa as inclusões na mesma conta; a taxa de erro caiu de 19,4% para 0,02% e a nota subiu de
  0 para 52. Todas as execuções saturaram o gerador (o re-teste de hipótese conta execuções saturadas
  desde o PR #62). É o retrato honesto do trade-off: o sintoma sumiu, a latência sob essa carga piorou.
