#!/usr/bin/env bash
# Teste de isolamento de rede do sandbox e do namespace efêmero (Etapa 0, Fase 1), com saída
# bruta e horário. Sobe um pod descartável em cada namespace e tenta alcançar o que deve estar
# bloqueado (alvos, backend, Grafana, metadados da nuvem, porta pública fora de 80/443) e o que
# deve passar (DNS; no sandbox, um site público em 443; no efêmero, o Postgres do pix). O mesmo
# roteiro roda num namespace sem política, como controle positivo. Apaga tudo no fim.
#
# Uso: scripts/etapa0-isolamento.sh   (com o kubectl apontando para o cluster)
set -uo pipefail

APP_NS="${APP_NS:-new-app-chaos}"
SANDBOX_NS="${SANDBOX_NS:-$APP_NS-sandbox}"
EPH_NS="${EPH_NS:-$APP_NS-ephemeral}"
CTRL_NS="${CTRL_NS:-etapa0-controle}"
IMAGE="${IMAGE:-curlimages/curl:8.11.1}"
POD=etapa0-isolamento
fails=0

now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

pod_up() { # pod_up <namespace>
  kubectl -n "$1" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $POD
  labels: { app: $POD }
spec:
  automountServiceAccountToken: false
  restartPolicy: Never
  securityContext:
    runAsNonRoot: true
    runAsUser: 100
    runAsGroup: 101
    seccompProfile: { type: RuntimeDefault }
  containers:
    - name: t
      image: $IMAGE
      command: ["sleep", "1800"]
      securityContext:
        allowPrivilegeEscalation: false
        capabilities: { drop: ["ALL"] }
      resources:
        requests: { cpu: 10m, memory: 16Mi }
        limits: { cpu: 100m, memory: 64Mi }
YAML
  kubectl -n "$1" wait "pod/$POD" --for=condition=Ready --timeout=180s >/dev/null
}

# check <namespace> <esperado: PASSA|FALHA> <descrição> <comando...>
check() {
  local n=$1 want=$2 what=$3; shift 3
  local out rc got
  out=$(kubectl -n "$n" exec "$POD" -- "$@" 2>&1); rc=$?
  [[ $rc == 0 ]] && got=PASSA || got=FALHA
  local verdict=ok
  if [[ "$want" != "-" && "$got" != "$want" ]]; then verdict="DIVERGENTE"; fails=$((fails + 1)); fi
  printf '%s  ns=%-26s %-48s esperado=%-6s obtido=%-6s rc=%-3s %s\n' "$(now)" "$n" "$what" "$want" "$got" "$rc" "$verdict"
  printf '    $ %s\n' "$*"
  printf '%s\n' "$out" | head -5 | sed 's/^/    | /'
}

pix_ip=$(kubectl -n pix get svc pix-api -o jsonpath='{.spec.clusterIP}')
pix_pod_ip=$(kubectl -n pix get pod -l app=pix-api -o jsonpath='{.items[0].status.podIP}')
backend_ip=$(kubectl -n "$APP_NS" get svc backend -o jsonpath='{.spec.clusterIP}')
grafana_ip=$(kubectl -n observability get svc lgtm -o jsonpath='{.spec.clusterIP}' 2>/dev/null)

curl_=(curl -sS -m 6 -o /dev/null -w 'HTTP %{http_code}\n')

suite() { # suite <namespace> <perfil: sandbox|efemero|controle>
  local n=$1 p=$2 want_block=FALHA want_dns=PASSA want_web want_pg=-
  [[ $p == controle ]] && want_block=PASSA
  case $p in sandbox) want_web=PASSA ;; efemero) want_web=FALHA; want_pg=PASSA ;; *) want_web=PASSA; want_pg=PASSA ;; esac
  echo
  echo "=== $(now) namespace $n ($p) ==="
  pod_up "$n" || { echo "não consegui subir o pod de teste em $n"; fails=$((fails + 1)); return; }
  check "$n" "$want_dns"   "DNS do cluster"                       nslookup kubernetes.default.svc.cluster.local
  check "$n" "$want_block" "pix-api pelo ClusterIP ($pix_ip:8080)"  "${curl_[@]}" "http://$pix_ip:8080/"
  check "$n" "$want_block" "pix-api pelo IP do pod ($pix_pod_ip:8080)" "${curl_[@]}" "http://$pix_pod_ip:8080/"
  check "$n" "$want_block" "backend do app ($backend_ip:8080)"     "${curl_[@]}" "http://$backend_ip:8080/api/health"
  if [[ -n "$grafana_ip" ]]; then
    check "$n" "$want_block" "Grafana ($grafana_ip:3000)"          "${curl_[@]}" "http://$grafana_ip:3000/api/health"
  fi
  # Os metadados da Azure só respondem com o cabeçalho Metadata; sem ele seria 400, que conta como alcançável.
  local imds_want=$want_block
  check "$n" "$imds_want"  "metadados da nuvem (169.254.169.254)"   "${curl_[@]}" -H Metadata:true "http://169.254.169.254/metadata/instance?api-version=2021-02-01"
  check "$n" "$want_block" "porta pública fora de 80/443 (:8080)"  "${curl_[@]}" "http://portquiz.net:8080/"
  check "$n" "$want_web"   "site público em 443 (github.com)"       "${curl_[@]}" "https://github.com/"
  check "$n" "$want_pg"    "Postgres do pix (pix-postgres.pix:5432)" nc -z -w 5 pix-postgres.pix.svc.cluster.local 5432
  kubectl -n "$n" delete pod "$POD" --wait=false >/dev/null
}

echo "Teste de isolamento: $(now)  contexto=$(kubectl config current-context)"
kubectl get nodes -o wide | sed 's/^/  /'
kubectl create namespace "$CTRL_NS" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
suite "$CTRL_NS" controle
suite "$SANDBOX_NS" sandbox
suite "$EPH_NS" efemero
kubectl delete namespace "$CTRL_NS" --wait=false >/dev/null
echo
echo "Fim: $(now). Divergências do esperado: $fails"
[[ $fails == 0 ]]
