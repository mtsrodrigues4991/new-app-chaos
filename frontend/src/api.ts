// Tipos e chamadas à API do backend.

export type Container = {
  id: string;
  name: string;
  image: string;
  state: string;
  ports: number[];
  networks: string[];
  service?: string;
};

// Deployment do Kubernetes candidato a alvo (quando o app roda no cluster).
export type DeploymentInfo = {
  namespace: string;
  name: string;
  replicas: number;
  ready: number;
  images: string[];
  urls: string[]; // Services que apontam para os pods
};

export type Platform = 'docker' | 'kubernetes';

export type Target = {
  platform?: Platform; // vazio = docker
  container?: string;
  namespace?: string;
  deployment?: string;
  baseUrl: string;
};

export function targetPlatform(t: Target): Platform {
  return t.platform || 'docker';
}

// Nome do alvo para mostrar: o container ou namespace/deployment.
export function targetName(t: Target): string {
  return targetPlatform(t) === 'kubernetes' ? `${t.namespace}/${t.deployment}` : t.container ?? '';
}

export type Health = { status: string; docker: boolean; kubernetes: boolean; observability?: boolean; namespace?: string; grafanaUrl?: string; authEnabled?: boolean };

// Login (modo nuvem). Com authEnabled false, o app fica aberto como no modo local.
export type User = { username: string; admin: boolean; createdAt: string };
export type Me = { authEnabled: boolean; user?: User };

// Disparado quando a sessão expira no meio do uso: o App volta para a tela de login.
export const UNAUTHORIZED_EVENT = 'nac:unauthorized';

export type Endpoint = {
  method: string;
  path: string;
  body?: string;
  headers?: Record<string, string>;
  weight: number;
};

// --- jornadas: passos em sequência, com variáveis, coringas e conferências da resposta ---

export type VarDef = { name: string; value: string };
export type ExtractSource = 'json' | 'header';
export type Extract = { name: string; from: ExtractSource; path: string };
export type AssertSource = 'status' | 'json' | 'body' | 'header';
export type AssertOp = 'equals' | 'not_equals' | 'contains' | 'matches' | 'not_empty' | 'empty' | 'exists' | 'count_max' | 'unique';
export type Assertion = { name: string; source: AssertSource; path?: string; op: AssertOp; value?: string };

export type Step = {
  name: string;
  method: string;
  path: string;
  body?: string;
  headers?: Record<string, string>;
  once?: boolean; // só na primeira iteração de cada usuário virtual
  noAuth?: boolean; // manda sem o cabeçalho do login (ex.: conferir que sem token dá 401)
  user?: string; // "entrar como": manda com o login de outro usuário da lista (ex.: teste de BOLA)
  set?: VarDef[];
  extract?: Extract[];
  asserts?: Assertion[];
};

export type Journey = { name: string; weight: number; steps: Step[] };

// Login dos usuários virtuais: o VU n usa users[(n-1) % total], faz o login na primeira iteração
// (e de novo depois de um 401) e manda header: value em cada requisição. {{usuario}} e {{senha}}
// valem no login; o que ele guarda (ex.: {{token}}, {{conta}}) vale em todos os passos.
export type Credential = { username: string; password: string; onlyAs?: boolean }; // onlyAs: só para o "entrar como"
export type Auth = {
  users: Credential[];
  login: Step;
  header: string;
  value: string;
  usersPerRun?: number; // > 0: cada execução usa a próxima faixa de N usuários
  offset?: number; // onde começou a faixa desta execução (preenchido pelo app)
};

// Catálogo de rotas do alvo (OpenAPI importado) e a cobertura dele pelo cenário.
export type Operation = {
  method: string;
  path: string;
  id?: string;
  summary?: string;
  tag?: string;
  responses?: string[];
  secured?: boolean; // pede autenticação
  params?: { name: string; in: string; required?: boolean }[];
  hasBody?: boolean;
};
export type Catalog = { title: string; version?: string; source?: string; operations: Operation[] };
export type OperationCoverage = Operation & { steps?: string[]; checked?: string[]; unchecked?: string[]; noAuth?: boolean; otherUser?: boolean };
export type Coverage = {
  operations: number;
  covered: number;
  pct: number;
  secured: number;
  securedNoAuth: number;
  securedOtherUser: number;
  items: OperationCoverage[];
  outside?: string[]; // requisições do cenário fora do catálogo
};

export type PostmanImport = {
  name: string;
  journeys: Journey[];
  auth?: Auth; // login detectado na collection (autenticação Bearer + requisição de login)
  warnings: string[];
  stats: { requests: number; journeys: number; steps: number; assertions: number; extracts: number; variables: number };
};

// Requisições com números próprios, na ordem do resumo: os endpoints, ou os passos das jornadas.
export function scenarioRequests(sc: Pick<Scenario, 'endpoints' | 'journeys'>): { method: string; path: string; label: string }[] {
  if (sc.journeys?.length)
    return sc.journeys.flatMap((j) => j.steps.map((st) => ({ method: st.method.toUpperCase(), path: st.path, label: `${j.name} › ${st.name}` })));
  return (sc.endpoints ?? []).map((e) => ({ method: e.method.toUpperCase(), path: e.path, label: `${e.method.toUpperCase()} ${e.path}` }));
}

export type ProfileType = 'ramp' | 'plateau' | 'spike';

// Com rate > 0 a carga é por taxa de chegada (modelo aberto): o perfil é em requisições por
// segundo e vus são os VUs pré-alocados. Sem rate, o perfil é em VUs (modelo fechado).
export type Profile = { type: ProfileType; vus: number; durationSeconds: number; rate?: number; warmupSeconds?: number };

export function openModel(p: Profile): boolean {
  return (p.rate ?? 0) > 0;
}

// Carga no pico, para mostrar: "200 req/s" ou "20 VUs".
export function profilePeak(p: Profile): string {
  return openModel(p) ? `${p.rate} req/s` : `${p.vus} VUs`;
}

export type Mode = 'load' | 'chaos' | 'both';

export type FaultType =
  | 'latency'
  | 'packet_loss'
  | 'cpu_stress'
  | 'memory_stress'
  | 'kill_restart'
  // Só no Kubernetes (Chaos Mesh).
  | 'io_latency'
  | 'io_fault'
  | 'dns_error'
  | 'http_delay'
  | 'http_abort';

// Deployment do cluster usado pelo alvo (ex.: o banco), onde uma falha pode ser aplicada.
export type Dependency = { namespace: string; deployment: string };

export type Fault = {
  id: string;
  type: FaultType;
  startSeconds: number;
  durationSeconds: number;
  params: Record<string, string>;
  // Kubernetes: falha aplicada numa dependência; com linkOnly (latência e perda), só no caminho do alvo até ela.
  dependency?: Dependency;
  linkOnly?: boolean;
};

export type Scenario = {
  id: string;
  name: string;
  target: Target;
  mode: Mode;
  endpoints: Endpoint[];
  journeys?: Journey[]; // quando há, substituem os endpoints
  auth?: Auth;
  catalog?: Catalog;
  profile: Profile;
  faults?: Fault[];
  probePath?: string;
  slo?: SLO;
  requestTimeoutSeconds?: number;
  code?: CodeRepo;
  invariants?: Invariant[]; // conferidas durante a execução, em todos os modos
};

// Repositório da aplicação no GitHub, lido pela IA.
// testImage e testCommand dizem como construir e testar o repositório; só as correções automáticas usam.
// buildWorkflow e image dizem como o CI do repositório constrói a imagem de uma versão; só o re-teste das correções usa.
export type CodeRepo = {
  repo: string;
  branch: string;
  path?: string;
  testImage?: string;
  testCommand?: string;
  buildWorkflow?: string;
  image?: string;
  // Repositório e branch do workflow de build, quando ele não está no repositório da aplicação.
  buildRepo?: string;
  buildBranch?: string;
  // Usar este cenário no gate de release do repositório (CI).
  gate?: boolean;
};

// checksPassPct: mínimo de conferências aprovadas das jornadas, em % (0 = sem esse SLO).
export type SLO = { p95Ms: number; errorRatePct: number; availabilityPct: number; checksPassPct?: number };

export const defaultSLO: SLO = { p95Ms: 500, errorRatePct: 1, availabilityPct: 99, checksPassPct: 99 };

export type RunStatus = 'pending' | 'running' | 'completed' | 'aborted' | 'failed';

export type Window = {
  t: number;
  // Nulos num segundo sem requisição concluída (lacuna no gráfico).
  p50: number | null;
  p95: number | null;
  p99: number | null;
  rps: number;
  errorRate: number | null;
  // Usuários ativos e nenhuma resposta: requisições presas (alvo fora do ar).
  stalled?: boolean;
  s2xx: number;
  s3xx: number;
  s4xx: number;
  s5xx: number;
  sErr: number;
  vus: number;
  cpu: number;
  memMb: number;
  probe?: Probe;
  // Kubernetes: pods do Deployment prontos e existentes.
  pods?: { ready: number; total: number };
  // Conferências das jornadas avaliadas e reprovadas no segundo.
  checks?: number;
  checksFailed?: number;
  // Avaliações de invariantes concluídas no segundo: total, violadas e inconclusivas.
  invChecks?: number;
  invViolations?: number;
  invInconclusive?: number;
};

export type Probe = { ms: number; status: number; ok: boolean; error?: string };

export type FaultState = 'active' | 'reverted' | 'failed' | 'skipped';

export type FaultEvent = {
  faultId: string;
  type: FaultType;
  state: FaultState;
  appliedAt?: number;
  revertedAt?: number;
  error?: string;
};

// Logs e eventos coletados durante a execução (o que a IA recebe, resumido).
export type LogLine = { t: number; text: string };
export type PodLog = {
  namespace?: string;
  pod: string;
  container?: string;
  role: string;
  previous?: boolean;
  gone?: boolean;
  truncated?: boolean;
  lines: LogLine[];
};
export type KubeEvent = { t: number; type: string; reason: string; namespace: string; object: string; message: string; count?: number };
export type MetricSeries = { service: string; key: string; label: string; unit: string; points: { t: number; v: number }[] };
export type SpanSummary = { service: string; name: string; durationMs: number; error?: boolean; detail?: string };
export type TraceSummary = { service: string; kind: string; traceId: string; t: number; root: string; durationMs: number; spans?: SpanSummary[] };
export type ProfileTop = { service: string; type: string; functions: { name: string; selfPct: number }[] };
export type AppTelemetry = {
  metrics: MetricSeries[];
  traces: TraceSummary[];
  profiles: ProfileTop[];
  available?: Record<string, string[]>;
  notes?: string[];
  grafanaUrl?: string;
};
export type Diagnostics = { logs: PodLog[]; events: KubeEvent[]; notes?: string[]; app?: AppTelemetry };

export type Run = {
  id: string;
  scenarioId: string;
  scenarioName: string;
  scenario: Scenario;
  status: RunStatus;
  error?: string;
  createdAt: string;
  startedAt?: string;
  endedAt?: string;
};

export type Grade = 'resiliente' | 'atencao' | 'fragil' | 'sem_dados';

export type Phase = { seconds: number; inSlo: number; compliancePct: number };

export type FaultResult = {
  faultId: string;
  type: FaultType;
  params?: Record<string, string>;
  state: FaultState;
  start: number;
  end: number;
  during: Phase;
  recovered: boolean;
  recoverySeconds?: number;
  worstP95Ms?: number;
  worstErrorRatePct?: number;
  stalledSeconds?: number;
  probeFailures?: number;
  invariantViolations?: number;
  score: number;
};

export type Verdict = {
  score: number;
  grade: Grade;
  slo: SLO;
  overall: Phase;
  baseline: Phase;
  faults: FaultResult[];
  checks: { name: string; target: string; actual: string; pass: boolean }[];
  invariants?: InvariantResult[];
  notes?: string[];
};

// Correção sugerida. diff é o patch; applies diz se ele se aplica ao commit analisado (ausente = não conferido).
export type ReportFix = {
  title: string;
  detail: string;
  file?: string;
  line?: number;
  code?: string;
  url?: string;
  newFile?: boolean;
  diff?: string;
  metric?: string;
  expected?: string;
  applies?: boolean;
  applyError?: string;
};

export type ReportContent = {
  summary: string;
  scoreExplanation: string;
  breakingPoint: { found: boolean; description: string };
  faultFindings: { faultId: string; finding: string }[];
  causes: string[];
  fixes: ReportFix[];
  regression?: { verdict: 'melhorou' | 'igual' | 'piorou'; summary: string; items: string[] };
};

export type Report = {
  content: ReportContent;
  provider: string;
  usage: { model: string; inputTokens: number; outputTokens: number; cacheReadTokens?: number; toolCalls?: number };
  referenceRunId?: string;
  // pinned: o commit é o que estava implantado no teste (senão, o topo do branch na hora da análise).
  code?: { repo: string; branch: string; path?: string; commit: string; pinned?: boolean; filesRead: string[] };
  score: number;
  createdAt: string;
};

export type ChatMessage = { id: number; role: 'user' | 'assistant'; content: string; createdAt: string };

export type AIModel = { id: string; label: string; note?: string };

export type AIProvider = { id: string; label: string; keyEnv: string; configured: boolean; defaultModel: string; models: AIModel[] };

export type AISettings = { provider: string; model: string; providers?: AIProvider[]; githubTokenConfigured?: boolean };

// Versão de um componente testado (o alvo ou uma dependência) no início da execução.
export type ImageRef = { container?: string; image: string; id?: string; pods?: number };
export type Version = { role: 'target' | 'dependency'; name: string; commit?: string; images: ImageRef[]; mixed?: boolean };

// Números de um trecho da execução, calculados pelo k6 sobre todas as requisições do trecho.
export type Segment = {
  seconds: number;
  requests: number;
  rps: number;
  errorRatePct: number;
  avgMs: number;
  p50Ms: number;
  p90Ms: number;
  p95Ms: number;
  p99Ms: number;
  maxMs: number;
};
export type EndpointSummary = Segment & { method: string; path: string; journey?: string; step?: string };

export type AssertionResult = { request: number; journey: string; step: string; name: string; rule: string; failed: number; requests: number; failPct: number };
export type ChecksSummary = { total: number; failed: number; passPct: number; failing?: AssertionResult[]; unmeasured?: number };

// Resumo da execução inteira: overall inclui o aquecimento; steady e endpoints, não.
export type Summary = {
  openModel: boolean;
  targetRate?: number;
  overall: Segment;
  warmupSeconds: number;
  steady: Segment;
  endpoints: EndpointSummary[];
  unmeasuredEndpoints?: number;
  checks?: ChecksSummary; // conferências das jornadas (janela estável)
  login?: { requests: number; failed: number }; // logins dos usuários virtuais (execução inteira)
  droppedIterations?: number;
  warnings?: string[]; // por que a execução não serve para comparação
};

// --- correções automáticas ---

export type FixStatus = 'awaiting_approval' | 'queued' | 'running' | 'pr_open' | 'rejected' | 'failed';
export type PatchFile = { path: string; oldPath?: string; added: number; removed: number; new?: boolean; deleted?: boolean };
export type PatchReview = { files: PatchFile[]; lines: number; violations: string[]; highlights: string[] };
export type FixRound = {
  n: number;
  startedAt: string;
  endedAt: string;
  applied: boolean;
  agentRan: boolean;
  agentOutput?: string;
  agentError?: string;
  costUsd?: number;
  diff: string;
  review?: PatchReview;
  testExit: number;
  testLog?: string;
  error?: string;
};
export type BuildRun = { id: number; url: string; status: string; conclusion: string };
// O que acontece depois do PR: build das versões, experimento A/B e comentário com o resultado.
export type FixCycle = {
  stage: 'building' | 'deploying' | 'testing' | 'done' | 'failed' | 'skipped';
  note?: string;
  imageA?: string;
  imageB?: string;
  buildA?: BuildRun;
  buildB?: BuildRun;
  experimentId?: string;
  outcome?: Outcome;
  commented: boolean;
  cleanedUp: boolean;
  // Só nas correções de uma hipótese: os critérios dela nas duas versões.
  oracle?: { outcome: FixOutcome; reason: string };
};
// Tentativa de transformar uma correção sugerida num PR em rascunho.
export type FixAttempt = {
  id: string;
  runId: string;
  scenarioId: string;
  fixIndex: number;
  hypothesisId?: string; // a correção veio de uma hipótese confirmada
  title: string;
  detail: string;
  metric?: string;
  expected?: string;
  repo: string;
  baseBranch: string;
  commit: string;
  path?: string;
  testImage: string;
  testCommand: string;
  model: string;
  proposed: string;
  review: PatchReview;
  status: FixStatus;
  error?: string;
  createdBy?: string;
  decidedBy?: string;
  createdAt: string;
  decidedAt?: string;
  endedAt?: string;
  rounds: FixRound[];
  finalDiff?: string;
  costUsd: number;
  pr?: { number: number; url: string; branch: string; commit: string };
  cycle?: FixCycle;
  highlights?: string[];
  // Só no GET de uma tentativa: por que não pode ser aprovada agora e se quem está logado pode decidir.
  blocked?: string;
  canDecide?: boolean;
};

// --- experimentos A/B ---

export type ExperimentStatus = 'pending' | 'running' | 'completed' | 'aborted' | 'failed';
export type Outcome = 'melhorou' | 'piorou' | 'sem_diferenca' | 'inconclusivo';
export type MetricName = 'p50' | 'p90' | 'p95' | 'p99' | 'avg' | 'error_rate' | 'score' | 'cpu_per_request';
export type ExperimentMetric = { name: MetricName; endpoint?: number };

// Comparação de B com A numa métrica: medianas, diferença e intervalo de 95% (bootstrap).
export type Comparison = {
  nA: number;
  nB: number;
  medianA: number;
  medianB: number;
  diff: number;
  lo: number;
  hi: number;
  diffPct: number;
  loPct: number;
  hiPct: number;
  marginAbs: number;
  outcome: Outcome;
  why: string;
};

export type ArmRun = {
  arm: 'A' | 'B';
  runId?: string;
  status: string;
  valid: boolean;
  invalid?: string;
  values?: Partial<Record<MetricName, number>>;
  version?: string;
  commit?: string;
  // SLOs do veredito da execução (nome → passou).
  checks?: Record<string, boolean>;
};

export type ExperimentResult = {
  outcome: Outcome;
  primary: Comparison;
  guards: (Comparison & { metric: MetricName })[];
  noisePct?: number;
  notes: string[];
};

// b ausente = teste A/A (a mesma versão dos dois lados, para medir o ruído do ambiente).
export type ExperimentSpec = {
  name?: string;
  scenarioId: string;
  b?: Target;
  metric: ExperimentMetric;
  minRuns?: number;
  maxRuns?: number;
  marginPct?: number;
  cooldownSeconds?: number;
};

export type Experiment = Required<Omit<ExperimentSpec, 'b'>> & {
  id: string;
  b?: Target;
  scenario: Scenario;
  status: ExperimentStatus;
  error?: string;
  createdAt: string;
  endedAt?: string;
  runs: ArmRun[];
  result?: ExperimentResult;
};

export type RunDetail = Run & {
  experiment?: { experimentId: string; arm: 'A' | 'B' };
  versions?: Version[];
  summary?: Summary;
  windows: Window[];
  faultEvents: FaultEvent[];
  verdict?: Verdict;
  referenceRunId?: string;
  analysis?: Report;
  // A hipótese cujo experimento disparou esta execução (ausente nas demais).
  hypothesisId?: string;
};

export type LiveEvent =
  | { type: 'windows'; windows: Window[] }
  | { type: 'status'; status: RunStatus; error?: string }
  | { type: 'fault'; fault: FaultEvent };

// --- hipóteses: a IA lê o código e suspeita; um experimento sem IA confirma ou refuta ---

export type HypothesisAxis = 'performance' | 'resilience' | 'security';
export type HypothesisStatus =
  | 'proposed'
  | 'not_runnable'
  | 'queued'
  | 'running'
  | 'confirmed'
  | 'refuted'
  | 'inconclusive'
  | 'failed'
  | 'dismissed';

// Trecho do código que levantou a suspeita. missing: o arquivo citado não existe no commit lido.
export type CodeRef = { file: string; line?: number; snippet?: string; url?: string; missing?: boolean };

// Versão do código que a IA leu (pinned: o commit implantado no alvo; senão, o topo do branch).
export type CodeSnapshot = { repo: string; branch: string; path?: string; commit: string; pinned?: boolean; filesRead?: string[] };

export type CriterionScope = 'steady' | 'fault' | 'run';
export type CriterionOp = 'gt' | 'gte' | 'lt' | 'lte';
// Um número que descreve o sintoma: "p95 durante a falha f1 > 2000 ms".
export type Criterion = { metric: string; scope: CriterionScope; fault?: string; request?: string; op: CriterionOp; value: number };

// Experimento de uma hipótese, aplicado sobre o cenário base (campos vazios = os do cenário).
export type HypothesisPlan = {
  mode?: Mode;
  profile?: Profile;
  keep?: string[];
  users?: { username: string; password: string }[];
  usersPerRun?: number;
  journeys?: Journey[];
  invariants?: Invariant[]; // regras só do experimento, conferidas durante a execução (Etapa 2)
  faults?: Fault[];
  probePath?: string;
  criteria: Criterion[];
  repetitions?: number;
};

export type CriterionResult = { criterion: Criterion; text: string; measured?: number; holds: boolean; unknown?: boolean; note?: string };

// Uma execução do experimento avaliada pelo oráculo.
export type Trial = {
  runId: string;
  valid: boolean;
  invalid?: string;
  saturated?: boolean;
  reproduced: boolean;
  results: CriterionResult[];
  score: number;
};

export type HypothesisOutcome = 'confirmed' | 'refuted' | 'inconclusive';
export type HypothesisDecision = { outcome: HypothesisOutcome; valid: number; reproduced: number; reason: string };

// O oráculo da hipótese no re-teste de uma correção: os mesmos critérios nas versões A e B.
export type FixOutcome = 'fixed' | 'not_fixed' | 'inconclusive';
export type FixCheck = {
  fixId: string;
  experimentId: string;
  outcome: FixOutcome;
  reason: string;
  a: HypothesisDecision;
  b: HypothesisDecision;
  trialsA: Trial[];
  trialsB: Trial[];
  checkedAt: string;
};

export type Hypothesis = {
  id: string;
  scenarioId: string;
  generationId: string;
  priority: number;
  axis: HypothesisAxis;
  title: string;
  suspicion: string;
  prediction: string;
  evidence: CodeRef[] | null;
  code?: CodeSnapshot;
  plan: HypothesisPlan;
  invalid?: string;
  planEditedBy?: string;
  status: HypothesisStatus;
  error?: string;
  trials: Trial[] | null;
  decision?: HypothesisDecision;
  fixIds?: string[];
  fixChecks?: FixCheck[];
  regressionScenarioId?: string;
  createdAt: string;
  runBy?: string;
  startedAt?: string;
  endedAt?: string;
};

// GET de uma hipótese: com o cenário que o experimento roda e a posição na fila
// (0 = rodando agora, -1 = fora da fila).
export type HypothesisView = Hypothesis & { derived?: Scenario; queue: number };

export type GenerationStatus = 'running' | 'done' | 'failed';
export type Generation = {
  id: string;
  scenarioId: string;
  status: GenerationStatus;
  error?: string;
  overview?: string;
  count: number;
  code?: CodeSnapshot;
  provider?: string;
  usage?: { model: string; inputTokens: number; outputTokens: number; cacheReadTokens?: number; toolCalls?: number };
  baseRunId?: string;
  createdBy?: string;
  createdAt: string;
  endedAt?: string;
};

// text manda o corpo como está (ex.: um documento YAML), em vez de JSON.
async function call<T>(method: string, path: string, body?: unknown, text?: string): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : text !== undefined ? { 'Content-Type': 'text/plain' } : undefined,
    body: body ? JSON.stringify(body) : text,
  });
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/api/auth/')) window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    const data = await res.json().catch(() => ({}));
    throw new Error(data.error ?? `HTTP ${res.status}`);
  }
  if (res.status === 204) return undefined as T;
  // 202 pode vir sem corpo (abortar) ou com o que foi aceito (geração de hipóteses, experimento na fila).
  const raw = await res.text();
  return (raw ? JSON.parse(raw) : undefined) as T;
}

// Endereço do Grafana para uma execução: Explore com o p95 HTTP do serviço alvo, no intervalo
// da execução (com folga antes e depois, porque as métricas chegam a cada 5 s).
export function grafanaExploreUrl(base: string, job: string, from: number, to: number): string {
  const expr = `histogram_quantile(0.95, sum by (le) (rate(http_server_request_duration_seconds_bucket{job="${job}"}[30s])))`;
  const panes = {
    a: {
      datasource: 'prometheus',
      queries: [{ refId: 'A', expr, datasource: { type: 'prometheus', uid: 'prometheus' } }],
      range: { from: String(from), to: String(to) },
    },
  };
  return `${base.replace(/\/$/, '')}/explore?schemaVersion=1&orgId=1&panes=${encodeURIComponent(JSON.stringify(panes))}`;
}

// --- gate de release ---

export type GateStage = 'building' | 'deploying' | 'testing' | 'done' | 'failed' | 'skipped';
export type GateDecision = 'approved' | 'blocked' | 'error';
export type CheckCount = { name: string; passA: number; runsA: number; passB: number; runsB: number };
export type GateScenario = {
  scenarioId: string;
  name: string;
  metric: MetricName;
  stage?: GateStage;
  experimentId?: string;
  outcome?: Outcome;
  decision?: GateDecision;
  reasons: string[];
  regressions?: CheckCount[];
  preexisting?: CheckCount[];
  primary?: Comparison;
  cleanedUp: boolean;
  note?: string;
};
export type Gate = {
  id: string;
  repo: string;
  pr?: number;
  base: string;
  head: string;
  scenarios?: string[];
  inconclusive: 'block' | 'pass';
  runUrl?: string;
  status: 'queued' | 'running' | 'done';
  decision?: GateDecision;
  summary?: string;
  error?: string;
  stage?: GateStage;
  imageA?: string;
  imageB?: string;
  buildA?: { id: number; url: string };
  buildB?: { id: number; url: string };
  results: GateScenario[];
  requestedBy?: string;
  createdAt: string;
  startedAt?: string;
  endedAt?: string;
  commented: boolean;
  // Só no GET de um gate: o relatório (o mesmo do comentário no PR).
  markdown?: string;
};

export const api = {
  health: () => call<Health>('GET', '/api/health'),
  me: () => call<Me>('GET', '/api/auth/me'),
  login: (username: string, password: string) => call<Me>('POST', '/api/auth/login', { username, password }),
  logout: () => call<void>('POST', '/api/auth/logout'),
  users: () => call<User[]>('GET', '/api/users'),
  createUser: (username: string, password: string, admin: boolean) => call<User>('POST', '/api/users', { username, password, admin }),
  deleteUser: (username: string) => call<void>('DELETE', `/api/users/${encodeURIComponent(username)}`),
  containers: () => call<Container[]>('GET', '/api/containers'),
  deployments: () => call<DeploymentInfo[]>('GET', '/api/deployments'),
  scenarios: () => call<Scenario[]>('GET', '/api/scenarios'),
  scenario: (id: string) => call<Scenario>('GET', `/api/scenarios/${id}`),
  createScenario: (s: Omit<Scenario, 'id'>) => call<Scenario>('POST', '/api/scenarios', s),
  updateScenario: (s: Scenario) => call<Scenario>('PUT', `/api/scenarios/${s.id}`, s),
  deleteScenario: (id: string) => call<void>('DELETE', `/api/scenarios/${id}`),
  importPostman: (collection: unknown) => call<PostmanImport>('POST', '/api/import/postman', collection),
  importOpenAPI: (text: string, source: string) => call<Catalog>('POST', `/api/import/openapi?source=${encodeURIComponent(source)}`, undefined, text),
  fetchOpenAPI: (baseUrl: string, path: string) => call<Catalog>('POST', '/api/import/openapi/fetch', { baseUrl, path }),
  coverage: (sc: Partial<Scenario>) => call<Coverage | null>('POST', '/api/coverage', sc),
  startRun: (scenarioId: string) => call<Run>('POST', `/api/scenarios/${scenarioId}/runs`),
  runs: (scenarioId?: string) => call<Run[]>('GET', `/api/runs${scenarioId ? `?scenarioId=${scenarioId}` : ''}`),
  run: (id: string) => call<RunDetail>('GET', `/api/runs/${id}`),
  diagnostics: (id: string) => call<Diagnostics>('GET', `/api/runs/${id}/diagnostics`),
  abortRun: (id: string) => call<void>('POST', `/api/runs/${id}/abort`),
  setReference: (scenarioId: string, runId: string) => call<{ referenceRunId: string }>('PUT', `/api/scenarios/${scenarioId}/reference`, { runId }),
  analyze: (runId: string) => call<Report>('POST', `/api/runs/${runId}/analysis`),
  chat: (runId: string) => call<ChatMessage[]>('GET', `/api/runs/${runId}/chat`),
  ask: (runId: string, message: string) => call<ChatMessage[]>('POST', `/api/runs/${runId}/chat`, { message }),
  clearChat: (runId: string) => call<void>('DELETE', `/api/runs/${runId}/chat`),
  fixes: (runId?: string) => call<FixAttempt[]>('GET', `/api/fixes${runId ? `?runId=${runId}` : ''}`),
  fix: (id: string) => call<FixAttempt>('GET', `/api/fixes/${id}`),
  createFix: (runId: string, index: number) => call<FixAttempt>('POST', `/api/runs/${runId}/fixes`, { index }),
  approveFix: (id: string) => call<FixAttempt>('POST', `/api/fixes/${id}/approve`),
  rejectFix: (id: string) => call<FixAttempt>('POST', `/api/fixes/${id}/reject`),
  experiments: (scenarioId?: string) => call<Experiment[]>('GET', `/api/experiments${scenarioId ? `?scenarioId=${scenarioId}` : ''}`),
  experiment: (id: string) => call<Experiment>('GET', `/api/experiments/${id}`),
  createExperiment: (s: ExperimentSpec) => call<Experiment>('POST', '/api/experiments', s),
  abortExperiment: (id: string) => call<void>('POST', `/api/experiments/${id}/abort`),
  gates: (repo?: string) => call<Gate[]>('GET', `/api/gates${repo ? `?repo=${encodeURIComponent(repo)}` : ''}`),
  gate: (id: string) => call<Gate>('GET', `/api/gates/${id}`),
  abortGate: (id: string) => call<void>('POST', `/api/gates/${id}/abort`),
  generateHypotheses: (scenarioId: string) => call<Generation>('POST', `/api/scenarios/${scenarioId}/hypotheses`),
  generations: (scenarioId: string) => call<Generation[]>('GET', `/api/hypothesis-generations?scenarioId=${encodeURIComponent(scenarioId)}`),
  generation: (id: string) => call<Generation>('GET', `/api/hypothesis-generations/${id}`),
  hypotheses: (scenarioId?: string, generationId?: string) => {
    const q = new URLSearchParams();
    if (scenarioId) q.set('scenarioId', scenarioId);
    if (generationId) q.set('generationId', generationId);
    const qs = q.toString();
    return call<Hypothesis[]>('GET', `/api/hypotheses${qs ? `?${qs}` : ''}`);
  },
  hypothesis: (id: string) => call<HypothesisView>('GET', `/api/hypotheses/${id}`),
  updateHypothesisPlan: (id: string, plan: unknown) => call<Hypothesis>('PUT', `/api/hypotheses/${id}/plan`, plan),
  runHypothesis: (id: string) => call<Hypothesis>('POST', `/api/hypotheses/${id}/run`),
  abortHypothesis: (id: string) => call<void>('POST', `/api/hypotheses/${id}/abort`),
  dismissHypothesis: (id: string, dismiss: boolean) => call<Hypothesis>('POST', `/api/hypotheses/${id}/dismiss`, { dismiss }),
  hypothesisRegression: (id: string) => call<Scenario>('POST', `/api/hypotheses/${id}/regression-scenario`),
  hypothesisFix: (id: string) => call<FixAttempt>('POST', `/api/hypotheses/${id}/fix`),
  aiSettings: () => call<AISettings>('GET', '/api/settings/ai'),
  saveAISettings: (s: AISettings) => call<AISettings>('PUT', '/api/settings/ai', { provider: s.provider, model: s.model }),
};

// Mesma conversão de perfil em stages do backend (internal/scenario), para a prévia no editor.
export function profileStages(p: Profile): { durationSeconds: number; target: number }[] {
  const d = p.durationSeconds;
  const n = openModel(p) ? p.rate! : p.vus;
  const part = (f: number) => Math.max(1, Math.floor(d * f));
  switch (p.type) {
    case 'ramp':
      return [{ durationSeconds: d, target: n }];
    case 'plateau': {
      const up = part(0.1);
      const down = part(0.1);
      return [
        { durationSeconds: up, target: n },
        { durationSeconds: d - up - down, target: n },
        { durationSeconds: down, target: 0 },
      ];
    }
    case 'spike': {
      const base = Math.max(1, Math.floor(n / 5));
      const [warm, su, sh, sd] = [part(0.3), part(0.05), part(0.2), part(0.05)];
      return [
        { durationSeconds: warm, target: base },
        { durationSeconds: su, target: n },
        { durationSeconds: sh, target: n },
        { durationSeconds: sd, target: base },
        { durationSeconds: d - warm - su - sh - sd, target: base },
      ];
    }
  }
}

// --- Invariantes (Etapa 2): regras conferidas durante a execução, sem tolerância ---

export type InvariantKind = 'auth' | 'access' | 'consistency' | 'errors' | 'custom';
export type InvariantWhen = 'during' | 'end' | 'both';

export type Invariant = {
  id: string;
  name: string;
  kind: InvariantKind;
  description?: string;
  when?: InvariantWhen; // vazio = durante
  everySeconds?: number; // vazio = 2
  setup?: Step[]; // uma vez antes da primeira avaliação
  check: Step[]; // a cada avaliação
};

export type InvariantOutcome = 'held' | 'violated' | 'inconclusive';

export type StepResult = {
  step: string;
  user?: string;
  method: string;
  path: string;
  status: number;
  ms: number;
  error?: string;
  body?: string;
  request?: string;
  outcome: 'passed' | 'failed' | 'unavailable' | 'missing' | 'login_failed';
  failedAsserts?: string[];
};

export type InvariantSample = {
  t: number;
  outcome: InvariantOutcome;
  final?: boolean;
  setup?: boolean;
  steps: StepResult[];
  phase: string;
  fault?: string;
};

export type InvariantResult = {
  id: string;
  name: string;
  kind: InvariantKind;
  kindLabel: string;
  description?: string;
  status: 'mantida' | 'violada' | 'inconclusiva';
  evaluations: number;
  held: number;
  violations: number;
  inconclusive: number;
  firstViolationAt?: number;
  final?: InvariantOutcome;
  phases: { phase: string; evaluations: number; violations: number; inconclusive: number }[];
  violationTimes?: number[];
  samples: InvariantSample[];
};
