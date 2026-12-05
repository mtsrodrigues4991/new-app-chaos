import { useEffect, useState } from 'react';
import {
  api,
  CodeRef,
  CodeSnapshot,
  Criterion,
  FixCheck,
  CriterionResult,
  Generation,
  Hypothesis,
  HypothesisAxis,
  HypothesisOutcome,
  HypothesisPlan,
  HypothesisStatus,
  HypothesisView,
  Journey,
  Profile,
  Scenario,
  targetName,
  Trial,
} from '../api';
import { faultMeta } from '../faults';
import { fixOutcomeClass, fixOutcomeLabel } from './Fixes';
import { go, query } from '../router';
import RichText from '../components/RichText';
import Icon from '../components/Icon';
import { modeLabel, profileLabel } from './ScenarioEditor';

// --- rótulos ---

const axisLabel: Record<HypothesisAxis, string> = {
  performance: 'Desempenho',
  resilience: 'Resiliência',
  security: 'Segurança',
};

const axisHelp: Record<HypothesisAxis, string> = {
  performance: 'lento ou caro sob carga',
  resilience: 'se comporta mal quando uma dependência falha',
  security: 'responde o que não devia',
};

const statusLabel: Record<HypothesisStatus, string> = {
  proposed: 'Proposta',
  not_runnable: 'Não executável',
  queued: 'Na fila',
  running: 'Rodando',
  confirmed: 'Confirmada',
  refuted: 'Refutada',
  inconclusive: 'Inconclusiva',
  failed: 'Falhou',
  dismissed: 'Descartada',
};

// Confirmada é o alerta (o sintoma apareceu); refutada é o alívio.
const statusClass: Record<HypothesisStatus, string> = {
  proposed: 'proposed',
  not_runnable: '',
  queued: 'running',
  running: 'running',
  confirmed: 'confirmed',
  refuted: 'completed',
  inconclusive: 'aborted',
  failed: 'failed',
  dismissed: '',
};

const outcomeLabel: Record<HypothesisOutcome, string> = {
  confirmed: 'Confirmada: o sintoma se repetiu',
  refuted: 'Refutada: o sintoma não apareceu',
  inconclusive: 'Inconclusiva',
};
const outcomeClass: Record<HypothesisOutcome, string> = { confirmed: 'fragil', refuted: 'resiliente', inconclusive: 'atencao' };

// Métricas dos critérios (internal/oracle): nome para pessoas e unidade.
const metricInfo: Record<string, { label: string; unit: string }> = {
  p50: { label: 'p50', unit: ' ms' },
  p90: { label: 'p90', unit: ' ms' },
  p95: { label: 'p95', unit: ' ms' },
  p99: { label: 'p99', unit: ' ms' },
  avg: { label: 'latência média', unit: ' ms' },
  error_rate: { label: 'taxa de erro', unit: '%' },
  rps: { label: 'vazão', unit: ' req/s' },
  checks_failed: { label: 'conferências reprovadas', unit: '' },
  checks_failed_pct: { label: 'conferências reprovadas', unit: '%' },
  stalled_seconds: { label: 'tempo sem resposta', unit: ' s' },
  probe_failures: { label: 'sondas com falha', unit: '' },
  recovery_seconds: { label: 'tempo de recuperação', unit: ' s' },
  score: { label: 'nota de resiliência', unit: '' },
  invariant_violations: { label: 'violações da invariante', unit: '' },
};

const opText: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤' };

const assertOpText: Record<string, string> = {
  equals: 'igual a',
  contains: 'contém',
  matches: 'casa com',
  not_empty: 'não vazio',
  empty: 'vazio',
  exists: 'existe',
};

const when = (s?: string) => (s ? new Date(s).toLocaleString('pt-BR') : '—');
const num = (v: number) => v.toLocaleString('pt-BR', { maximumFractionDigits: 2 });
const short = (s: string, max: number) => (s.length > max ? `${s.slice(0, max).trimEnd()}…` : s);
const done = (s: HypothesisStatus) => s !== 'queued' && s !== 'running';

function unitOf(metric: string): string {
  return metricInfo[metric]?.unit ?? '';
}

// "p95 durante a falha f1 > 2000 ms", como o Criterion.String() do backend, em português.
export function criterionText(c: Criterion): string {
  const m = metricInfo[c.metric]?.label ?? c.metric;
  let where = c.scope === 'steady' ? 'na janela estável' : c.scope === 'fault' ? `durante a falha ${c.fault ?? ''}` : 'na execução';
  if (c.metric === 'recovery_seconds') where = `depois da falha ${c.fault ?? ''}`;
  if (c.request) where += ` em ${c.request}`;
  return `${m} ${where} ${opText[c.op] ?? c.op} ${num(c.value)}${unitOf(c.metric)}`;
}

function commitUrl(code: CodeSnapshot): string {
  return `https://github.com/${code.repo}/commit/${code.commit}`;
}

function CodeVersion({ code }: { code: CodeSnapshot }) {
  return (
    <>
      <span className="mono">{code.repo}</span> ({code.branch}
      {code.path ? `, pasta ${code.path}` : ''}), commit{' '}
      <a href={commitUrl(code)} target="_blank" rel="noreferrer">
        <code>{code.commit.slice(0, 12)}</code>
      </a>
      {code.pinned ? ' (o implantado no alvo)' : ' (topo do branch na hora da leitura)'}
    </>
  );
}

function StatusBadge({ status }: { status: HypothesisStatus }) {
  return <span className={`badge ${statusClass[status]}`}>{statusLabel[status]}</span>;
}

function AxisPill({ axis }: { axis: HypothesisAxis }) {
  return (
    <span className={`pill axis-${axis}`} title={axisHelp[axis]}>
      {axisLabel[axis] ?? axis}
    </span>
  );
}

function EvidenceLink({ e }: { e: CodeRef }) {
  const label = `${e.file}${e.line ? `:${e.line}` : ''}`;
  return (
    <>
      {e.url && !e.missing ? (
        <a className="mono" href={e.url} target="_blank" rel="noreferrer">
          {label}
        </a>
      ) : (
        <span className="mono">{label}</span>
      )}
      {e.missing && <span className="pill bad"> arquivo não existe no commit lido</span>}
    </>
  );
}

// --- lista ---

export default function Hypotheses() {
  const [scenarios, setScenarios] = useState<Scenario[] | null>(null);
  const [scenarioId, setScenarioId] = useState(query('cenario') ?? '');
  const [gens, setGens] = useState<Generation[]>([]);
  const [items, setItems] = useState<Hypothesis[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [genError, setGenError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const [axis, setAxis] = useState<HypothesisAxis | ''>('');
  const [showDismissed, setShowDismissed] = useState(false);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    api
      .scenarios()
      .then(setScenarios)
      .catch((e: Error) => setError(e.message));
  }, []);

  const withCode = (scenarios ?? []).filter((s) => s.code?.repo);
  const sc = withCode.find((s) => s.id === scenarioId);

  // Sem cenário escolhido (ou escolhido um sem repositório), fica com o primeiro que tem código.
  useEffect(() => {
    if (scenarios && !sc && withCode.length > 0) pick(withCode[0].id);
  }, [scenarios]);

  const pick = (id: string) => {
    setScenarioId(id);
    setGens([]);
    setItems(null);
    setGenError(null);
    window.history.replaceState(null, '', `#/hipoteses?cenario=${encodeURIComponent(id)}`);
  };

  useEffect(() => {
    if (!sc) return;
    let stop = false;
    const load = () =>
      Promise.all([api.generations(sc.id), api.hypotheses(sc.id)])
        .then(([g, h]) => {
          if (stop) return;
          setGens(g);
          setItems(h);
          setError(null);
        })
        .catch((e: Error) => !stop && setError(e.message));
    load();
    const t = setInterval(load, 4000);
    return () => {
      stop = true;
      clearInterval(t);
    };
  }, [sc?.id, tick]);

  const generate = async () => {
    if (!sc) return;
    setStarting(true);
    setGenError(null);
    try {
      const g = await api.generateHypotheses(sc.id);
      if (g) setGens((prev) => [g, ...prev.filter((x) => x.id !== g.id)]);
    } catch (e) {
      setGenError((e as Error).message);
    }
    setStarting(false);
    setTick((n) => n + 1);
  };

  const latest = gens[0];
  const generating = latest?.status === 'running';
  const list = items ?? [];
  const dismissed = list.filter((h) => h.status === 'dismissed').length;
  const visible = list.filter((h) => (showDismissed || h.status !== 'dismissed') && (!axis || h.axis === axis));
  const countAxis = (a: HypothesisAxis) => list.filter((h) => h.axis === a && (showDismissed || h.status !== 'dismissed')).length;

  return (
    <section className="hyp-page">
      <h1>Hipóteses</h1>
      <p className="muted">
        A IA lê o código da aplicação e levanta suspeitas (consulta N+1, pool pequeno, falta de timeout, rota sem checagem de dono…). Cada
        suspeita vem com um experimento: carga, falhas e critérios em números. O experimento roda contra o alvo de verdade e uma regra sem IA
        decide se a suspeita foi <b>confirmada</b>, <b>refutada</b> ou ficou <b>inconclusiva</b>. A IA só suspeita; quem prova é o experimento.
      </p>
      {error && <p className="error">Erro: {error}</p>}
      {scenarios && withCode.length === 0 && (
        <div className="card empty">
          <p>Nenhum cenário tem o código da aplicação configurado.</p>
          <p className="muted small">
            As hipóteses saem do código: abra um <a href="#/cenarios">cenário</a> e preencha "Código da aplicação" (repositório e branch no
            GitHub).
          </p>
        </div>
      )}
      {withCode.length > 0 && (
        <div className="card hyp-toolbar">
          <label>
            Cenário
            <select value={sc?.id ?? ''} onChange={(e) => pick(e.target.value)}>
              {withCode.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name} ({targetName(s.target)})
                </option>
              ))}
            </select>
          </label>
          {sc && (
            <span className="muted small">
              código em <span className="mono">{sc.code!.repo}</span> ({sc.code!.branch || 'branch padrão'}
              {sc.code!.path ? `, pasta ${sc.code!.path}` : ''})
            </span>
          )}
          <button className="primary" disabled={!sc || starting || generating} onClick={generate}>
            <Icon name="sparkle" size={16} />
            {generating ? 'Gerando…' : starting ? 'Pedindo…' : 'Gerar hipóteses a partir do código'}
          </button>
        </div>
      )}
      {genError && <p className="error">Não deu para gerar: {genError}</p>}
      {latest && <GenerationCard g={latest} />}

      {sc && items && (
        <>
          {list.length > 0 && (
            <div className="hyp-filters" role="group" aria-label="Filtrar por eixo">
              <button className={axis === '' ? 'selected' : ''} aria-pressed={axis === ''} onClick={() => setAxis('')}>
                Todos os eixos
              </button>
              {(Object.keys(axisLabel) as HypothesisAxis[]).map((a) => (
                <button key={a} className={axis === a ? 'selected' : ''} aria-pressed={axis === a} onClick={() => setAxis(a)} title={axisHelp[a]}>
                  {axisLabel[a]} <span className="tab-count">{countAxis(a)}</span>
                </button>
              ))}
              {dismissed > 0 && (
                <label className="check">
                  <input type="checkbox" checked={showDismissed} onChange={(e) => setShowDismissed(e.target.checked)} />
                  Mostrar descartadas ({dismissed})
                </label>
              )}
            </div>
          )}
          {list.length === 0 && !generating && (
            <div className="card empty">
              <p>Nenhuma hipótese ainda para este cenário.</p>
              <p className="muted small">
                Use "Gerar hipóteses a partir do código". Se o cenário tiver uma execução de referência (☆), os limites dos critérios são
                calibrados por ela.
              </p>
            </div>
          )}
          {list.length > 0 && visible.length === 0 && <p className="muted">Nenhuma hipótese com esse filtro.</p>}
          <div className="hyp-grid">
            {visible.map((h) => (
              <HypothesisCard key={h.id} h={h} onChange={() => setTick((n) => n + 1)} />
            ))}
          </div>
        </>
      )}
    </section>
  );
}

function elapsed(from: string): string {
  const s = Math.max(0, Math.round((Date.now() - new Date(from).getTime()) / 1000));
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

function GenerationCard({ g }: { g: Generation }) {
  return (
    <div className="card hyp-gen">
      <div className="card-head">
        <h2>
          <Icon name="sparkle" size={18} />
          {g.status === 'running' ? 'A IA está lendo o código' : 'Última geração'}
        </h2>
        <span className={`badge ${g.status === 'running' ? 'running' : g.status === 'done' ? 'completed' : 'failed'}`}>
          {g.status === 'running' ? 'Em andamento' : g.status === 'done' ? `${g.count} hipótese${g.count === 1 ? '' : 's'}` : 'Falhou'}
        </span>
      </div>
      {g.status === 'running' && (
        <p>
          Lendo os arquivos do repositório, procurando suspeitas e montando um experimento para cada uma. Costuma levar alguns minutos; esta
          tela se atualiza sozinha. Tempo até agora: {elapsed(g.createdAt)}.
        </p>
      )}
      {g.status === 'failed' && <p className="error">{g.error || 'A geração falhou sem dizer por quê.'}</p>}
      {g.overview && (
        <div className="report">
          <h3>Visão geral do código</h3>
          <RichText text={g.overview} />
        </div>
      )}
      <p className="muted small report-meta">
        Pedida por {g.createdBy || 'usuário local'} em {when(g.createdAt)}
        {g.code && (
          <>
            {' · '}código lido: <CodeVersion code={g.code} />
            {g.code.filesRead?.length ? `, ${g.code.filesRead.length} arquivo(s)` : ''}
          </>
        )}
        {g.baseRunId ? (
          <>
            {' · '}limites calibrados pela execução <a href={`#/execucoes/${g.baseRunId}`}>#{g.baseRunId.slice(0, 8)}</a>
          </>
        ) : g.status !== 'running' ? (
          ' · sem execução para calibrar os limites'
        ) : (
          ''
        )}
        {g.usage && ` · ${g.usage.model}, ${g.usage.inputTokens + g.usage.outputTokens} tokens${g.usage.toolCalls ? `, ${g.usage.toolCalls} leituras` : ''}`}
      </p>
      {g.code?.filesRead && g.code.filesRead.length > 0 && (
        <details className="code-read small">
          <summary>Arquivos lidos pela IA</summary>
          <ul>
            {g.code.filesRead.map((f) => (
              <li key={f} className="mono">
                {f}
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

function HypothesisCard({ h, onChange }: { h: Hypothesis; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const ev = h.evidence?.[0];
  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.runHypothesis(h.id);
      onChange();
    } catch (e) {
      setError((e as Error).message);
    }
    setBusy(false);
  };
  const canRun = done(h.status) && h.status !== 'dismissed';
  return (
    <article className={`card hyp-card status-${h.status}`}>
      <div className="hyp-card-head">
        <span className="muted small tnum">#{h.priority}</span>
        <AxisPill axis={h.axis} />
        <StatusBadge status={h.status} />
        {lastCheck(h) && <span className={`grade-chip ${fixOutcomeClass[lastCheck(h)!.outcome]}`}>{fixOutcomeLabel[lastCheck(h)!.outcome]}</span>}
      </div>
      <h3>
        <a href={`#/hipoteses/${h.id}`}>{h.title}</a>
      </h3>
      <p className="small">{short(h.suspicion, 240)}</p>
      {ev && (
        <p className="small hyp-ev">
          <EvidenceLink e={ev} />
          {h.evidence && h.evidence.length > 1 && <span className="muted"> e mais {h.evidence.length - 1}</span>}
        </p>
      )}
      {h.status === 'not_runnable' && h.invalid && <p className="small muted">Não roda no cenário atual: {h.invalid}</p>}
      {h.decision && h.status !== 'dismissed' && <p className="small muted">{h.decision.reason}</p>}
      {h.status === 'failed' && h.error && <p className="small error">{h.error}</p>}
      {error && <p className="small error">{error}</p>}
      <div className="actions hyp-card-actions">
        {canRun && (
          <button className={h.status === 'proposed' ? 'primary' : ''} disabled={busy} onClick={run}>
            <Icon name="play" size={14} />
            {busy ? 'Pondo na fila…' : h.trials?.length || h.decision ? 'Rodar de novo' : 'Rodar experimento'}
          </button>
        )}
        <a className="button" href={`#/hipoteses/${h.id}`}>
          Detalhes
        </a>
      </div>
    </article>
  );
}

// --- detalhe ---

export function HypothesisDetail({ id }: { id: string }) {
  const [h, setH] = useState<HypothesisView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [tick, setTick] = useState(0);
  const [regression, setRegression] = useState<Scenario | null>(null);

  const status = h?.status;
  useEffect(() => {
    let stop = false;
    const load = () =>
      api
        .hypothesis(id)
        .then((x) => {
          if (stop) return;
          setH(x);
          setError(null);
        })
        .catch((e: Error) => !stop && setError(e.message));
    load();
    // Atualiza sozinha enquanto o experimento está na fila ou rodando.
    const live = status === 'queued' || status === 'running';
    const t = live ? setInterval(load, 3000) : undefined;
    return () => {
      stop = true;
      if (t) clearInterval(t);
    };
  }, [id, tick, status === 'queued' || status === 'running']);

  if (!h) return error ? <p className="error">Erro: {error}</p> : <p className="muted">Carregando…</p>;

  const act = async (name: string, fn: () => Promise<unknown>) => {
    setBusy(name);
    setActionError(null);
    try {
      await fn();
    } catch (e) {
      setActionError((e as Error).message);
    }
    setBusy(null);
    setTick((n) => n + 1);
  };
  const isDone = done(h.status);
  const trials = h.trials ?? [];
  const reps = h.plan.repetitions && h.plan.repetitions > 0 ? h.plan.repetitions : 2;
  const validTrials = trials.filter((t) => t.valid).length;
  const regressionId = regression?.id ?? h.regressionScenarioId;

  const proposeFix = () =>
    act('fix', async () => {
      const a = await api.hypothesisFix(h.id);
      go(`/correcoes/${a.id}`);
    });

  return (
    <section className="hyp-page">
      <div className="crumbs">
        <nav aria-label="Trilha">
          <a href={`#/hipoteses?cenario=${encodeURIComponent(h.scenarioId)}`}>Hipóteses</a>
          <span aria-hidden="true">/</span>
          <span className="current">{h.title}</span>
          <span className="mono">#{h.id.slice(0, 8)}</span>
        </nav>
        <div className="toolbar">
          {isDone && h.status !== 'dismissed' && (
            <button className="primary" disabled={!!busy} onClick={() => act('run', () => api.runHypothesis(h.id))}>
              <Icon name="play" size={16} />
              {busy === 'run' ? 'Pondo na fila…' : trials.length || h.decision ? 'Rodar de novo' : 'Rodar experimento'}
            </button>
          )}
          {!isDone && (
            <button className="danger" disabled={!!busy} onClick={() => act('abort', () => api.abortHypothesis(h.id))}>
              <Icon name="stop" size={16} />
              {busy === 'abort' ? 'Abortando…' : h.status === 'queued' ? 'Tirar da fila' : 'Abortar'}
            </button>
          )}
          {h.status === 'confirmed' && (
            <button className="primary" disabled={!!busy} onClick={proposeFix} title="A IA escreve um patch para o problema confirmado; ele vira PR em rascunho depois de aprovado">
              <Icon name="sparkle" size={16} />
              {busy === 'fix' ? 'A IA está escrevendo a correção…' : 'Propor correção'}
            </button>
          )}
          {regressionId ? (
            <a className="button" href={`#/cenarios/${regressionId}`}>
              <Icon name="scenario" size={16} /> Abrir cenário de regressão
            </a>
          ) : (
            h.status !== 'not_runnable' && (
              <button
                disabled={!!busy}
                onClick={() => act('regression', async () => setRegression(await api.hypothesisRegression(h.id)))}
                title="Salva o experimento como um cenário comum, para rodar de novo à mão, num A/B ou no gate de release: lá, o sintoma voltar na candidata barra o PR"
              >
                <Icon name="scenario" size={16} />
                {busy === 'regression' ? 'Salvando…' : 'Salvar como cenário de regressão'}
              </button>
            )
          )}
          {isDone &&
            (h.status === 'dismissed' ? (
              <button disabled={!!busy} onClick={() => act('dismiss', () => api.dismissHypothesis(h.id, false))}>
                Trazer de volta
              </button>
            ) : (
              <button disabled={!!busy} onClick={() => act('dismiss', () => api.dismissHypothesis(h.id, true))} title="Esconde a hipótese da lista">
                <Icon name="x" size={16} /> Descartar
              </button>
            ))}
        </div>
      </div>

      {busy === 'fix' && (
        <p className="notice">
          A IA está lendo o código e escrevendo um patch para esta hipótese. Costuma levar alguns minutos; não feche a página. Ao terminar, a
          tentativa de correção abre sozinha.
        </p>
      )}
      {actionError && <p className="error">Erro: {actionError}</p>}
      {error && <p className="error">Erro ao atualizar: {error}</p>}

      <div className="card">
        <div className="card-head">
          <h2>{h.title}</h2>
          <div className="actions">
            <AxisPill axis={h.axis} />
            <StatusBadge status={h.status} />
            {lastCheck(h) && <span className={`grade-chip ${fixOutcomeClass[lastCheck(h)!.outcome]}`}>{fixOutcomeLabel[lastCheck(h)!.outcome]}</span>}
          </div>
        </div>
        <p className="muted small">
          Prioridade {h.priority} na geração de {when(h.createdAt)} · cenário{' '}
          <a href={`#/cenarios/${h.scenarioId}`}>{h.derived?.name ?? h.scenarioId.slice(0, 8)}</a>
          {h.code && (
            <>
              {' · '}código: <CodeVersion code={h.code} />
            </>
          )}
        </p>
        <div className="ai-grid">
          <div>
            <h3>Suspeita</h3>
            <p>{h.suspicion}</p>
          </div>
          <div>
            <h3>Previsão</h3>
            <p>{h.prediction}</p>
            <p className="muted small">É o que deve acontecer no experimento se a suspeita for verdadeira.</p>
          </div>
        </div>
        {h.status === 'not_runnable' && h.invalid && (
          <p className="notice">
            <b>O plano não roda no cenário atual:</b> {h.invalid}. Ajuste o plano abaixo (ou o cenário) e rode de novo.
          </p>
        )}
        {h.status === 'failed' && h.error && <p className="error">O experimento não chegou ao fim: {h.error}</p>}
        {h.status === 'queued' && (
          <p className="notice">
            Na fila{h.queue > 0 ? `, posição ${h.queue}` : ''}: roda quando o app estiver livre (uma execução por vez).
          </p>
        )}
        {h.status === 'running' && (
          <p className="notice">
            Rodando agora: {trials.length} execução(ões) avaliada(s), {validTrials} válida(s) de {reps} necessárias. Cada execução aparece na
            tabela abaixo quando termina; a que está em andamento aparece em <a href="#/execucoes">Execuções</a>.
          </p>
        )}
        {h.fixIds && h.fixIds.length > 0 && (
          <p className="small">
            Tentativas de correção:{' '}
            {h.fixIds.map((f, i) => (
              <span key={f}>
                {i > 0 && ', '}
                <a href={`#/correcoes/${f}`}>#{f.slice(0, 8)}</a>
              </span>
            ))}
          </p>
        )}
      </div>

      <Result h={h} reps={reps} />

      {(h.fixChecks ?? []).map((c) => (
        <FixCheckCard key={c.fixId} c={c} />
      ))}

      <div className="card">
        <div className="card-head">
          <h2>Evidências no código</h2>
          <span className="muted small">o que levantou a suspeita</span>
        </div>
        {(h.evidence ?? []).length === 0 && <p className="muted">A IA não citou trechos do código.</p>}
        {(h.evidence ?? []).map((e, i) => (
          <div key={i} className="hyp-evidence">
            <p className="small">
              <EvidenceLink e={e} />
            </p>
            {e.missing && <p className="notice small">A IA citou um arquivo que não existe no commit lido: trate esta evidência com cuidado.</p>}
            {e.snippet && <pre className="code">{e.snippet}</pre>}
          </div>
        ))}
      </div>

      <div className="card">
        <div className="card-head">
          <h2>Experimento</h2>
          {h.planEditedBy ? <span className="pill">plano editado por {h.planEditedBy}</span> : <span className="muted small">plano proposto pela IA</span>}
        </div>
        <PlanView plan={h.plan} derived={h.derived} />
        <PlanEditor h={h} disabled={!isDone} onSaved={() => setTick((n) => n + 1)} />
      </div>
    </section>
  );
}

function Result({ h, reps }: { h: HypothesisView; reps: number }) {
  const trials = h.trials ?? [];
  if (!h.decision && trials.length === 0) {
    if (h.status === 'proposed' || h.status === 'not_runnable')
      return (
        <div className="card">
          <h2>Resultado</h2>
          <p className="muted">
            O experimento ainda não rodou. Ele roda {reps} vez(es) e a suspeita só é confirmada se o sintoma aparecer em todas as execuções
            válidas.
          </p>
        </div>
      );
    return null;
  }
  const d = h.decision;
  return (
    <div className="card table-card">
      <div className="card-head" style={{ padding: '16px 20px 0' }}>
        <h2>Resultado</h2>
        <span className="muted small">decisão por regra, sem IA</span>
      </div>
      {d && (
        <div style={{ padding: '0 20px' }}>
          <p style={{ fontSize: 20, margin: '12px 0' }}>
            <span className={`grade-chip ${outcomeClass[d.outcome]}`}>{outcomeLabel[d.outcome]}</span>
          </p>
          <p>{d.reason}</p>
          <p className="muted small">
            {d.reproduced} de {d.valid} execução(ões) válida(s) reproduziram o sintoma · {reps} necessária(s)
            {h.runBy ? ` · rodado por ${h.runBy}` : ''}
            {h.endedAt ? ` em ${when(h.endedAt)}` : ''}
          </p>
        </div>
      )}
      <table>
        <thead>
          <tr>
            <th>#</th>
            <th>Execução</th>
            <th>Válida?</th>
            <th>Saturou?</th>
            <th>Critérios (medido × limite)</th>
            <th>Reproduziu?</th>
            <th style={{ textAlign: 'right' }}>Nota</th>
          </tr>
        </thead>
        <tbody>
          {trials.map((t, i) => (
            <TrialRow key={t.runId || i} t={t} i={i} />
          ))}
          {trials.length === 0 && (
            <tr>
              <td colSpan={7} className="muted">
                A primeira execução ainda está rodando.
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
}

// lastCheck é o re-teste mais recente de uma correção desta hipótese.
function lastCheck(h: Hypothesis): FixCheck | undefined {
  const cs = h.fixChecks ?? [];
  return cs.length ? cs[cs.length - 1] : undefined;
}

// O re-teste de uma correção pelo oráculo desta hipótese: as mesmas regras nas versões A e B.
function FixCheckCard({ c }: { c: FixCheck }) {
  const side = (label: string, d: FixCheck['a'], trials: Trial[]) => (
    <>
      <tr>
        <td colSpan={7}>
          <b>{label}</b> <span className="muted small">· {d.reason}</span>
        </td>
      </tr>
      {trials.map((t, i) => (
        <TrialRow key={t.runId || i} t={t} i={i} />
      ))}
    </>
  );
  return (
    <div className="card table-card">
      <div className="card-head" style={{ padding: '16px 20px 0' }}>
        <h2>Re-teste da correção</h2>
        <span className="muted small">mesmos critérios, versão atual × corrigida, sem IA</span>
      </div>
      <div style={{ padding: '0 20px' }}>
        <p style={{ fontSize: 20, margin: '12px 0' }}>
          <span className={`grade-chip ${fixOutcomeClass[c.outcome]}`}>{fixOutcomeLabel[c.outcome]}</span>
        </p>
        <p>{c.reason}</p>
        <p className="muted small">
          Correção <a href={`#/correcoes/${c.fixId}`}>#{c.fixId.slice(0, 8)}</a> ·{' '}
          <a href={`#/experimentos/${c.experimentId}`}>experimento A/B</a> · avaliado em {when(c.checkedAt)}
        </p>
      </div>
      <table>
        <thead>
          <tr>
            <th>#</th>
            <th>Execução</th>
            <th>Válida?</th>
            <th>Saturou?</th>
            <th>Critérios (medido × limite)</th>
            <th>Reproduziu?</th>
            <th style={{ textAlign: 'right' }}>Nota</th>
          </tr>
        </thead>
        <tbody>
          {side('A: versão atual', c.a, c.trialsA ?? [])}
          {side('B: versão corrigida', c.b, c.trialsB ?? [])}
        </tbody>
      </table>
    </div>
  );
}

function TrialRow({ t, i }: { t: Trial; i: number }) {
  return (
    <tr>
      <td>{i + 1}</td>
      <td>{t.runId ? <a href={`#/execucoes/${t.runId}`}>#{t.runId.slice(0, 8)}</a> : '—'}</td>
      <td>{t.valid ? 'sim' : <span className="error">não: {t.invalid || 'sem motivo'}</span>}</td>
      <td>{t.saturated ? <span title="O gerador de carga não conseguiu manter a taxa pedida">sim</span> : 'não'}</td>
      <td>
        <ul className="hyp-results">
          {(t.results ?? []).map((r, j) => (
            <ResultItem key={j} r={r} />
          ))}
        </ul>
      </td>
      <td>{t.valid ? t.reproduced ? <span className="pill bad">sim</span> : <span className="pill good">não</span> : '—'}</td>
      <td style={{ textAlign: 'right' }}>{t.score}</td>
    </tr>
  );
}

function ResultItem({ r }: { r: CriterionResult }) {
  const c = r.criterion;
  const measured = r.measured === undefined || r.measured === null ? '—' : `${num(r.measured)}${unitOf(c.metric)}`;
  const icon = r.unknown ? 'alert' : r.holds ? 'check' : 'x';
  return (
    <li className={r.unknown ? 'unknown' : r.holds ? 'holds' : 'fails'}>
      <Icon name={icon} size={14} />
      <span>
        {r.text || criterionText(c)}: medido <b className="tnum">{measured}</b>
        {r.unknown ? ' (não deu para medir)' : r.holds ? ' — valeu' : ' — não valeu'}
        {r.note && <span className="muted"> · {r.note}</span>}
      </span>
    </li>
  );
}

// --- plano legível ---

function profileText(p: Profile): string {
  const load = (p.rate ?? 0) > 0 ? `${p.rate} req/s (${p.vus} VUs pré-alocados)` : `${p.vus} VUs`;
  return `${profileLabel[p.type] ?? p.type}, ${load}, ${p.durationSeconds} s${p.warmupSeconds ? `, aquecimento de ${p.warmupSeconds} s` : ''}`;
}

function PlanView({ plan, derived }: { plan: HypothesisPlan; derived?: Scenario }) {
  const mode = plan.mode || derived?.mode;
  return (
    <div className="hyp-plan">
      <dl>
        <dt>Modo</dt>
        <dd>
          {mode ? modeLabel[mode] : '—'}
          {!plan.mode && <span className="muted"> (o do cenário)</span>}
        </dd>
        {mode !== 'chaos' && (
          <>
            <dt>Carga</dt>
            <dd>
              {plan.profile ? profileText(plan.profile) : derived ? profileText(derived.profile) : '—'}
              {!plan.profile && <span className="muted"> (a do cenário)</span>}
            </dd>
            {(plan.users ?? []).length > 0 && (
              <>
                <dt>Usuários extras</dt>
                <dd>
                  {plan.users!.map((u) => u.username).join(', ')} <span className="muted small">(só para o "entrar como")</span>
                </dd>
              </>
            )}
            {(plan.usersPerRun ?? 0) > 0 && (
              <>
                <dt>Contas por execução</dt>
                <dd>
                  {plan.usersPerRun} usuário(s) do login por execução, sempre uma faixa nova{' '}
                  <span className="muted small">(o estado da anterior não interfere)</span>
                </dd>
              </>
            )}
            <dt>Requisições mantidas</dt>
            <dd>
              {plan.keep?.length ? (
                plan.keep.map((k) => (
                  <code key={k} className="hyp-chip">
                    {k}
                  </code>
                ))
              ) : (
                <span className="muted">todas as do cenário</span>
              )}
            </dd>
          </>
        )}
        {(mode === 'chaos' || plan.probePath) && (
          <>
            <dt>Sonda</dt>
            <dd className="mono">{plan.probePath || derived?.probePath || '—'}</dd>
          </>
        )}
        <dt>Repetições</dt>
        <dd>{plan.repetitions && plan.repetitions > 0 ? plan.repetitions : 2} execuções válidas decidem</dd>
      </dl>

      {(plan.journeys ?? []).length > 0 && (
        <>
          <h3>Jornadas novas do experimento</h3>
          {plan.journeys!.map((j, i) => (
            <JourneyView key={i} j={j} />
          ))}
        </>
      )}

      {(plan.invariants ?? []).length > 0 && (
        <>
          <h3>Invariantes do experimento</h3>
          <p className="muted small">
            Regras conferidas por um cliente próprio durante a carga e as falhas, com a prova guardada na execução (somam-se às do cenário).
          </p>
          {plan.invariants!.map((inv, i) => (
            <div key={i} className="hyp-invariant">
              <p className="small">
                <code className="hyp-chip">{inv.id || `h${i + 1}`}</code> <b>{inv.name}</b>
                <span className="muted">
                  {' · '}
                  {inv.when === 'end' ? 'no fim' : inv.when === 'both' ? 'durante e no fim' : `a cada ${inv.everySeconds || 2} s`}
                  {inv.description ? ` · ${inv.description}` : ''}
                </span>
              </p>
              {(inv.setup ?? []).length > 0 && <JourneyView noWeight j={{ name: 'Preparação (uma vez)', weight: 1, steps: inv.setup! }} />}
              <JourneyView noWeight j={{ name: 'Conferência', weight: 1, steps: inv.check ?? [] }} />
            </div>
          ))}
        </>
      )}

      <h3>Falhas</h3>
      {(plan.faults ?? []).length === 0 ? (
        <p className="muted small">Nenhuma falha: o experimento só aplica carga.</p>
      ) : (
        <table className="hyp-faults">
          <thead>
            <tr>
              <th>Id</th>
              <th>Falha</th>
              <th>Início</th>
              <th>Duração</th>
              <th>Parâmetros</th>
              <th>Onde</th>
            </tr>
          </thead>
          <tbody>
            {plan.faults!.map((f, i) => {
              const meta = faultMeta[f.type];
              return (
                <tr key={i}>
                  <td className="mono">{f.id || `f${i + 1}`}</td>
                  <td>
                    <span className="fault-name">
                      <span className="swatch" style={{ ['--c' as string]: meta?.color ?? 'var(--status-neutral)' }} />
                      {meta?.label ?? f.type}
                    </span>
                  </td>
                  <td className="tnum">{f.startSeconds} s</td>
                  <td className="tnum">{f.durationSeconds} s</td>
                  <td className="small">
                    {Object.entries(f.params ?? {}).length === 0
                      ? '—'
                      : Object.entries(f.params ?? {}).map(([k, v]) => {
                          const def = meta?.params.find((p) => p.key === k);
                          return (
                            <div key={k}>
                              {def?.label ?? k}: <span className="mono">{v}</span>
                              {def?.unit ?? ''}
                            </div>
                          );
                        })}
                  </td>
                  <td className="small">
                    {f.dependency ? (
                      <>
                        {f.linkOnly ? 'no caminho do alvo até ' : 'na dependência '}
                        <span className="mono">
                          {f.dependency.namespace}/{f.dependency.deployment}
                        </span>
                      </>
                    ) : (
                      'no alvo'
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}

      <h3>Critérios: a suspeita se confirma numa execução quando todos valem</h3>
      {plan.criteria?.length ? (
        <ul className="hyp-criteria">
          {plan.criteria.map((c, i) => (
            <li key={i} className="mono">
              {criterionText(c)}
            </li>
          ))}
        </ul>
      ) : (
        <p className="error small">O plano não tem critérios.</p>
      )}
    </div>
  );
}

function JourneyView({ j, noWeight }: { j: Journey; noWeight?: boolean }) {
  return (
    <div className="hyp-journey">
      <div>
        <b>{j.name}</b> {!noWeight && <span className="muted small">peso {j.weight}</span>}
      </div>
      <ol className="small">
        {j.steps.map((s, i) => (
          <li key={i}>
            <span className="step-method mono">{s.method.toUpperCase()}</span> <span className="mono">{s.path}</span>
            {s.name && s.name !== `${s.method.toUpperCase()} ${s.path}` && <span className="muted"> · {s.name}</span>}
            {s.once && <span className="muted"> · só na primeira iteração</span>}
            {s.user && <span className="badge"> entra como {s.user}</span>}
            {s.noAuth && <span className="badge"> sem login</span>}
            {s.body && <pre className="code">{s.body}</pre>}
            {(s.extract ?? []).length > 0 && (
              <div className="muted">
                Guarda: {s.extract!.map((e) => `${e.name} ← ${e.from === 'header' ? 'cabeçalho' : 'JSON'} ${e.path}`).join('; ')}
              </div>
            )}
            {(s.asserts ?? []).length > 0 && (
              <div>
                Confere:{' '}
                {s.asserts!.map((a, k) => (
                  <span key={k}>
                    {k > 0 && '; '}
                    {a.name ? `${a.name}: ` : ''}
                    <span className="mono">
                      {a.source}
                      {a.path ? ` ${a.path}` : ''}
                    </span>{' '}
                    {assertOpText[a.op] ?? a.op}
                    {a.value !== undefined && a.value !== '' && (
                      <>
                        {' '}
                        <span className="mono">{a.value}</span>
                      </>
                    )}
                  </span>
                ))}
              </div>
            )}
          </li>
        ))}
      </ol>
    </div>
  );
}

// --- editor do plano (JSON) ---

function PlanEditor({ h, disabled, onSaved }: { h: Hypothesis; disabled: boolean; onSaved: () => void }) {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const start = () => {
    setText(JSON.stringify(h.plan, null, 2));
    setError(null);
    setOpen(true);
  };
  let parseError: string | null = null;
  let parsed: unknown = null;
  if (open) {
    try {
      parsed = JSON.parse(text);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) parseError = 'o plano precisa ser um objeto JSON ({ … })';
    } catch (e) {
      parseError = (e as Error).message;
    }
  }
  const save = async () => {
    if (parseError) return;
    const trials = h.trials?.length ?? 0;
    if (trials > 0 && !confirm('Salvar o plano novo apaga o resultado e as execuções avaliadas do plano anterior. Continuar?')) return;
    setSaving(true);
    setError(null);
    try {
      await api.updateHypothesisPlan(h.id, parsed);
      setOpen(false);
      onSaved();
    } catch (e) {
      setError((e as Error).message);
    }
    setSaving(false);
  };

  if (!open)
    return (
      <div className="actions" style={{ marginTop: 16 }}>
        <button onClick={start} disabled={disabled} title={disabled ? 'Espere o experimento terminar (ou aborte) para editar' : undefined}>
          <Icon name="edit" size={16} /> Editar o plano (JSON)
        </button>
        {disabled && <span className="muted small">Dá para editar quando o experimento não estiver na fila nem rodando.</span>}
      </div>
    );
  return (
    <div className="hyp-editor">
      <h3>Editar o plano</h3>
      <p className="muted small">
        Campos vazios usam o que está no cenário. Métricas aceitas nos critérios: {Object.keys(metricInfo).join(', ')}; trechos: steady (janela
        estável), fault (durante a falha, com "fault": id) e run (execução inteira); comparações: gt, gte, lt, lte. O backend confere o plano
        contra o cenário ao salvar.
      </p>
      <textarea className="mono" rows={Math.min(32, Math.max(12, text.split('\n').length + 1))} value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} />
      {parseError && <p className="error small">JSON inválido: {parseError}</p>}
      {error && <p className="error">O backend recusou o plano: {error}</p>}
      <div className="actions">
        <button className="primary" disabled={!!parseError || saving} onClick={save}>
          {saving ? 'Salvando…' : 'Salvar plano'}
        </button>
        <button onClick={() => setOpen(false)} disabled={saving}>
          Cancelar
        </button>
        <button className="link" onClick={start} disabled={saving}>
          Desfazer alterações
        </button>
      </div>
    </div>
  );
}
