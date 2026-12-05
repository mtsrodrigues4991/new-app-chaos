// Package load gera o script k6 a partir do cenário e agrega as métricas que o k6 emite.
package load

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// MaxMeasuredEndpoints limita os endpoints com métricas próprias: cada um acrescenta três
// métricas a todo resumo que o k6 publica por segundo. Os demais entram só nos totais.
const MaxMeasuredEndpoints = 60

// MaxMeasuredAssertions limita as conferências com contagem própria de reprovações (uma métrica
// cada). As demais entram só nos totais de conferências.
const MaxMeasuredAssertions = 150

// Nomes das métricas que o script cria e o leitor do dashboard procura (ver summary.go).
const (
	metricSteadyDuration = "steady_duration"
	metricSteadyReqs     = "steady_reqs"
	metricSteadyErrs     = "steady_errs"
	metricDropped        = "dropped_iterations" // do próprio k6, só no modelo aberto
	// metricReqFailed marca cada requisição como falha ou não: sem resposta, código fora de
	// 200-399 (quando o passo não confere o status) ou conferência reprovada. Substitui o
	// http_req_failed do k6, que só olha o código.
	metricReqFailed        = "req_failed"
	metricChecks           = "chk_total"
	metricChecksFailed     = "chk_fail"
	metricSteadyChecks     = "steady_chk_total"
	metricSteadyChecksFail = "steady_chk_fail"
)

func assertionMetric(i int) string { return fmt.Sprintf("ck_%d_fail", i) }

func endpointMetric(i int, what string) string { return fmt.Sprintf("ep_%d_%s", i, what) }

// Script gera um script k6 (JavaScript) para o cenário.
//
// As métricas não saem uma linha por requisição (isso passa de 200 mil linhas/s numa API rápida).
// O k6 roda com o dashboard embutido, que agrega por segundo, e o backend lê esses resumos
// (ver dashboard.go). O resumo só traz métricas sem etiqueta, então o que precisa ser separado
// vira uma métrica com nome próprio:
//   - status_*: os códigos HTTP;
//   - steady_*: as requisições iniciadas depois do aquecimento (a janela estável);
//   - ep_<i>_*: o mesmo, por endpoint, na ordem do cenário.
//
// No modelo aberto (Profile.Rate > 0) o executor é o ramping-arrival-rate: a taxa de chegada
// não depende do tempo de resposta. Os VUs são todos pré-alocados, porque criar VUs no meio do
// teste custa CPU do gerador e distorce a medição.
func Script(s scenario.Scenario) (string, error) {
	stages, err := s.Profile.Stages()
	if err != nil {
		return "", err
	}
	type k6Stage struct {
		Duration string `json:"duration"`
		Target   int    `json:"target"`
	}
	ks := make([]k6Stage, 0, len(stages))
	for _, st := range stages {
		ks = append(ks, k6Stage{Duration: fmt.Sprintf("%ds", st.DurationSeconds), Target: st.Target})
	}
	options := map[string]any{"discardResponseBodies": true}
	if s.Profile.OpenModel() {
		options["scenarios"] = map[string]any{"load": map[string]any{
			"executor":        "ramping-arrival-rate",
			"startRate":       0,
			"timeUnit":        "1s",
			"preAllocatedVUs": s.Profile.VUs,
			"maxVUs":          s.Profile.VUs,
			"stages":          ks,
		}}
	} else {
		options["stages"] = ks
	}
	optionsJSON, err := json.Marshal(options)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, commonJS, strings.TrimRight(s.Target.BaseURL, "/"), s.Profile.WarmupSeconds*1000, optionsJSON, s.RequestTimeout())
	authJSON := []byte("null")
	if s.Auth != nil {
		login := jsonStep(s.Auth.Login, 0, nil)
		a := map[string]any{"users": s.Auth.Users, "login": login, "header": s.Auth.Header, "value": s.Auth.Value,
			"usersPerRun": s.Auth.UsersPerRun, "offset": s.Auth.Offset}
		if authJSON, err = json.Marshal(a); err != nil {
			return "", err
		}
	}
	fmt.Fprintf(&b, "\nconst AUTH = %s;\n", authJSON)
	b.WriteString(helpersJS)
	if s.UsesJourneys() {
		data, err := journeysJSON(s.Journeys)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, journeyJS, data, len(s.Requests()), MaxMeasuredEndpoints, len(s.Assertions()), MaxMeasuredAssertions)
		return checkSize(b.String())
	}
	eps := make([]scenario.Endpoint, len(s.Endpoints))
	for i, e := range s.Endpoints {
		e.Method = strings.ToUpper(e.Method)
		if e.Weight < 1 {
			e.Weight = 1
		}
		eps[i] = e
	}
	endpointsJSON, err := json.Marshal(eps)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, endpointJS, endpointsJSON, MaxMeasuredEndpoints)
	return checkSize(b.String())
}

// MaxScriptBytes: o script vai para o k6 numa variável de ambiente (K6_SCRIPT), e o Linux não
// aceita uma variável com mais de 128 KiB (MAX_ARG_STRLEN).
const MaxScriptBytes = 120 << 10

func checkSize(js string) (string, error) {
	if len(js) > MaxScriptBytes {
		return "", fmt.Errorf("o cenário ficou grande demais para o k6 (%d KiB, limite %d KiB): diminua a lista de usuários do login ou os passos das jornadas", len(js)>>10, MaxScriptBytes>>10)
	}
	return js, nil
}

// jsStep é um passo de jornada no formato que o script usa.
type jsStep struct {
	scenario.Step
	Method    string             `json:"method"`
	Idx       int                `json:"idx"`       // índice da requisição medida (ver Scenario.Requests)
	NeedBody  bool               `json:"needBody"`  // o corpo da resposta é lido (conferência ou extração)
	HasStatus bool               `json:"hasStatus"` // há conferência de status (substitui o critério padrão)
	Asserts   []jsAssert         `json:"asserts"`
	Set       []scenario.VarDef  `json:"set"`
	Extract   []scenario.Extract `json:"extract"`
	Headers   map[string]string  `json:"headers"`
}

type jsAssert struct {
	scenario.Assertion
	Idx int `json:"idx"` // índice global da conferência (ver Scenario.Assertions)
}

type jsJourney struct {
	Name   string   `json:"name"`
	Weight int      `json:"weight"`
	Steps  []jsStep `json:"steps"`
}

func journeysJSON(js []scenario.Journey) (string, error) {
	out := make([]jsJourney, 0, len(js))
	req, ck := 0, 0
	for _, j := range js {
		jj := jsJourney{Name: j.Name, Weight: max(1, j.Weight)}
		for _, st := range j.Steps {
			s := jsonStep(st, req, &ck)
			req++
			jj.Steps = append(jj.Steps, s)
		}
		out = append(out, jj)
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// jsonStep monta um passo no formato do script; ck é o contador global de conferências
// (nil = conferências sem contagem própria, como as do login).
func jsonStep(st scenario.Step, idx int, ck *int) jsStep {
	s := jsStep{Step: st, Method: strings.ToUpper(st.Method), Idx: idx, Asserts: []jsAssert{},
		Set: st.Set, Extract: st.Extract, Headers: st.Headers}
	if s.Set == nil {
		s.Set = []scenario.VarDef{}
	}
	if s.Extract == nil {
		s.Extract = []scenario.Extract{}
	}
	if s.Headers == nil {
		s.Headers = map[string]string{}
	}
	for _, a := range st.Asserts {
		ja := jsAssert{Assertion: a, Idx: -1}
		if ck != nil {
			ja.Idx = *ck
			*ck++
		}
		s.Asserts = append(s.Asserts, ja)
		switch a.Source {
		case scenario.AssertJSON, scenario.AssertBody:
			s.NeedBody = true
		case scenario.AssertStatus:
			s.HasStatus = true
		}
	}
	for _, e := range st.Extract {
		if e.From == scenario.FromJSON {
			s.NeedBody = true
		}
	}
	return s
}

// commonJS é o começo do script, igual nos dois modos: contadores por classe de status e da
// janela estável. Parâmetros: URL base, aquecimento em ms, opções e timeout em s.
const commonJS = `import http from 'k6/http';
import exec from 'k6/execution';
import { Counter, Rate, Trend } from 'k6/metrics';

const status2xx = new Counter('status_2xx');
const status3xx = new Counter('status_3xx');
const status4xx = new Counter('status_4xx');
const status5xx = new Counter('status_5xx');
const statusNone = new Counter('status_none');
const reqFailed = new Rate('req_failed');

const BASE_URL = %q;
const WARMUP_MS = %d;

// Janela estável: só as requisições iniciadas depois do aquecimento.
const steadyDuration = new Trend('steady_duration', true);
const steadyReqs = new Counter('steady_reqs');
const steadyErrs = new Counter('steady_errs');

export const options = %s;
const TIMEOUT = '%ds';

function countStatus(s) {
  if (s >= 500) status5xx.add(1);
  else if (s >= 400) status4xx.add(1);
  else if (s >= 300) status3xx.add(1);
  else if (s >= 200) status2xx.add(1);
  else statusNone.add(1);
}

function pickWeighted(list, total) {
  let r = Math.random() * total;
  for (let i = 0; i < list.length; i++) {
    r -= list[i].weight;
    if (r <= 0) return i;
  }
  return 0;
}

function measured(n, max) {
  const m = Math.min(n, max);
  const d = [], r = [], e = [];
  for (let i = 0; i < m; i++) {
    d.push(new Trend('ep_' + i + '_duration', true));
    r.push(new Counter('ep_' + i + '_reqs'));
    e.push(new Counter('ep_' + i + '_errs'));
  }
  return { n: m, duration: d, reqs: r, errs: e };
}

// record registra uma requisição: taxa de falha (sempre) e números da janela estável.
function record(ep, i, res, failed, steady) {
  reqFailed.add(failed);
  if (!steady) return;
  steadyDuration.add(res.timings.duration);
  steadyReqs.add(1);
  if (failed) steadyErrs.add(1);
  if (i < ep.n) {
    ep.duration[i].add(res.timings.duration);
    ep.reqs[i].add(1);
    if (failed) ep.errs[i].add(1);
  }
}
`

// endpointJS é a carga pela lista simples de endpoints. Parâmetros: endpoints, limite medido.
const endpointJS = `
const ENDPOINTS = %s;
const TOTAL_WEIGHT = ENDPOINTS.reduce((acc, e) => acc + e.weight, 0);
const EP = measured(ENDPOINTS.length, %d);

export default function () {
  const i = pickWeighted(ENDPOINTS, TOTAL_WEIGHT);
  const e = ENDPOINTS[i];
  ensureLogin();
  const headers = Object.assign({}, e.headers || {});
  const sent = withAuth(headers, false, '');
  const steady = exec.instance.currentTestRunDuration >= WARMUP_MS;
  const res = http.request(e.method, BASE_URL + e.path, e.body || null, { headers: withJSONType(headers, e.body), timeout: TIMEOUT });
  const s = res.status;
  afterAuth(sent, s);
  countStatus(s);
  // Mesmo critério do http_req_failed do k6: sem resposta ou código fora de 200-399.
  record(EP, i, res, s < 200 || s >= 400, steady);
}
`

// helpersJS são os coringas, a leitura da resposta e o login dos usuários virtuais. Não passa
// por Fprintf (os "%" são do JavaScript).
const helpersJS = `
// --- coringas: {{variavel}}, {{$gerador}}, {{$gerador:arg}}, {{variavel|filtro}} ---
function rnd(n) { return Math.floor(Math.random() * n); }
function digits(n) { let s = ''; for (let i = 0; i < n; i++) s += rnd(10); return s; }
function dv(nums, pesos) { const r = nums.reduce((s, n, i) => s + n * pesos[i], 0) % 11; return r < 2 ? 0 : 11 - r; }
function sufixo() { return Date.now().toString(36) + exec.vu.idInTest.toString(36) + rnd(46656).toString(36); }
const GEN = {
  celular: () => '+55119' + digits(8),
  cpf: () => { const d = Array.from({ length: 9 }, () => rnd(10)); d.push(dv(d, [10, 9, 8, 7, 6, 5, 4, 3, 2])); d.push(dv(d, [11, 10, 9, 8, 7, 6, 5, 4, 3, 2])); return d.join(''); },
  cnpj: () => { const d = Array.from({ length: 12 }, () => rnd(10)); d.push(dv(d, [5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2])); d.push(dv(d, [6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2])); return d.join(''); },
  email: () => 'u' + sufixo() + '@exemplo.com',
  uuid: () => 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => { const r = rnd(16); return (c === 'x' ? r : (r & 3) | 8).toString(16); }),
  randomInt: () => String(rnd(1000000000)),
  digits: (n) => digits(Number(n)),
  timestamp: () => String(Date.now()),
  sufixo: sufixo,
  vu: () => String(exec.vu.idInTest),
  iter: () => String(exec.vu.iterationInInstance),
};
function mascara(v) {
  const s = String(v);
  let m;
  if (/^\d{11}$/.test(s)) return s.slice(0, 3) + '.' + s.slice(3, 6) + '.' + s.slice(6, 9) + '-' + s.slice(9);
  if (/^\d{14}$/.test(s)) return s.slice(0, 2) + '.' + s.slice(2, 5) + '.' + s.slice(5, 8) + '/' + s.slice(8, 12) + '-' + s.slice(12);
  if ((m = /^\+(\d{2})(\d{2})(\d{4,5})(\d{4})$/.exec(s))) return '+' + m[1] + ' (' + m[2] + ') ' + m[3] + '-' + m[4];
  return s;
}
const FILTERS = { mascara: mascara, maiusculo: (v) => String(v).toUpperCase(), minusculo: (v) => String(v).toLowerCase(), url: (v) => encodeURIComponent(String(v)) };
function value(name, vars) {
  if (name[0] === '$') {
    const k = name.indexOf(':');
    return k < 0 ? GEN[name.slice(1)]() : GEN[name.slice(1, k)](name.slice(k + 1));
  }
  const v = vars[name];
  return v === undefined || v === null ? '' : String(v);
}
function render(t, vars) {
  if (!t || t.indexOf('{{') < 0) return t;
  return t.replace(/\{\{\s*([^{}]+?)\s*\}\}/g, (all, p) => {
    const parts = p.split('|').map((x) => x.trim());
    let v = value(parts[0], vars);
    for (let i = 1; i < parts.length; i++) v = FILTERS[parts[i]](v);
    return v;
  });
}

// --- leitura da resposta ---
function lookup(obj, path) {
  const toks = path.match(/\[\*\]|\[\d+\]|[^.\[\]]+/g) || [];
  let cur = [obj], wild = false;
  for (const t of toks) {
    const next = [];
    for (const c of cur) {
      if (c === undefined || c === null || typeof c !== 'object') { if (!wild) next.push(undefined); continue; }
      if (t === '[*]') { wild = true; if (Array.isArray(c)) for (const x of c) next.push(x); }
      else if (t[0] === '[') next.push(c[Number(t.slice(1, -1))]);
      else next.push(c[t]);
    }
    cur = next;
  }
  return { values: cur, wild: wild };
}
function header(res, name) {
  const n = name.toLowerCase();
  for (const k in res.headers) if (k.toLowerCase() === n) return res.headers[k];
  return undefined;
}
function str(v) { return v === undefined || v === null ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v); }
function isEmpty(v) {
  if (v === undefined || v === null || v === '') return true;
  if (Array.isArray(v)) return v.length === 0;
  if (typeof v === 'object') return Object.keys(v).length === 0;
  return false;
}
function compare(op, actual, expected, re) {
  switch (op) {
    case 'equals': return str(actual) === expected;
    case 'not_equals': return str(actual) !== expected;
    case 'contains': return Array.isArray(actual) ? actual.some((x) => str(x) === expected) : str(actual).indexOf(expected) >= 0;
    case 'matches': return re.test(str(actual));
    case 'not_empty': return !isEmpty(actual);
    case 'empty': return isEmpty(actual);
    case 'exists': return actual !== undefined;
  }
  return false;
}
function statusOK(s, expected) {
  return expected.split(',').some((it) => {
    it = it.trim();
    return it.endsWith('xx') ? Math.floor(s / 100) === Number(it[0]) : s === Number(it);
  });
}
function compileAsserts(steps) {
  for (const st of steps) for (const a of (st.asserts || [])) {
    if (a.op === 'matches' && (a.value || '').indexOf('{{') < 0) a.re = new RegExp(a.value || '');
  }
}
if (AUTH) compileAsserts([AUTH.login]);
function evaluate(a, res, body, vars) {
  const expected = render(a.value || '', vars);
  const re = a.op === 'matches' ? (a.re || new RegExp(expected)) : null;
  switch (a.source) {
    case 'status': return a.op === 'not_equals' ? !statusOK(res.status, expected) : statusOK(res.status, expected);
    case 'body': return compare(a.op, res.body === null ? undefined : res.body, expected, re);
    case 'header': return compare(a.op, header(res, a.path), expected, re);
    case 'json': {
      const b = body();
      if (a.op === 'count_max' || a.op === 'unique') {
        if (b === undefined) return true; // sem corpo JSON não há itens
        const r = lookup(b, a.path);
        const its = r.wild ? r.values : Array.isArray(r.values[0]) ? r.values[0] : r.values.filter((v) => v !== undefined && v !== null);
        if (a.op === 'count_max') return its.length <= Number(expected);
        const seen = {};
        for (const v of its) { const k = str(v); if (seen[k]) return false; seen[k] = true; }
        return true;
      }
      if (b === undefined) return a.op === 'empty';
      const r = lookup(b, a.path);
      if (!r.wild) return compare(a.op, r.values[0], expected, re);
      return r.values.every((v) => compare(a.op, v, expected, re));
    }
  }
  return false;
}
function extract(e, res, body) {
  let v;
  if (e.from === 'header') v = header(res, e.path);
  else { const b = body(); v = b === undefined ? undefined : lookup(b, e.path).values[0]; }
  return v === undefined || v === null ? undefined : typeof v === 'object' ? JSON.stringify(v) : v;
}
// withJSONType põe Content-Type: application/json numa requisição com corpo que não declara o
// tipo (o k6 manda corpo de texto sem tipo, e APIs como o Spring respondem 415). É o mesmo
// padrão do executor de passos do backend (stepexec), para que o passo testado no editor e a
// carga mandem a mesma requisição.
function withJSONType(headers, body) {
  if (body === null || body === undefined || body === '') return headers;
  for (const k in headers) if (k.toLowerCase() === 'content-type') return headers;
  headers['Content-Type'] = 'application/json';
  return headers;
}
// --- login dos usuários virtuais ---
const loginReqs = new Counter('login_reqs');
const loginFail = new Counter('login_fail');
let authVars = null; // o que o login do usuário virtual guardou (nulo = fazer login)
let asVars = {};     // "entrar como": o que o login de cada outro usuário guardou

function doLogin(u) {
  const vars = { usuario: u.username, senha: u.password };
  const st = AUTH.login;
  for (const d of st.set) vars[d.name] = render(d.value, vars);
  const headers = {};
  for (const k in st.headers) headers[k] = render(st.headers[k], vars);
  const payload = st.body ? render(st.body, vars) : null;
  const res = http.request(st.method, BASE_URL + render(st.path, vars), payload,
    { headers: withJSONType(headers, payload), timeout: TIMEOUT, responseType: 'text' });
  let parsed = null;
  const body = () => {
    if (parsed === null) { try { parsed = { v: res.json() }; } catch (e) { parsed = { v: undefined }; } }
    return parsed.v;
  };
  let ok = st.hasStatus ? res.status !== 0 : res.status >= 200 && res.status < 300;
  for (const a of st.asserts) if (!evaluate(a, res, body, vars)) ok = false;
  for (const e of st.extract) {
    const v = extract(e, res, body);
    if (v === undefined) ok = false;
    else vars[e.name] = v;
  }
  loginReqs.add(1);
  if (!ok) { loginFail.add(1); return null; }
  return vars;
}

// ensureLogin faz o login quando o usuário virtual ainda não tem token (ou perdeu com um 401).
// Os usuários marcados "só para entrar como" não viram usuário virtual.
// Com usersPerRun, esta execução usa só a faixa de usersPerRun usuários a partir de offset.
const POOL = AUTH ? AUTH.users.filter((u) => !u.onlyAs) : [];
const SLOTS = AUTH && AUTH.usersPerRun > 0 ? Math.min(AUTH.usersPerRun, POOL.length) : POOL.length;
const OFFSET = AUTH && AUTH.offset > 0 ? AUTH.offset : 0;
function ensureLogin() {
  if (AUTH && authVars === null) authVars = doLogin(POOL[(OFFSET + ((exec.vu.idInTest - 1) % SLOTS)) % POOL.length]);
}

// scopeFor devolve as variáveis do login que valem para o cabeçalho do passo: as do usuário
// virtual, ou as do usuário de "entrar como" (login feito uma vez e guardado).
function scopeFor(user) {
  if (!user) return authVars;
  if (!(user in asVars) || asVars[user] === null) {
    const u = AUTH.users.find((x) => x.username === user);
    asVars[user] = u ? doLogin(u) : null;
  }
  return asVars[user];
}

// withAuth põe o cabeçalho do login, se o passo não tem o próprio e não pediu para ir sem.
// Devolve quem foi usado ('' = o usuário virtual) ou null se não mandou.
function withAuth(headers, noAuth, user) {
  if (!AUTH || noAuth) return null;
  const scope = scopeFor(user);
  if (scope === null) return null;
  const h = AUTH.header.toLowerCase();
  for (const k in headers) if (k.toLowerCase() === h) return null;
  headers[AUTH.header] = render(AUTH.value, scope);
  return user || '';
}

// afterAuth esquece o token depois de um 401 numa requisição que o levou: o próximo passo
// faz o login de novo (token vencido ou sessão derrubada).
function afterAuth(sent, status) {
  if (sent === null || status !== 401) return;
  if (sent === '') authVars = null;
  else asVars[sent] = null;
}
`

// journeyJS é a carga por jornadas. Parâmetros: jornadas, requisições, limite medido,
// conferências, limite de conferências com contagem própria.
const journeyJS = `
const JOURNEYS = %s;
for (const j of JOURNEYS) compileAsserts(j.steps);
const TOTAL_WEIGHT = JOURNEYS.reduce((acc, j) => acc + j.weight, 0);
const EP = measured(%d, %d);
const ASSERTED = Math.min(%d, %d);
const ckFail = [];
for (let i = 0; i < ASSERTED; i++) ckFail.push(new Counter('ck_' + i + '_fail'));
const chkTotal = new Counter('chk_total');
const chkFail = new Counter('chk_fail');
const steadyChkTotal = new Counter('steady_chk_total');
const steadyChkFail = new Counter('steady_chk_fail');

function check(ok, a, steady) {
  chkTotal.add(1);
  if (steady) steadyChkTotal.add(1);
  if (ok) return;
  chkFail.add(1);
  if (steady) {
    steadyChkFail.add(1);
    if (a && a.idx < ASSERTED) ckFail[a.idx].add(1);
  }
}

// vuVars guarda o que os passos "só na primeira iteração" (ex.: login) definiram ou guardaram.
let vuVars = null;

export default function () {
  const first = vuVars === null;
  if (first) vuVars = {};
  ensureLogin();
  const j = JOURNEYS[pickWeighted(JOURNEYS, TOTAL_WEIGHT)];
  const vars = Object.assign({}, authVars || {}, vuVars);
  for (const st of j.steps) {
    if (st.once && !first) continue;
    for (const d of st.set) {
      vars[d.name] = render(d.value, vars);
      if (st.once) vuVars[d.name] = vars[d.name];
    }
    const headers = {};
    for (const k in st.headers) headers[k] = render(st.headers[k], vars);
    const sent = withAuth(headers, st.noAuth, st.user);
    const steady = exec.instance.currentTestRunDuration >= WARMUP_MS;
    const payload = st.body ? render(st.body, vars) : null;
    const res = http.request(st.method, BASE_URL + render(st.path, vars), payload,
      { headers: withJSONType(headers, payload), timeout: TIMEOUT, responseType: st.needBody ? 'text' : 'none' });
    const s = res.status;
    afterAuth(sent, s);
    countStatus(s);
    let parsed = null;
    const body = () => {
      if (parsed === null) { try { parsed = { v: res.json() }; } catch (e) { parsed = { v: undefined }; } }
      return parsed.v;
    };
    let failed = st.hasStatus ? s === 0 : s < 200 || s >= 400;
    for (const a of st.asserts) {
      const ok = evaluate(a, res, body, vars);
      check(ok, a, steady);
      if (!ok) failed = true;
    }
    let stop = false;
    for (const e of st.extract) {
      const v = extract(e, res, body);
      if (v === undefined) {
        // Sem o valor, os passos seguintes não têm o que usar: a jornada para aqui.
        check(false, null, steady);
        failed = true;
        stop = true;
        continue;
      }
      vars[e.name] = v;
      if (st.once) vuVars[e.name] = v;
    }
    record(EP, st.idx, res, failed, steady);
    if (stop) {
      if (st.once) vuVars = null; // o login falhou: tenta de novo na próxima iteração
      return;
    }
  }
}
`
