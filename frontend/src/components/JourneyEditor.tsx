import { useRef, useState } from 'react';
import { api, Assertion, AssertOp, AssertSource, Auth, Credential, Extract, Journey, PostmanImport, Step, VarDef } from '../api';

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
  not_equals: 'diferente de',
  contains: 'contém',
  matches: 'casa a expressão',
  not_empty: 'não está vazio',
  empty: 'está vazio',
  exists: 'existe',
  count_max: 'tem no máximo (itens)',
  unique: 'sem repetidos',
};

const noValue: AssertOp[] = ['not_empty', 'empty', 'exists', 'unique'];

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
  if (s.noAuth) parts.push('sem login');
  if (s.user) parts.push(`como ${s.user}`);
  return parts.join(' · ');
}

// users são os usuários do login dos usuários virtuais (para o "entrar como"); onAuth recebe o
// login detectado na collection importada.
export default function JourneyEditor({
  journeys,
  onChange,
  users,
  onAuth,
}: {
  journeys: Journey[];
  onChange: (js: Journey[]) => void;
  users?: string[];
  onAuth?: (a: Auth) => void;
}) {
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
      if (res.auth) onAuth?.(res.auth);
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
          {imported.auth && (
            <>
              {' '}
              O login da collection virou o <strong>login dos usuários virtuais</strong> ({imported.auth.users.length} usuário
              {imported.auth.users.length === 1 ? '' : 's'}); confira a lista de usuários logo abaixo.
            </>
          )}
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
          {open === i && <StepList steps={j.steps} users={users} onChange={(steps) => setJourney(i, { steps })} />}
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

// invariant adapta o editor aos passos de invariante: sem "só na primeira iteração", e o
// usuário padrão é o primeiro do login (não há usuário virtual). minSteps: mínimo de passos.
export type StepListProps = { steps: Step[]; users?: string[]; onChange: (s: Step[]) => void; invariant?: boolean; minSteps?: number };

export function StepList({ steps, users, onChange, invariant, minSteps = 1 }: StepListProps) {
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
              <button type="button" className="link danger" disabled={steps.length <= minSteps} onClick={() => onChange(steps.filter((_, k) => k !== i))}>
                Remover
              </button>
            </span>
          </div>
          {open === i && <StepForm step={s} users={users} invariant={invariant} onChange={(p) => setStep(i, p)} />}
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

// users: usuários do login (undefined = cenário sem login). login: o formulário é o da requisição
// de login, sem as opções que só fazem sentido nos passos.
function StepForm({ step, users, login, invariant, onChange }: { step: Step; users?: string[]; login?: boolean; invariant?: boolean; onChange: (p: Partial<Step>) => void }) {
  const set = step.set ?? [];
  const extract = step.extract ?? [];
  const asserts = step.asserts ?? [];
  const headers = Object.entries(step.headers ?? {});
  const setHeaders = (list: [string, string][]) => onChange({ headers: list.length ? Object.fromEntries(list) : undefined });
  return (
    <div className="step-form">
      {!login && (
        <div className="row">
          <label className="grow">
            Nome do passo
            <input value={step.name} onChange={(e) => onChange({ name: e.target.value })} />
          </label>
          {!invariant && (
            <label className="check" title="Roda só na primeira iteração de cada usuário virtual, e o que ele guarda vale para as seguintes">
              <input type="checkbox" checked={!!step.once} onChange={(e) => onChange({ once: e.target.checked || undefined })} />
              Só na primeira iteração
            </label>
          )}
        </div>
      )}
      {!login && users && (
        <div className="row">
          <label className="check" title="Manda a requisição sem o cabeçalho do login (ex.: conferir que sem token a resposta é 401)">
            <input type="checkbox" checked={!!step.noAuth} onChange={(e) => onChange({ noAuth: e.target.checked || undefined, user: undefined })} />
            Sem login
          </label>
          <label title="Manda a requisição com o login de outro usuário da lista (ex.: conferir que um usuário não vê o recurso de outro)">
            Entrar como
            <select value={step.user ?? ''} disabled={!!step.noAuth} onChange={(e) => onChange({ user: e.target.value || undefined })}>
              <option value="">{invariant ? `${users[0] ?? ''} (padrão: primeiro usuário virtual)` : 'o próprio usuário virtual'}</option>
              {users.map((u) => (
                <option key={u} value={u}>
                  {u}
                </option>
              ))}
            </select>
          </label>
        </div>
      )}
      {!login && !users && (step.noAuth || step.user) && (
        <p className="error small">Este passo usa “sem login” ou “entrar como”, mas o cenário não tem login dos usuários virtuais.</p>
      )}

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
          <select value={a.op} onChange={(e) => setRow(i, { op: e.target.value as AssertOp })}>
            {(Object.keys(opLabel) as AssertOp[]).filter((o) => a.source !== 'status' || o === 'equals' || o === 'not_equals').map((o) => (
              <option key={o} value={o}>
                {opLabel[o]}
              </option>
            ))}
          </select>
          {!noValue.includes(a.op) && (
            <input
              className="mono grow"
              value={a.value ?? ''}
              placeholder={a.source === 'status' ? '200, 200,201 ou 2xx' : a.op === 'matches' ? '^\\d{4}-' : a.op === 'count_max' ? '5' : 'valor ou {{variável}}'}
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

// --- login dos usuários virtuais ---

export function newAuth(): Auth {
  return {
    users: [],
    login: {
      name: 'login',
      method: 'POST',
      path: '/login',
      body: '{"usuario": "{{usuario}}", "senha": "{{senha}}"}',
      headers: { 'Content-Type': 'application/json' },
      extract: [{ name: 'token', from: 'json', path: 'token' }],
      asserts: [{ name: 'login', source: 'status', op: 'equals', value: '200' }],
    },
    header: 'Authorization',
    value: 'Bearer {{token}}',
  };
}

// Uma credencial por linha: "usuario:senha" (a senha pode ter ":").
export function parseUsers(text: string, onlyAs = false): Credential[] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const i = l.indexOf(':');
      const c: Credential = i < 0 ? { username: l, password: '' } : { username: l.slice(0, i).trim(), password: l.slice(i + 1) };
      return onlyAs ? { ...c, onlyAs: true } : c;
    });
}

export function formatUsers(us: Credential[]): string {
  return us.map((u) => `${u.username}:${u.password}`).join('\n');
}

// Gera "carga0001:carga123" até "carga0500:carga123".
export function sequenceUsers(prefix: string, from: number, to: number, digits: number, password: string): Credential[] {
  const out: Credential[] = [];
  for (let n = from; n <= to && out.length < 2000; n++) out.push({ username: prefix + String(n).padStart(digits, '0'), password });
  return out;
}

export function AuthEditor({ auth, onChange }: { auth: Auth; onChange: (a: Auth) => void }) {
  // O texto fica local para a digitação não ser reformatada a cada tecla.
  const [text, setText] = useState(() => formatUsers(auth.users.filter((u) => !u.onlyAs)));
  const [asText, setAsText] = useState(() => formatUsers(auth.users.filter((u) => u.onlyAs)));
  const [seq, setSeq] = useState({ prefix: 'carga', from: 1, to: 500, digits: 4, password: '' });
  const [showLogin, setShowLogin] = useState(false);
  const setUsers = (t: string, as: string) => {
    setText(t);
    setAsText(as);
    onChange({ ...auth, users: [...parseUsers(t), ...parseUsers(as, true)] });
  };
  const pool = auth.users.filter((u) => !u.onlyAs);
  const n = pool.length;
  const noPassword = pool.filter((u) => !u.password).length;
  const guarded = (auth.login.extract ?? []).map((e) => e.name).filter(Boolean);
  return (
    <div className="auth-editor">
      <p className="muted small">
        Cada usuário virtual entra com um usuário da lista (o 1º usa o 1º, o 2º usa o 2º, e assim por diante; se houver mais usuários virtuais que
        usuários, a lista recomeça). O login roda uma vez por usuário virtual e de novo se uma resposta vier 401. Use um usuário por usuário virtual para
        os dados de um não interferirem nos do outro.
      </p>
      <label>
        <span>
          Usuários dos usuários virtuais, um por linha, no formato <code>usuario:senha</code>
        </span>
        <textarea className="mono" rows={Math.min(8, Math.max(3, n))} value={text} onChange={(e) => setUsers(e.target.value, asText)} placeholder={'carga0001:carga123\ncarga0002:carga123'} />
      </label>
      <div className="muted small tnum">
        {n} usuário{n === 1 ? '' : 's'}
        {noPassword > 0 && ` · ${noPassword} sem senha`}
      </div>
      <label className="small" style={{ marginTop: 8 }} title="Para alvo com estado que se esgota (ex.: limite de chaves por conta): cada execução começa com contas novas">
        <span>Usuários por execução (0 = todos)</span>
        <input
          type="number"
          className="narrow"
          min={0}
          max={n}
          value={auth.usersPerRun ?? 0}
          onChange={(e) => onChange({ ...auth, usersPerRun: Math.max(0, Number(e.target.value) || 0) })}
        />
      </label>
      {(auth.usersPerRun ?? 0) > 0 && (
        <p className="muted small">
          Cada execução usa {auth.usersPerRun} usuário(s) da lista, a partir de onde a execução anterior parou (os usuários virtuais se repartem entre eles), e dá
          a volta depois de {Math.floor(n / (auth.usersPerRun ?? 1))} execução(ões).
        </p>
      )}
      <details className="small" style={{ marginTop: 6 }}>
        <summary>Gerar uma sequência (ex.: carga0001 a carga0500)</summary>
        <div className="row">
          <label>
            Prefixo
            <input className="mono" value={seq.prefix} onChange={(e) => setSeq({ ...seq, prefix: e.target.value })} />
          </label>
          <label>
            De
            <input type="number" className="narrow" min={0} value={seq.from} onChange={(e) => setSeq({ ...seq, from: Number(e.target.value) })} />
          </label>
          <label>
            Até
            <input type="number" className="narrow" min={0} value={seq.to} onChange={(e) => setSeq({ ...seq, to: Number(e.target.value) })} />
          </label>
          <label title="Quantos dígitos, com zeros à esquerda">
            Dígitos
            <input type="number" className="narrow" min={1} max={10} value={seq.digits} onChange={(e) => setSeq({ ...seq, digits: Number(e.target.value) })} />
          </label>
          <label>
            Senha
            <input className="mono" value={seq.password} onChange={(e) => setSeq({ ...seq, password: e.target.value })} />
          </label>
          <button
            type="button"
            disabled={!seq.prefix || seq.to < seq.from}
            onClick={() => setUsers([text.trim(), formatUsers(sequenceUsers(seq.prefix, seq.from, seq.to, seq.digits, seq.password))].filter(Boolean).join('\n'), asText)}
          >
            Acrescentar à lista
          </button>
        </div>
      </details>

      <label style={{ marginTop: 12 }} title="Não viram usuário virtual: servem para os passos com “entrar como” (ex.: conferir que um usuário não vê a chave de outro)">
        Usuários só para “entrar como”, um por linha (opcional)
        <textarea
          className="mono"
          rows={Math.min(4, Math.max(2, auth.users.length - n))}
          value={asText}
          onChange={(e) => setUsers(text, e.target.value)}
          placeholder="joao:joao123"
        />
      </label>

      <div className="row">
        <label>
          Cabeçalho mandado em cada requisição
          <input className="mono" value={auth.header} onChange={(e) => onChange({ ...auth, header: e.target.value })} placeholder="Authorization" />
        </label>
        <label className="grow">
          Valor
          <input className="mono" value={auth.value} onChange={(e) => onChange({ ...auth, value: e.target.value })} placeholder="Bearer {{token}}" />
        </label>
      </div>

      <div className="step-head" style={{ marginTop: 12 }} onClick={() => setShowLogin(!showLogin)}>
        <span className="step-method mono">{auth.login.method}</span>
        <span className="mono step-path">{auth.login.path}</span>
        <span className="step-name">Requisição de login</span>
        <span className="muted small">{guarded.length ? 'guarda ' + guarded.join(', ') + ' para todos os passos' : 'não guarda nada da resposta'}</span>
      </div>
      {showLogin && (
        <>
          <p className="muted small">
            No login, <code>{'{{usuario}}'}</code> e <code>{'{{senha}}'}</code> são os do usuário virtual. O que ele guarda da resposta (ex.:{' '}
            <code>{'{{token}}'}</code>, <code>{'{{conta}}'}</code>) vale em todos os passos das jornadas.
          </p>
          <StepForm step={auth.login} login onChange={(p) => onChange({ ...auth, login: { ...auth.login, ...p } })} />
        </>
      )}
    </div>
  );
}
