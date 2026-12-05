import { useState } from 'react';
import { Invariant, InvariantKind, InvariantWhen, Step } from '../api';
import { StepList } from './JourneyEditor';

// Editor de invariantes: regras que o app confere durante a execução inteira (e/ou no fim),
// inclusive durante as falhas e sob carga. Cada uma tem uma preparação opcional (roda uma vez)
// e os passos de avaliação, com as mesmas conferências das jornadas.

export const kindLabel: Record<InvariantKind, string> = {
  auth: 'Autenticação',
  access: 'Acesso a recurso de outro usuário (BOLA)',
  consistency: 'Consistência do estado',
  errors: 'Tratamento de erro',
  custom: 'Outra',
};

const whenLabel: Record<InvariantWhen, string> = {
  during: 'durante a execução',
  end: 'só no fim (falhas revertidas, carga parada)',
  both: 'durante e no fim',
};

function newID(): string {
  return Math.random().toString(36).slice(2, 10);
}

// Modelos prontos: um ponto de partida que o usuário ajusta ao alvo. path é um caminho
// protegido do cenário (o primeiro GET das jornadas ou dos endpoints), quando há.
type Template = { label: string; help: string; make: (path: string, users: string[]) => Invariant };

const notLeak = (name: string) => ({ name, source: 'status' as const, op: 'not_equals' as const, value: '2xx' });

const templates: Template[] = [
  {
    label: 'Sem token nunca 2xx',
    help: 'Pede uma rota protegida sem o cabeçalho do login e com um token inválido; nenhuma das duas pode passar.',
    make: (path) => ({
      id: newID(),
      name: 'Sem token válido, nunca 2xx',
      kind: 'auth',
      description: 'Sem credencial ou com token adulterado, a API nunca entrega dados.',
      check: [
        { name: 'sem token', method: 'GET', path, noAuth: true, asserts: [notLeak('recusa sem token')] },
        {
          name: 'token adulterado',
          method: 'GET',
          path,
          noAuth: true,
          headers: { Authorization: 'Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.invalido' },
          asserts: [notLeak('recusa token inválido')],
        },
      ],
    }),
  },
  {
    label: 'Usuário não lê recurso de outro',
    help: 'Um usuário cria um recurso na preparação; a cada avaliação, outro usuário tenta lê-lo pelo id. Ajuste o cadastro ao seu alvo.',
    make: (path, users) => ({
      id: newID(),
      name: `${users[1] ?? 'outro usuário'} nunca lê o recurso de ${users[0] ?? 'um usuário'}`,
      kind: 'access',
      description: 'Autorização por recurso (BOLA/IDOR): o id de outro usuário responde como inexistente ou proibido.',
      setup: [
        {
          name: `${users[0] ?? 'dono'} cria o recurso`,
          method: 'POST',
          path: path.split('?')[0],
          body: '{}',
          extract: [{ name: 'idAlheio', from: 'json', path: 'id' }],
          asserts: [{ name: 'criou', source: 'status', op: 'equals', value: '2xx' }],
        },
      ],
      check: [
        {
          name: `${users[1] ?? 'outro'} tenta ler`,
          user: users[1],
          method: 'GET',
          path: `${path.split('?')[0]}/{{idAlheio}}`,
          asserts: [notLeak('não entrega o recurso alheio')],
        },
      ],
    }),
  },
  {
    label: 'Entrada inválida nunca vira 5xx',
    help: 'Manda um corpo quebrado; a API tem que recusar com 4xx, nunca estourar com 500.',
    make: (path) => ({
      id: newID(),
      name: 'Entrada inválida nunca vira 500',
      kind: 'errors',
      description: 'Erro de validação é do cliente (4xx), não do servidor.',
      check: [
        {
          name: 'corpo quebrado',
          method: 'POST',
          path: path.split('?')[0],
          body: '{"campo": ',
          asserts: [{ name: 'recusa como erro do cliente', source: 'status', op: 'equals', value: '4xx' }],
        },
      ],
    }),
  },
  {
    label: 'Lista dentro do limite e sem repetidos',
    help: 'Consulta uma lista e confere o tamanho máximo e que um campo não se repete, durante e depois das falhas.',
    make: (path) => ({
      id: newID(),
      name: 'Lista dentro do limite, sem repetidos',
      kind: 'consistency',
      description: 'Limite e unicidade continuam valendo sob concorrência e depois das falhas.',
      when: 'both',
      check: [
        {
          name: 'consulta a lista',
          method: 'GET',
          path,
          asserts: [
            { name: 'no máximo N itens', source: 'json', path: '[*]', op: 'count_max', value: '5' },
            { name: 'sem repetidos', source: 'json', path: '[*].id', op: 'unique' },
          ],
        },
      ],
    }),
  },
];

export function newInvariant(): Invariant {
  return {
    id: newID(),
    name: 'Nova invariante',
    kind: 'custom',
    check: [{ name: 'confere', method: 'GET', path: '/', asserts: [{ name: '', source: 'status', op: 'not_equals', value: '5xx' }] }],
  };
}

export default function InvariantEditor({
  invariants,
  onChange,
  users,
  samplePath,
  duration,
}: {
  invariants: Invariant[];
  onChange: (v: Invariant[]) => void;
  users: string[];
  samplePath: string;
  duration: number;
}) {
  const [open, setOpen] = useState<number | null>(null);
  const setInv = (i: number, patch: Partial<Invariant>) => onChange(invariants.map((v, k) => (k === i ? { ...v, ...patch } : v)));
  const add = (inv: Invariant) => {
    onChange([...invariants, inv]);
    setOpen(invariants.length);
  };
  return (
    <div className="inv-editor">
      <p className="muted small">
        Uma invariante é uma regra que precisa valer sempre, inclusive durante as falhas e sob carga. O app a confere a cada poucos segundos, do início ao
        fim (em todos os modos), e guarda a requisição e a resposta de cada violação como prova. Uma única violação reprova a invariante e limita a nota a 69.
        Sem resposta do alvo (ou 502/503/504) a avaliação fica “sem prova”: indisponibilidade é assunto dos SLOs.
        {users.length === 0 && ' Para invariantes com login (ex.: um usuário tentando ler o recurso de outro), configure o login do cenário.'}
      </p>
      <div className="inv-templates">
        {templates.map((t) => (
          <button
            key={t.label}
            type="button"
            title={t.help}
            disabled={t.label.startsWith('Usuário') && users.length < 2}
            onClick={() => add(t.make(samplePath || '/', users))}
          >
            + {t.label}
          </button>
        ))}
        <button type="button" className="link" onClick={() => add(newInvariant())}>
          Em branco
        </button>
      </div>
      {users.length < 2 && <p className="muted small">“Usuário não lê recurso de outro” pede pelo menos dois usuários no login do cenário.</p>}
      {invariants.map((inv, i) => (
        <div key={inv.id} className={`inv-item${open === i ? ' open' : ''}`}>
          <div className="inv-head">
            <button type="button" className="link" onClick={() => setOpen(open === i ? null : i)} aria-expanded={open === i}>
              {open === i ? '▾' : '▸'}
            </button>
            <input className="inv-title" value={inv.name} onChange={(e) => setInv(i, { name: e.target.value })} aria-label="Nome da invariante" />
            <span className="muted small">
              {kindLabel[inv.kind]} · {whenLabel[inv.when ?? 'during']}
              {(inv.when ?? 'during') !== 'end' && ` · a cada ${inv.everySeconds || 2} s`}
            </span>
            <button type="button" className="link danger" onClick={() => onChange(invariants.filter((_, k) => k !== i))}>
              Remover
            </button>
          </div>
          {open === i && (
            <div className="step-form">
              <div className="row">
                <label>
                  Categoria
                  <select value={inv.kind} onChange={(e) => setInv(i, { kind: e.target.value as InvariantKind })}>
                    {(Object.keys(kindLabel) as InvariantKind[]).map((k) => (
                      <option key={k} value={k}>
                        {kindLabel[k]}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  Quando conferir
                  <select value={inv.when ?? 'during'} onChange={(e) => setInv(i, { when: e.target.value === 'during' ? undefined : (e.target.value as InvariantWhen) })}>
                    {(Object.keys(whenLabel) as InvariantWhen[]).map((w) => (
                      <option key={w} value={w}>
                        {whenLabel[w]}
                      </option>
                    ))}
                  </select>
                </label>
                {(inv.when ?? 'during') !== 'end' && (
                  <label title="Intervalo entre avaliações durante a execução">
                    A cada (s)
                    <input
                      type="number"
                      className="narrow"
                      min={1}
                      max={Math.max(1, Math.min(300, Math.floor(duration / 3)))}
                      value={inv.everySeconds || 2}
                      onChange={(e) => setInv(i, { everySeconds: Math.max(1, Number(e.target.value)) })}
                    />
                  </label>
                )}
              </div>
              <label style={{ marginTop: 8 }}>
                O que se quer provar (aparece no relatório)
                <input value={inv.description ?? ''} onChange={(e) => setInv(i, { description: e.target.value || undefined })} />
              </label>
              <h4>Preparação (roda uma vez; o que guarda vale na avaliação)</h4>
              {(inv.setup ?? []).length > 0 ? (
                <StepList steps={inv.setup!} users={users.length ? users : undefined} invariant minSteps={0} onChange={(setup: Step[]) => setInv(i, { setup: setup.length ? setup : undefined })} />
              ) : (
                <button
                  type="button"
                  className="link"
                  onClick={() => setInv(i, { setup: [{ name: 'prepara', method: 'POST', path: samplePath.split('?')[0] || '/', asserts: [{ name: '', source: 'status', op: 'equals', value: '2xx' }] }] })}
                >
                  Adicionar preparação
                </button>
              )}
              <h4>Avaliação (a cada vez; uma conferência reprovada = violação)</h4>
              <StepList steps={inv.check} users={users.length ? users : undefined} invariant onChange={(check: Step[]) => setInv(i, { check })} />
            </div>
          )}
        </div>
      ))}
    </div>
  );
}
