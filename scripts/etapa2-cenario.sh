#!/usr/bin/env bash
# Cria no app o cenário de demonstração da Etapa 2 (invariantes do itau-case-pix sob carga e
# caos), a partir de docs/etapa2/cenario-pix-invariantes.json.
#
# Uso: APP_PASSWORD=... scripts/etapa2-cenario.sh [URL do app] [usuário] [faixa]
#   URL padrão: https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com · usuário padrão: mateus
#   faixa: primeiro usuário de carga (padrão 1 = carga0001..carga0005). O banco do pix guarda as
#   chaves entre execuções; a partir da segunda demonstração no mesmo cluster use a faixa
#   seguinte (6, 11, 16...) para começar com contas vazias e a corrida aparecer de novo.
set -euo pipefail
URL="${1:-https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com}"
USER_="${2:-mateus}"
FROM="${3:-1}"
: "${APP_PASSWORD:?defina APP_PASSWORD com a senha do usuário do app}"
DIR="$(cd "$(dirname "$0")/.." && pwd)"
jar="$(mktemp)"
trap 'rm -f "$jar"' EXIT

body="$(python3 - "$DIR/docs/etapa2/cenario-pix-invariantes.json" "$FROM" <<'PY'
import json, re, sys
sc = json.load(open(sys.argv[1]))
off = int(sys.argv[2]) - 1
def shift(s):
    s = re.sub(r"carga(\d{4})", lambda m: "carga%04d" % (int(m.group(1)) + off), s)
    return re.sub(r"\b9(\d{7})\b", lambda m: "9%07d" % (int(m.group(1)) + off), s)
print(shift(json.dumps(sc, ensure_ascii=False)))
PY
)"

curl -sf -c "$jar" -H 'content-type: application/json' \
  -d "$(python3 -c 'import json,sys; print(json.dumps({"username": sys.argv[1], "password": sys.argv[2]}))' "$USER_" "$APP_PASSWORD")" \
  "$URL/api/auth/login" >/dev/null || { echo "login no app falhou" >&2; exit 1; }
res="$(curl -s -b "$jar" -H 'content-type: application/json' -d "$body" -w '\n%{http_code}' "$URL/api/scenarios")"
code="${res##*$'\n'}"
if [ "$code" != 201 ]; then
  echo "o app recusou o cenário (HTTP $code): ${res%$'\n'*}" >&2
  exit 1
fi
id="$(printf '%s' "${res%$'\n'*}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
echo "cenário criado: $URL/#/cenarios/$id"
