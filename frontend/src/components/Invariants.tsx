import { useState } from 'react';
import { InvariantResult, InvariantSample, StepResult } from '../api';
import { faultMeta } from '../faults';
import Icon from './Icon';

// Resultado das invariantes de uma execução: uma linha por invariante, com a prova (requisição
// e resposta) das avaliações que não passaram.

const statusClass: Record<InvariantResult['status'], string> = { mantida: 'pass', violada: 'fail', inconclusiva: 'unknown' };

const n = (v: number, d = 1) => v.toLocaleString('pt-BR', { maximumFractionDigits: d });

function faultLabel(f?: string): string {
  if (!f) return '';
  return faultMeta[f as keyof typeof faultMeta]?.short ?? f;
}

export default function InvariantsPanel({ invariants }: { invariants: InvariantResult[] }) {
  const broken = invariants.filter((i) => i.status === 'violada').length;
  const unproven = invariants.filter((i) => i.status === 'inconclusiva').length;
  const chip = broken ? 'fragil' : unproven ? 'atencao' : 'resiliente';
  const chipText = broken
    ? `${broken} violada${broken === 1 ? '' : 's'}`
    : unproven
      ? `${unproven} sem prova suficiente`
      : 'todas mantidas';
  return (
    <div className="card table-card invariants">
      <div className="card-head" style={{ padding: '16px 20px 0' }}>
        <h2>Invariantes</h2>
        <span className={`grade-chip ${chip}`}>
          <Icon name={chip === 'resiliente' ? 'check' : 'alert'} size={13} />
          {chipText}
        </span>
      </div>
      <p className="small muted" style={{ padding: '0 20px' }}>
        Regras que valem sempre, inclusive durante as falhas e sob carga. Uma única resposta que contraria a regra a reprova e limita a nota a 69.
        Inconclusiva é falta de prova (o alvo não respondeu ou a preparação falhou), não aprovação.
      </p>
      <table>
        <thead>
          <tr>
            <th>Invariante</th>
            <th>Resultado</th>
            <th className="num">Avaliações</th>
            <th className="num">Violadas</th>
            <th className="num">Sem prova</th>
            <th>Onde</th>
          </tr>
        </thead>
        <tbody>
          {invariants.map((r) => (
            <InvariantRow key={r.id} r={r} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

function InvariantRow({ r }: { r: InvariantResult }) {
  const [open, setOpen] = useState(r.status === 'violada');
  const where = r.phases
    .filter((p) => p.violations > 0)
    .map((p) => `${p.phase} (${p.violations})`)
    .join(', ');
  return (
    <>
      <tr className={`inv-row ${statusClass[r.status]}`} onClick={() => r.samples.length > 0 && setOpen(!open)} style={{ cursor: r.samples.length ? 'pointer' : undefined }}>
        <td>
          <div className="inv-name">
            {r.samples.length > 0 && <span className="muted no-print">{open ? '▾' : '▸'} </span>}
            <b>{r.name}</b>
          </div>
          <div className="small muted">
            {r.kindLabel}
            {r.description ? ` · ${r.description}` : ''}
          </div>
        </td>
        <td>
          <span className={`inv-status ${statusClass[r.status]}`}>
            <Icon name={r.status === 'mantida' ? 'check' : r.status === 'violada' ? 'x' : 'alert'} size={13} /> {r.status}
          </span>
          {r.firstViolationAt !== undefined && <div className="small muted">primeira aos {n(r.firstViolationAt)} s</div>}
          {r.final && <div className="small muted">no fim: {r.final === 'held' ? 'mantida' : r.final === 'violated' ? 'violada' : 'sem prova'}</div>}
        </td>
        <td className="num tnum">{n(r.evaluations, 0)}</td>
        <td className={`num tnum ${r.violations ? 'bad' : ''}`}>{n(r.violations, 0)}</td>
        <td className="num tnum">{n(r.inconclusive, 0)}</td>
        <td className="small">{where || (r.evaluations ? r.phases.map((p) => p.phase).join(', ') : '—')}</td>
      </tr>
      {open && r.samples.length > 0 && (
        <tr className="inv-samples">
          <td colSpan={6}>
            {r.samples.map((s, i) => (
              <Sample key={i} s={s} />
            ))}
          </td>
        </tr>
      )}
    </>
  );
}

function Sample({ s }: { s: InvariantSample }) {
  const title =
    s.outcome === 'violated' ? 'Violação' : s.setup ? 'Preparação falhou (sem prova)' : 'Sem prova (o alvo não respondeu)';
  return (
    <div className={`inv-sample ${s.outcome}`}>
      <div className="small">
        <b>{title}</b> aos {n(s.t)} s · {s.phase}
        {s.fault ? ` (${faultLabel(s.fault)})` : ''}
      </div>
      <ol className="inv-steps">
        {s.steps.map((st, i) => (
          <StepLine key={i} st={st} />
        ))}
      </ol>
    </div>
  );
}

function StepLine({ st }: { st: StepResult }) {
  return (
    <li>
      <div className="mono small">
        <span className={`inv-step-outcome ${st.outcome}`}>{st.status || st.error || '—'}</span> {st.method} {st.path}
        <span className="muted">
          {' '}
          · {st.step}
          {st.user ? ` · como ${st.user}` : ' · sem login'} · {n(st.ms)} ms
        </span>
      </div>
      {st.failedAsserts && st.failedAsserts.length > 0 && <div className="small bad">reprovou: {st.failedAsserts.join('; ')}</div>}
      {st.error && st.status > 0 && <div className="small muted">{st.error}</div>}
      {st.body && <pre className="inv-body">{st.body}</pre>}
    </li>
  );
}
