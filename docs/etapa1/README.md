# Etapa 1: tráfego realista com identidades

Jornadas (passos em sequência, com dados gerados, valores guardados da resposta e conferências),
login dos usuários virtuais, "sem login" e "entrar como" para testes de 401 e BOLA, importação de
collection do Postman e catálogo OpenAPI com cobertura. Como funciona:
[docs/funcionalidades.md](../funcionalidades.md#jornadas-tráfego-realista). Passo a passo de uso:
[docs/operacao.md](../operacao.md#4-etapa-1-tráfego-realista-jornadas-login-cobertura).

## Cenário de demonstração (itau-case-pix)

[`cenario-pix-login-bola.json`](cenario-pix-login-bola.json): 60 s, 30 jornadas/s (taxa de chegada,
20 VUs pré-alocados, 10 s de aquecimento), cada usuário virtual logado como um de `carga0001` a
`carga0050`, com a maria só para "entrar como". Duas jornadas:

| Jornada | Peso | Passos |
|---|---|---|
| Ciclo da chave | 1 | cria uma chave → consulta pelo id (tem que ser da própria conta) → **maria lê** a chave (tem que dar 404) → **sem token** (tem que dar 401) → inativa |
| Minhas chaves | 3 | lista as chaves da própria conta (agência e conta guardadas do login) |

Resultado na AKS (05/12/2026): 40 de 40 logins, "maria não vê" 332/332, "sem token = 401" 332/332,
"só minhas" 1.051/1.051; "cria" teve 27 de 359 reprovadas porque as contas usadas já estavam perto do
limite de 20 chaves (o pix conta as inativas). Catálogo OpenAPI: 6 rotas, cobertura de 83% (falta o
`PUT /pix-keys/{id}`).

Repetindo no mesmo cluster, as contas enchem: troque a faixa de usuários ou ligue "Usuários por
execução" (ex.: 5) no login do cenário.

## Criar o cenário sem o editor

Com o ambiente ligado, de um clone deste repositório:

```bash
URL=https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com
read -rs -p "senha do app: " APP_PASSWORD; echo
curl -s -c /tmp/nac.jar -H 'content-type: application/json' \
  -d "$(python3 -c 'import json,sys; print(json.dumps({"username":"mateus","password":sys.argv[1]}))' "$APP_PASSWORD")" \
  "$URL/api/auth/login" >/dev/null
curl -s -b /tmp/nac.jar -H 'content-type: application/json' \
  --data-binary @docs/etapa1/cenario-pix-login-bola.json "$URL/api/scenarios"; echo
rm -f /tmp/nac.jar
```

A resposta traz o `id`; o cenário aparece em **Cenários**.
