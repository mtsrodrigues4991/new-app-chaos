#!/usr/bin/env bash
# Cadastra chaves PIX de exemplo na conta 1234/12345678 do itau-case-pix, a que os cenários
# consultam (GET /api/v1/pix-keys?numeroAgencia=1234&numeroConta=12345678).
#
# O banco do pix nasce vazio a cada "Ligar" (o PVC some com o cluster) e o data.sql do pix só
# cria as contas: sem isto a consulta devolve 404 e o cenário mede 100% de erro.
# Idempotente: chave que já existe volta 422 e é ignorada.
#
# Uso: scripts/pix-seed.sh [namespace]   (padrão: pix)
set -euo pipefail
NS="${1:-pix}"
URL="http://pix-api.$NS:8080/api/v1/pix-keys"

read -r -d '' SCRIPT <<SH || true
set -e
for k in "EMAIL fulano.nac@example.com" "EMAIL fulano.nac2@example.com" "CELULAR +5511987654321" "CELULAR +5511912345678"; do
  set -- \$k
  code=\$(curl -s -o /dev/null -w '%{http_code}' -X POST '$URL' -H 'content-type: application/json' \
    -d "{\"tipoChave\":\"\$1\",\"valorChave\":\"\$2\",\"tipoConta\":\"corrente\",\"numeroAgencia\":\"1234\",\"numeroConta\":\"12345678\",\"nomeCorrentista\":\"Fulano\",\"sobrenomeCorrentista\":\"de Tal\"}")
  echo "\$1 \$2: HTTP \$code"
done
curl -sf -o /dev/null '$URL?numeroAgencia=1234&numeroConta=12345678' && echo "consulta: ok"
SH

kubectl -n "$NS" delete pod pix-seed --ignore-not-found >/dev/null
kubectl -n "$NS" run pix-seed --restart=Never --image=curlimages/curl:8.10.1 --command -- sh -c "$SCRIPT" >/dev/null
kubectl -n "$NS" wait pod/pix-seed --for=jsonpath='{.status.phase}'=Succeeded --timeout=3m >/dev/null \
  || { kubectl -n "$NS" logs pix-seed || true; kubectl -n "$NS" delete pod pix-seed --ignore-not-found >/dev/null; echo "falhou ao cadastrar as chaves do pix" >&2; exit 1; }
kubectl -n "$NS" logs pix-seed
kubectl -n "$NS" delete pod pix-seed --ignore-not-found >/dev/null
