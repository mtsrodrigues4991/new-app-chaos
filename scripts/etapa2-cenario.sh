#!/usr/bin/env bash
# Cria no app o cenário de demonstração da Etapa 2 (invariantes do itau-case-pix sob carga e
# caos), a partir de docs/etapa2/cenario-pix-invariantes.json, e opcionalmente roda e mostra o
# veredito.
#
# Uso: scripts/etapa2-cenario.sh [--run] [URL do app] [faixa]
#   URL padrão: https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com
#   faixa: primeiro usuário de carga (padrão 1 = carga0001..carga0005). O banco do pix guarda as
#   chaves entre execuções; para repetir a demonstração no mesmo cluster use a faixa seguinte
#   (6, 11, 16...), que começa com contas vazias e mostra a corrida de novo.
#   --run: roda o cenário, espera terminar (~2,5 min) e imprime as conferências do veredito.
# Usuário e senha: APP_USER (padrão mateus) e APP_PASSWORD; sem APP_PASSWORD, lê a senha do
# admin do Secret do app no cluster (kubectl apontando para a AKS).
set -euo pipefail
RUN=0
if [[ "${1:-}" == --run ]]; then RUN=1; shift; fi
URL="${1:-https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com}"
URL="${URL%/}"
FROM="${2:-1}"
USER_="${APP_USER:-mateus}"
if [[ -z "${APP_PASSWORD:-}" ]]; then
  APP_PASSWORD="$(kubectl -n new-app-chaos get secret new-app-chaos-secrets -o jsonpath='{.data.ADMIN_PASSWORD}' | base64 -d)" \
    || { echo "defina APP_PASSWORD (ou aponte o kubectl para a AKS)" >&2; exit 1; }
fi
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
sc = json.loads(shift(json.dumps(sc, ensure_ascii=False)))
if off:
    sc["name"] += " (carga%04d a carga%04d)" % (off + 1, off + 5)
print(json.dumps(sc, ensure_ascii=False))
PY
)"

api() { # método caminho [corpo]: imprime o corpo e termina se o status não for 2xx
  local res code
  res="$(curl -s -b "$jar" -c "$jar" -X "$1" -H 'content-type: application/json' ${3:+-d "$3"} -w '\n%{http_code}' "$URL$2")"
  code="${res##*$'\n'}"
  if [[ "$code" != 2* ]]; then
    echo "$1 $2: HTTP $code: ${res%$'\n'*}" >&2
    exit 1
  fi
  printf '%s' "${res%$'\n'*}"
}
json() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

api POST /api/auth/login "$(python3 -c 'import json,sys; print(json.dumps({"username": sys.argv[1], "password": sys.argv[2]}))' "$USER_" "$APP_PASSWORD")" >/dev/null
id="$(api POST /api/scenarios "$body" | json 'd["id"]')"
echo "cenário: $URL/#/cenarios/$id"
[[ "$RUN" == 1 ]] || exit 0

run="$(api POST "/api/scenarios/$id/runs" | json 'd["id"]')"
echo "execução: $URL/#/execucoes/$run (esperando terminar)"
while :; do
  sleep 10
  st="$(api GET "/api/runs/$run" | json 'd["status"]')"
  [[ "$st" == pending || "$st" == running ]] || break
done
api GET "/api/runs/$run" | python3 -c '
import json, sys
d = json.load(sys.stdin)
print("status:", d["status"], d.get("error", ""))
v = d.get("verdict") or {}
print("nota:", v.get("score"), v.get("grade"))
for c in v.get("checks", []):
    print(" ", "ok " if c["pass"] else "NÃO", c["name"], "|", c["target"], "|", c["actual"])
for i in v.get("invariants", []):
    print("  invariante", i["status"].upper(), i["name"], "| avaliações", i["evaluations"], "violadas", i["violations"], "sem prova", i["inconclusive"],
          "| fases", ", ".join("%s: %d/%d" % (p["phase"], p["violations"], p["evaluations"]) for p in i["phases"]))
for n in v.get("notes", []):
    print("  nota:", n)
'
