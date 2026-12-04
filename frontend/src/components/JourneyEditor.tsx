import { useRef, useState } from 'react';
import { api, Assertion, AssertOp, AssertSource, Extract, Journey, PostmanImport, Step, VarDef } from '../api';

// Editor de jornadas: cada jornada é uma "receita" que um usuário virtual segue, passo a passo.
// Em cada passo: o que enviar (com coringas), o que guardar da resposta e o que conferir.

const methods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];

export const sourceLabel: Record<AssertSource, string> = {
  status: 'Status HTTP',
  json: 'Campo do JSON',
  body: 'Corpo (texto)',
  header: 'Cabeçalho',
};

export const opLabel: Record<AssertOp, string> = {
  equals: 'igual a',
  contains: 'contém',
  matches: 'casa a expressão',
  not_empty: 'não está vazio',
  empty: 'está vazio',
  exists: 'existe',
};

const noValue: AssertOp[] = ['not_empty', 'empty', 'exists'];

// Coringas para o menu "inserir": geradores e filtros (iguais aos do backend).
const generators: { token: string; help: string }[] = [
  { token: '{{$celular}}', help: 'celular novo (+55119XXXXXXXX)' },
  { token: '{{$cpf}}', help: 'CPF válido' },
  { token: '{{$cnpj}}', help: 'CNPJ válido' },
  { token: '{{$email}}', help: 'e-mail único' },
  { token: '{{$uuid}}', help: 'UUID' },
  { token: '{{$sufixo}}', help: 'texto curto e único' },
  { token: '{{$digits:8}}', help: '8 dígitos aleatórios' },
  { token: '{{$randomInt}}', help: 'número aleatório' },
  { token: '{{$timestamp}}', help: 'data e hora em ms' },
  { token: '{{$vu}}', help: 'número do usuário virtual' },
];

export function newStep(): Step {
  return { name: 'Novo passo', method: 'GET', path: '/', asserts: [{ name: 'sucesso', source: 'status', op: 'equals', value: '2xx' }] };
}

export function newJourney(n: number): Journey {
  return { name: `Jornada ${n}`, weight: 1, steps: [newStep()] };
}

function stepSummary(s: Step): string {
  const parts: string[] = [];
  const a = s.asserts?.length ?? 0;
  if (a) parts.push(`${a} conferência${a === 1 ? '' : 's'}`);
  if (s.extract?.length) parts.push('guarda ' + s.extract.map((e) => e.name).join(', '));
  if (s.set?.length) parts.push('define ' + s.set.map((v) => v.name).join(', '));
  if (s.once) parts.push('só na 1ª iteração');
  return parts.join(' · ');
}

export default function JourneyEditor({ journeys, onChange }: { journeys: Journey[]; onChange: (js: Journey[]) => void }) {
  const [open, setOpen] = useState<number | null>(journeys.length === 1 ? 0 : null);
  const [imported, setImported] = useState<PostmanImport | null>(null);
  const [importErr, setImportErr] = useState('');
  const [importing, setImporting] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const total = journeys.reduce((acc, j) => acc + Math.max(1, j.weight), 0);

  const setJourney = (i: number, patch: Partial<Journey>) => onChange(journeys.map((j, k) => (k === i ? { ...j, ...patch } : j)));

  const doImport = async (f: File) => {
    setImportErr('');
    setImporting(true);
    try {
      const text = await f.text();
      let parsed: unknown;
      try {
        parsed = JSON.parse(text);
      } catch {
        throw new Error('o arquivo não é um JSON válido');
      }
      const res = await api.importPostman(parsed);
      if (journeys.length > 0 && !window.confirm(`Substituir as ${journeys.length} jornada(s) atuais pelas ${res.journeys.length} importadas?`)) return;
      onChange(res.journeys);
      setImported(res);
      setOpen(null);
    } catch (e) {
      setImportErr(String((e as Error).message ?? e));
    } finally {
      setImporting(false);
      if (file.current) file.current.value = '';
    }
  };

  return (
    <div className="journeys">
      <p className="muted small">
        Cada jornada é uma receita que o usuário virtual segue, passo a passo. A cada iteração, ele sorteia uma jornada pelo peso e executa os passos em
        ordem, com dados próprios. Um passo pode usar o que outro guardou da resposta (ex.: o <code>id</code> criado). Uma conferência que falha conta como
        erro, mesmo com status 200.
      </p>
      <div className="actions" style={{ marginBottom: 12 }}>
        <button type="button" disabled={importing} onClick={() => file.current?.click()}>
          {importing ? 'Importando…' : 'Importar collection do Postman'}
        </button>
        <input
          ref={file}
          type="file"
          accept=".json,application/json"
          style={{ display: 'none' }}
          onChange={(e) => e.target.files?.[0] && doImport(e.target.files[0])}
        />
        <button type="button" className="link" onClick={() => onChange([...journeys, newJourney(journeys.length + 1)])}>
          Adicionar jornada
        </button>
      </div>
      {importErr && <p className="error small">Não deu para importar: {importErr}</p>}
      {imported && (
        <div className="notice small" style={{ marginBottom: 12 }}>
          <strong>
            “{imported.name}” importada: {imported.stats.requests} requisições em {imported.stats.journeys} jornadas, {imported.stats.assertions} conferências,{' '}
            {imported.stats.extracts} valores guardados da resposta.
          </strong>{' '}
          Os passos de que uma jornada depende (ex.: o cadastro que cria o id usado na consulta) entram no começo dela.
          {imported.warnings.length > 0 && (
            <>
              <div style={{ marginTop: 6 }}>Não deu para traduzir ({imported.warnings.length}), ajuste no editor se precisar:</div>
              <ul className="warnings">
                {imported.warnings.map((w, i) => (
                  <li key={i}>{w}</li>
                ))}
              </ul>
            </>
          )}
          <button type="button" className="link" onClick={() => setImported(null)}>
            Fechar
          </button>
        </div>
      )}
      {journeys.map((j, i) => (
        <div key={i} className={`journey${open === i ? ' open' : ''}`}>
          <div className="journey-head">
            <button type="button" className="link journey-toggle" onClick={() => setOpen(open === i ? null : i)} aria-expanded={open === i}>
              {open === i ? '▾' : '▸'}
            </button>
            <input className="journey-name" value={j.name} onChange={(e) => setJourney(i, { name: e.target.value })} aria-label="Nome da jornada" />
            <label className="inline" title="Proporção das iterações que executam esta jornada">
              Peso
              <input
                type="number"
                min={1}
                className="narrow"
                value={j.weight}
                onChange={(e) => setJourney(i, { weight: Math.max(1, Number(e.target.value)) })}
              />
            </label>
            <span className="muted small tnum">
              {Math.round((Math.max(1, j.weight) / total) * 100)}% · {j.steps.length} passo{j.steps.length === 1 ? '' : 's'}
            </span>
            <button type="button" className="link" onClick={() => onChange([...journeys.slice(0, i + 1), { ...structuredClone(j), name: j.name + ' (cópia)' }, ...journeys.slice(i + 1)])}>
              Duplicar
            </button>
            <button type="button" className="link danger" onClick={() => onChange(journeys.filter((_, k) => k !== i))}>
              Remover
            </button>
          </div>
          {open === i && <StepList steps={j.steps} onChange={(steps) => setJourney(i, { steps })} />}
        </div>
      ))}
      {journeys.length > 0 && (
        <details className="small muted" style={{ marginTop: 8 }}>
          <summary>Coringas que dá para usar no caminho, corpo, cabeçalhos e conferências</summary>
          <ul className="wildcards">
            <li>
              <code>{'{{nome}}'}</code>: uma variável definida antes (em “antes de enviar” ou “guardar da resposta”).
            </li>
            {generators.map((g) => (
              <li key={g.token}>
                <code>{g.token}</code>: {g.help}, novo a cada uso.
              </li>
            ))}
            <li>
              <code>{'{{nome|mascara}}'}</code>: formata CPF, CNPJ ou celular com pontuação. Também: <code>|maiusculo</code>, <code>|minusculo</code>,{' '}
              <code>|url</code>.
            </li>
          </ul>
        </details>
      )}
    </div>
  );
}

function StepList({ steps, onChange }: { steps: Step[]; onChange: (s: Step[]) => void }) {
  const [open, setOpen] = useState<number | null>(null);
  const setStep = (i: number, patch: Partial<Step>) => onChange(steps.map((s, k) => (k === i ? { ...s, ...patch } : s)));
  const move = (i: number, d: number) => {
    const k = i + d;
    if (k < 0 || k >= steps.length) return;
    const next = [...steps];
    [next[i], next[k]] = [next[k], next[i]];
    onChange(next);
    setOpen(open === i ? k : open);
  };
  return (
    <ol className="steps">
      {steps.map((s, i) => (
        <li key={i} className={open === i ? 'open' : ''}>
          <div className="step-head" onClick={() => setOpen(open === i ? null : i)}>
            <span className="step-method mono">{s.method}</span>
            <span className="mono step-path">{s.path}</span>
            <span className="step-name">{s.name}</span>
            <span className="muted small">{stepSummary(s)}</span>
            <span className="step-tools" onClick={(e) => e.stopPropagation()}>
              <button type="button" className="link" disabled={i === 0} onClick={() => move(i, -1)} title="Subir">
                ↑
              </button>
              <button type="button" className="link" disabled={i === steps.length - 1} onClick={() => move(i, 1)} title="Descer">
                ↓
              </button>
              <button type="button" className="link danger" disabled={steps.length === 1} onClick={() => onChange(steps.filter((_, k) => k !== i))}>
                Remover
              </button>
            </span>
          </div>
          {open === i && <StepForm step={s} onChange={(p) => setStep(i, p)} />}
        </li>
      ))}
      <li className="step-add">
        <button type="button" className="link" onClick={() => { onChange([...steps, newStep()]); setOpen(steps.length); }}>
          Adicionar passo
        </button>
      </li>
    </ol>
  );
}

function StepForm({ step, onChange }: { step: Step; onChange: (p: Partial<Step>) => void }) {
  const set = step.set ?? [];
  const extract = step.extract ?? [];
  const asserts = step.asserts ?? [];
  const headers = Object.entries(step.headers ?? {});
  const setHeaders = (list: [string, string][]) => onChange({ headers: list.length ? Object.fromEntries(list) : undefined });
  return (
    <div className="step-form">
      <div className="row">
        <label className="grow">
          Nome do passo
          <input value={step.name} onChange={(e) => onChange({ name: e.target.value })} />
        </label>
        <label className="check" title="Para login: roda só na primeira iteração de cada usuário virtual, e o que ele guarda vale para as seguintes">
          <input type="checkbox" checked={!!step.once} onChange={(e) => onChange({ once: e.target.checked || undefined })} />
          Só na primeira iteração (ex.: login)
        </label>
      </div>

      <h4>1. Antes de enviar, defina</h4>
      <Pairs
        rows={set.map((v) => [v.name, v.value])}
        left="variável"
        right="valor (ex.: {{$celular}})"
        sep="="
        onChange={(rows) => onChange({ set: rows.length ? rows.map(([name, value]): VarDef => ({ name, value })) : undefined })}
      />

      <h4>2. O que enviar</h4>
      <div className="row" style={{ marginTop: 0 }}>
        <label>
          Método
          <select value={step.method} onChange={(e) => onChange({ method: e.target.value })}>
            {methods.map((m) => (
              <option key={m}>{m}</option>
            ))}
          </select>
        </label>
        <label className="grow">
          Caminho (com a query)
          <input className="mono" value={step.path} onChange={(e) => onChange({ path: e.target.value })} placeholder="/api/v1/itens/{{id}}" />
        </label>
      </div>
      {step.method !== 'GET' && (
        <label style={{ marginTop: 8 }}>
          Corpo
          <textarea
            className="mono"
            rows={Math.min(12, Math.max(3, (step.body ?? '').split('\n').length))}
            value={step.body ?? ''}
            onChange={(e) => onChange({ body: e.target.value || undefined })}
            placeholder={'{"nome": "{{$email}}"}'}
          />
        </label>
      )}
      <div className="muted small" style={{ marginTop: 8 }}>
        Cabeçalhos
      </div>
      <Pairs rows={headers} left="nome" right="valor" sep=":" onChange={setHeaders} />

      <h4>3. Guardar da resposta</h4>
      <ExtractRows rows={extract} onChange={(rows) => onChange({ extract: rows.length ? rows : undefined })} />

      <h4>4. Conferir</h4>
      <AssertRows rows={asserts} onChange={(rows) => onChange({ asserts: rows.length ? rows : undefined })} />
      {!asserts.some((a) => a.source === 'status') && (
        <p className="muted small">Sem conferência de status, vale o padrão: 2xx e 3xx são sucesso, o resto é erro.</p>
      )}
    </div>
  );
}

function Pairs({ rows, left, right, sep, onChange }: { rows: [string, string][]; left: string; right: string; sep: string; onChange: (r: [string, string][]) => void }) {
  const setRow = (i: number, k: 0 | 1, v: string) => onChange(rows.map((r, j) => (j === i ? ((k === 0 ? [v, r[1]] : [r[0], v]) as [string, string]) : r)));
  return (
    <div className="pairs">
      {rows.map((r, i) => (
        <div key={i} className="pair">
          <input className="mono" value={r[0]} placeholder={left} onChange={(e) => setRow(i, 0, e.target.value)} />
          <span className="muted">{sep}</span>
          <input className="mono grow" value={r[1]} placeholder={right} onChange={(e) => setRow(i, 1, e.target.value)} />
          <button type="button" className="link danger" onClick={() => onChange(rows.filter((_, j) => j !== i))}>
            ×
          </button>
        </div>
      ))}
      <button type="button" className="link" onClick={() => onChange([...rows, ['', '']])}>
        Adicionar
      </button>
    </div>
  );
}

function ExtractRows({ rows, onChange }: { rows: Extract[]; onChange: (r: Extract[]) => void }) {
  const setRow = (i: number, p: Partial<Extract>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...p } : r)));
  return (
    <div className="pairs">
      {rows.map((r, i) => (
        <div key={i} className="pair">
          <span className="muted small">guardar</span>
          <input className="mono" value={r.name} placeholder="variável" onChange={(e) => setRow(i, { name: e.target.value })} />
          <span className="muted small">de</span>
          <select value={r.from} onChange={(e) => setRow(i, { from: e.target.value as Extract['from'] })}>
            <option value="json">campo do JSON</option>
            <option value="header">cabeçalho</option>
          </select>
          <input className="mono grow" value={r.path} placeholder={r.from === 'json' ? 'id ou dados.itens[0].id' : 'Location'} onChange={(e) => setRow(i, { path: e.target.value })} />
          <button type="button" className="link danger" onClick={() => onChange(rows.filter((_, j) => j !== i))}>
            ×
          </button>
        </div>
      ))}
      <button type="button" className="link" onClick={() => onChange([...rows, { name: '', from: 'json', path: '' }])}>
        Adicionar
      </button>
      {rows.length > 0 && <p className="muted small">Se o valor não vier na resposta, a jornada para aqui e isso conta como conferência reprovada.</p>}
    </div>
  );
}

function AssertRows({ rows, onChange }: { rows: Assertion[]; onChange: (r: Assertion[]) => void }) {
  const setRow = (i: number, p: Partial<Assertion>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...p } : r)));
  return (
    <div className="pairs">
      {rows.map((a, i) => (
        <div key={i} className="pair assert">
          <input className="assert-name" value={a.name} placeholder="nome" onChange={(e) => setRow(i, { name: e.target.value })} />
          <select
            value={a.source}
            onChange={(e) => {
              const source = e.target.value as AssertSource;
              setRow(i, source === 'status' ? { source, op: 'equals', path: undefined } : { source });
            }}
          >
            {(Object.keys(sourceLabel) as AssertSource[]).map((s) => (
              <option key={s} value={s}>
                {sourceLabel[s]}
              </option>
            ))}
          </select>
          {(a.source === 'json' || a.source === 'header') && (
            <input
              className="mono"
              value={a.path ?? ''}
              placeholder={a.source === 'json' ? 'campo (ex.: id, [*].tipo)' : 'Content-Type'}
              onChange={(e) => setRow(i, { path: e.target.value })}
            />
          )}
          <select value={a.op} disabled={a.source === 'status'} onChange={(e) => setRow(i, { op: e.target.value as AssertOp })}>
            {(Object.keys(opLabel) as AssertOp[]).map((o) => (
              <option key={o} value={o}>
                {opLabel[o]}
              </option>
            ))}
          </select>
          {!noValue.includes(a.op) && (
            <input
              className="mono grow"
              value={a.value ?? ''}
              placeholder={a.source === 'status' ? '200, 200,201 ou 2xx' : a.op === 'matches' ? '^\\d{4}-' : 'valor ou {{variável}}'}
              onChange={(e) => setRow(i, { value: e.target.value })}
            />
          )}
          <button type="button" className="link danger" onClick={() => onChange(rows.filter((_, j) => j !== i))}>
            ×
          </button>
        </div>
      ))}
      <button type="button" className="link" onClick={() => onChange([...rows, { name: '', source: 'json', path: '', op: 'equals', value: '' }])}>
        Adicionar
      </button>
    </div>
  );
}
