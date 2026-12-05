#!/usr/bin/env bash
# Cria no app o cenário base da Etapa 3 (hipóteses a partir do código do itau-case-pix), a partir
# do cenário da Etapa 2, e opcionalmente gera as hipóteses.
#
# Uso: scripts/etapa3-cenario.sh [--gerar] [URL do app] [primeiro usuário]
#   URL padrão: https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com
#   primeiro usuário: padrão 11 (carga0011 a carga0500; os 10 primeiros ficam para a Etapa 2).
#   --gerar: pede as hipóteses à IA (1 uso de IA) e espera a geração terminar (2 a 5 min).
# Diferenças para o cenário da Etapa 2: login com uma faixa grande de usuários e 5 usuários por
# execução (cada execução começa com contas novas, então a corrida no limite de chaves aparece
# em todas), sem a invariante de limite (que olha contas fixas) e com o código configurado para
# a correção automática e o re-teste A/B (build no new-app-chaos, imagem privada no GHCR).
# Usuário e senha: APP_USER (padrão mateus) e APP_PASSWORD; sem APP_PASSWORD, lê a senha do
# admin do Secret do app no cluster (kubectl apontando para a AKS).
set -euo pipefail
GEN=0
if [[ "${1:-}" == --gerar ]]; then GEN=1; shift; fi
URL="${1:-https://new-app-chaos-aa7c69.eastus2.cloudapp.azure.com}"
URL="${URL%/}"
FROM="${2:-11}"
USER_="${APP_USER:-mateus}"
if [[ -z "${APP_PASSWORD:-}" ]]; then
  APP_PASSWORD="$(kubectl -n new-app-chaos get secret new-app-chaos-secrets -o jsonpath='{.data.ADMIN_PASSWORD}' | base64 -d)" \
    || { echo "defina APP_PASSWORD (ou aponte o kubectl para a AKS)" >&2; exit 1; }
fi
DIR="$(cd "$(dirname "$0")/.." && pwd)"
jar="$(mktemp)"
trap 'rm -f "$jar"' EXIT

body="$(python3 - "$DIR/docs/etapa2/cenario-pix-invariantes.json" "$FROM" <<'PY'
import json, sys
sc = json.load(open(sys.argv[1]))
first = int(sys.argv[2])
sc["name"] = "Pix: hipóteses (Etapa 3)"
auth = sc["auth"]
extra = [u for u in auth["users"] if u.get("onlyAs")]
auth["users"] = [{"username": "carga%04d" % n, "password": "carga123"} for n in range(first, 501)] + extra
auth["usersPerRun"] = 5
sc["invariants"] = [i for i in sc.get("invariants", []) if i["id"] != "limite"]
sc["code"] = {
    "repo": "mtsrodrigues4991/itau-case-pix", "branch": "master",
    "testImage": "maven:3.9-eclipse-temurin-17", "testCommand": "mvn -B -q verify",
    "buildWorkflow": "nac-build.yml", "image": "ghcr.io/mtsrodrigues4991/itau-case-pix",
    "buildRepo": "mtsrodrigues4991/new-app-chaos", "buildBranch": "main",
}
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
[[ "$GEN" == 1 ]] || { echo "hipóteses: $URL/#/hipoteses?cenario=$id"; exit 0; }

gen="$(api POST "/api/scenarios/$id/hypotheses" | json 'd["id"]')"
echo "gerando as hipóteses (2 a 5 min)..."
while :; do
  sleep 10
  st="$(api GET "/api/hypothesis-generations/$gen" | json 'd["status"]')"
  [[ "$st" == running ]] || break
done
api GET "/api/hypothesis-generations/$gen" | json '"geração: " + d["status"] + " " + d.get("error", "")'
api GET "/api/hypotheses?scenarioId=$id" | python3 -c '
import json, sys
for h in json.load(sys.stdin):
    print("  #%d [%s] %s: %s%s" % (h["priority"], h["axis"], h["status"], h["title"], (" (" + h["invalid"] + ")") if h.get("invalid") else ""))
'
echo "hipóteses: $URL/#/hipoteses?cenario=$id"
