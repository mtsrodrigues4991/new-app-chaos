import { useEffect, useState } from 'react';
import { api, Gate, GateDecision, GateScenario, GateStage, MetricName, Outcome } from '../api';

// Gate de release: o CI de um PR pede, o app mede a candidata contra a base e aprova ou barra.

const decisionLabel: Record<GateDecision, string> = { approved: 'Aprovado', blocked: 'Barrado', error: 'Sem decisão' };
// Classes de cor reaproveitadas do estado das execuções e do chip da nota.
const decisionClass: Record<GateDecision, string> = { approved: 'completed', blocked: 'failed', error: 'aborted' };
const decisionChip: Record<GateDecision, string> = { approved: 'resiliente', blocked: 'fragil', error: 'atencao' };

const stageLabel: Record<GateStage, string> = {
  building: 'Construindo base e candidata',
  deploying: 'Subindo as cópias',
  testing: 'Medindo',
  done: 'Terminado',
  failed: 'Falhou',
  skipped: 'Não rodou',
};

const outcomeLabel: Record<Outcome, string> = { melhorou: 'melhorou', piorou: 'piorou', sem_diferenca: 'sem diferença', inconclusivo: 'inconclusivo' };

const metricLabel: Record<MetricName, string> = {
  p50: 'p50 (ms)',
  p90: 'p90 (ms)',
  p95: 'p95 (ms)',
  p99: 'p99 (ms)',
  avg: 'latência média (ms)',
  error_rate: 'taxa de erro (%)',
  score: 'nota de resiliência',
  cpu_per_request: 'CPU por requisição',
};

const when = (s?: string) => (s ? new Date(s).toLocaleString('pt-BR') : '—');
const short = (ref: string) => (ref.length === 40 ? ref.slice(0, 12) : ref);
const n = (v: number) => v.toLocaleString('pt-BR', { maximumFractionDigits: 2, minimumFractionDigits: 2 });

function duration(g: Gate): string {
  if (!g.startedAt) return '—';
  const ms = new Date(g.endedAt ?? Date.now()).getTime() - new Date(g.startedAt).getTime();
  const min = Math.round(ms / 60000);
  return min < 1 ? 'menos de 1 min' : `${min} min`;
}

function StatusBadge({ g }: { g: Gate }) {
  if (g.status === 'done' && g.decision) return <span className={`badge ${decisionClass[g.decision]}`}>{decisionLabel[g.decision]}</span>;
  return <span className="badge running">{g.status === 'queued' ? 'Na fila' : g.stage ? stageLabel[g.stage] : 'Rodando'}</span>;
}

const prURL = (g: Gate) => (g.pr ? `https://github.com/${g.repo}/pull/${g.pr}` : undefined);

export default function Gates() {
  const [items, setItems] = useState<Gate[]>([]);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    const load = () =>
      api
        .gates()
        .then(setItems)
        .catch((e: Error) => setError(e.message));
    load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, []);
  return (
    <section>
      <h1>Gates de release</h1>
      <p className="muted">
        O CI de um pull request pede o gate: a base e a candidata são construídas pelo mesmo pipeline, medidas em cópias recém-criadas nos cenários
        do repositório e comparadas com a regra estatística dos experimentos, sem IA. A candidata é barrada se piorar ou se um SLO que passava na base
        (latência, erro, conferências, invariantes) reprovar nela. Como ligar no repositório: veja "Gate de release no CI" em docs/funcionalidades.md.
      </p>
      {error && <p className="error">Erro: {error}</p>}
      {items.length === 0 && !error && (
        <p className="muted">
          Nenhum gate ainda. Marque "Usar no gate de release" nos cenários do repositório (em "Código da aplicação") e chame o workflow{' '}
          <code>nac-gate.yml</code> no CI dos PRs.
        </p>
      )}
      {items.length > 0 && (
        <div className="card table-card">
          <table>
            <thead>
              <tr>
                <th>Pedido</th>
                <th>Repositório</th>
                <th>PR</th>
                <th>Base → candidata</th>
                <th>Resultado</th>
                <th>Resumo</th>
                <th>Duração</th>
              </tr>
            </thead>
            <tbody>
              {items.map((g) => (
                <tr key={g.id}>
                  <td>
                    <a href={`#/gates/${g.id}`}>{when(g.createdAt)}</a>
                  </td>
                  <td className="mono">{g.repo}</td>
                  <td>
                    {prURL(g) ? (
                      <a href={prURL(g)} target="_blank" rel="noreferrer">
                        #{g.pr}
                      </a>
                    ) : (
                      '—'
                    )}
                  </td>
                  <td className="mono small">
                    {short(g.base)} → {short(g.head)}
                  </td>
                  <td>
                    <StatusBadge g={g} />
                  </td>
                  <td className="small">{g.summary}</td>
                  <td className="small">{duration(g)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function GateView({ id }: { id: string }) {
  const [g, setG] = useState<Gate | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let stop = false;
    const load = () =>
      api
        .gate(id)
        .then((x) => {
          if (!stop) setG(x);
        })
        .catch((e: Error) => setError(e.message));
    load();
    const t = setInterval(load, 4000);
    return () => {
      stop = true;
      clearInterval(t);
    };
  }, [id]);
  if (!g) return error ? <p className="error">Erro: {error}</p> : null;
  const abort = async () => {
    if (!confirm('Abortar este gate? O experimento em andamento para, as cópias são apagadas e o CI do PR recebe "sem decisão".')) return;
    setBusy(true);
    try {
      await api.abortGate(g.id);
    } catch (e) {
      setError((e as Error).message);
    }
    setBusy(false);
  };
  return (
    <section>
      <div className="crumbs">
        <nav aria-label="Trilha">
          <a href="#/gates">Gates</a>
          <span aria-hidden="true">/</span>
          <span className="current">
            {g.repo}
            {g.pr ? `#${g.pr}` : ''}
          </span>
          <span className="mono">#{g.id.slice(0, 8)}</span>
        </nav>
      </div>
      <div className="card">
        <div className="card-head">
          <h2>
            {g.repo}
            {g.pr ? ` · PR #${g.pr}` : ''}
          </h2>
          {g.status !== 'done' && <StatusBadge g={g} />}
        </div>
        {g.status === 'done' && g.decision && (
          <p style={{ fontSize: 20, margin: '12px 0' }}>
            <span className={`grade-chip ${decisionChip[g.decision]}`}>{decisionLabel[g.decision]}</span>
          </p>
        )}
        {g.summary && g.status !== 'done' && <p>{g.summary}</p>}
        {g.error && <p className="error">{g.error}</p>}
        {error && <p className="error">Erro: {error}</p>}
        <ul className="small">
          <li>
            Base (referência): <code>{short(g.base)}</code>
            {g.imageA && (
              <>
                {' · '}
                <code>{g.imageA}</code>
              </>
            )}
            {g.buildA?.url && (
              <>
                {' · '}
                <a href={g.buildA.url} target="_blank" rel="noreferrer">
                  build
                </a>
              </>
            )}
          </li>
          <li>
            Candidata: <code>{short(g.head)}</code>
            {g.imageB && (
              <>
                {' · '}
                <code>{g.imageB}</code>
              </>
            )}
            {g.buildB?.url && (
              <>
                {' · '}
                <a href={g.buildB.url} target="_blank" rel="noreferrer">
                  build
                </a>
              </>
            )}
          </li>
          <li>Inconclusivo {g.inconclusive === 'pass' ? 'aprova' : 'barra'}</li>
          <li>
            Pedido por {g.requestedBy || 'usuário local'} em {when(g.createdAt)}
            {g.runUrl && (
              <>
                {' · '}
                <a href={g.runUrl} target="_blank" rel="noreferrer">
                  job do CI
                </a>
              </>
            )}
            {prURL(g) && (
              <>
                {' · '}
                <a href={prURL(g)} target="_blank" rel="noreferrer">
                  PR
                </a>
                {g.commented ? ' (resultado comentado)' : ''}
              </>
            )}
            {' · '}duração {duration(g)}
          </li>
        </ul>
        {g.status !== 'done' && (
          <button className="danger" disabled={busy} onClick={abort}>
            Abortar
          </button>
        )}
      </div>
      {g.results.map((r) => (
        <ScenarioCard key={r.scenarioId} r={r} />
      ))}
    </section>
  );
}

function ScenarioCard({ r }: { r: GateScenario }) {
  const p = r.primary;
  return (
    <div className="card">
      <div className="card-head">
        <h2>{r.name}</h2>
        {r.decision ? (
          <span className={`badge ${decisionClass[r.decision]}`}>{decisionLabel[r.decision]}</span>
        ) : (
          <span className={`badge ${r.stage && r.stage !== 'skipped' ? 'running' : ''}`}>{r.stage ? stageLabel[r.stage] : 'Na fila'}</span>
        )}
      </div>
      {p && p.nA > 0 && p.nB > 0 && (
        <p>
          {metricLabel[r.metric]}: base {n(p.medianA)}, candidata {n(p.medianB)} ({p.diffPct > 0 ? '+' : ''}
          {n(p.diffPct)}%, intervalo de 95% de {n(p.loPct)}% a {n(p.hiPct)}%){r.outcome ? ` · ${outcomeLabel[r.outcome]}` : ''}
        </p>
      )}
      {p && (p.nA === 0 || p.nB === 0) && (
        <p>
          {metricLabel[r.metric]}: base {p.nA > 0 ? n(p.medianA) : 'sem execução válida'}, candidata{' '}
          {p.nB > 0 ? n(p.medianB) : 'sem execução válida'}
          {r.outcome ? ` · ${outcomeLabel[r.outcome]}` : ''}
        </p>
      )}
      {r.reasons.length > 0 && (
        <ul>
          {r.reasons.map((why, i) => (
            <li key={i}>{why}</li>
          ))}
        </ul>
      )}
      {r.preexisting && r.preexisting.length > 0 && (
        <p className="notice">
          Já reprovavam na base (não barram): {r.preexisting.map((c) => `${c.name} (${c.runsA - c.passA}/${c.runsA} na base, ${c.runsB - c.passB}/${c.runsB} na candidata)`).join('; ')}
        </p>
      )}
      {r.note && <p className="muted">{r.note}</p>}
      <p className="muted small">
        {r.experimentId && (
          <>
            <a href={`#/experimentos/${r.experimentId}`}>Experimento A/B</a>
            {' · '}
          </>
        )}
        {r.stage === 'done' || r.stage === 'failed' ? (r.cleanedUp ? 'cópias apagadas do cluster' : 'atenção: as cópias não foram apagadas') : ''}
      </p>
    </div>
  );
}
