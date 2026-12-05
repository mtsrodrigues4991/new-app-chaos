import { useEffect, useMemo, useState } from 'react';
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { api, Container, defaultSLO, DeploymentInfo, Endpoint, Fault, FaultType, Health, Mode, Platform, ProfileType, Scenario, SLO, openModel, profilePeak, profileStages, targetPlatform } from '../api';
import JourneyEditor, { AuthEditor, newAuth, newJourney } from '../components/JourneyEditor';
import InvariantEditor from '../components/InvariantEditor';
import CatalogPanel from '../components/CatalogPanel';
import Timeline, { freeSlot } from '../components/Timeline';
import { faultMeta, faultTypes, newFaultId } from '../faults';
import { go, query } from '../router';

export const profileLabel: Record<ProfileType, string> = {
  ramp: 'Rampa',
  plateau: 'Patamar',
  spike: 'Pico',
};

const profileHelp: Record<ProfileType, string> = {
  ramp: 'Sobe de 0 até o pico ao longo de toda a duração. Bom para achar o ponto de quebra.',
  plateau: 'Sobe em 10% do tempo, mantém a carga e desce nos 10% finais. Bom para ver estabilidade.',
  spike: 'Carga base (1/5 do pico) com um pico até o máximo no meio. Bom para ver recuperação.',
};

const methods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];

export const modeLabel: Record<Mode, string> = {
  load: 'Só carga',
  chaos: 'Só caos',
  both: 'Carga + caos',
};

const modeHelp: Record<Mode, string> = {
  load: 'Teste de carga com k6, sem falhas.',
  chaos: 'Injeta as falhas sem carga. Uma sonda chama um endpoint a cada 1 s para medir o impacto.',
  both: 'Carga do k6 com as falhas posicionadas sobre a curva de usuários.',
};

type Draft = Omit<Scenario, 'id'> & { id?: string };

const empty: Draft = {
  name: '',
  target: { container: '', baseUrl: '' },
  mode: 'load',
  endpoints: [{ method: 'GET', path: '/', weight: 1 }],
  profile: { type: 'plateau', vus: 20, durationSeconds: 60 },
  faults: [],
  probePath: '/health',
  slo: defaultSLO,
};

// Resumo de uma linha do cenário, para as listas.
export function scenarioSummary(s: Scenario): string {
  const mode = s.mode || 'load';
  const parts: string[] = [modeLabel[mode]];
  if (mode !== 'chaos') parts.push(`${profileLabel[s.profile.type]}, ${profilePeak(s.profile)}`);
  if (mode !== 'chaos' && s.journeys?.length) parts.push(`${s.journeys.length} jornada${s.journeys.length === 1 ? '' : 's'}`);
  if (mode !== 'chaos' && s.auth) parts.push(`login com ${s.auth.users.length} usuário${s.auth.users.length === 1 ? '' : 's'}`);
  const n = s.faults?.length ?? 0;
  if (mode !== 'load') parts.push(`${n} falha${n === 1 ? '' : 's'}`);
  parts.push(`${s.profile.durationSeconds} s`);
  return parts.join(' · ');
}

// Problemas que o backend também recusaria, mostrados antes de salvar.
function faultIssues(faults: Fault[], duration: number): string[] {
  const out: string[] = [];
  const sorted = [...faults].sort((a, b) => a.startSeconds - b.startSeconds);
  sorted.forEach((f, i) => {
    const name = `${faultMeta[f.type].label} em ${f.startSeconds}s`;
    if (f.startSeconds + f.durationSeconds > duration) out.push(`${name} termina depois do fim do teste (${duration}s).`);
    if (i > 0 && f.startSeconds < sorted[i - 1].startSeconds + sorted[i - 1].durationSeconds) out.push(`${name} se sobrepõe à falha anterior.`);
  });
  return out;
}

// URL que o k6 usa para chegar ao alvo pela rede do Docker: nome do serviço (ou container) + primeira porta.
function suggestedUrl(c: Container): string {
  const host = c.service || c.name;
  const port = c.ports[0];
  return `http://${host}${port ? `:${port}` : ''}`;
}

export default function ScenarioEditor({ id }: { id?: string }) {
  const [draft, setDraft] = useState<Draft>(empty);
  const [health, setHealth] = useState<Health | null>(null);
  const [containers, setContainers] = useState<Container[]>([]);
  const [deployments, setDeployments] = useState<DeploymentInfo[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [selected, setSelected] = useState<string | null>(null);
  const [addError, setAddError] = useState<string | null>(null);

  useEffect(() => {
    api
      .health()
      .then(async (h) => {
        setHealth(h);
        // Cenário novo no cluster: começa como Kubernetes.
        if (!id && h.kubernetes && !h.docker) setDraft((d) => ({ ...d, target: { platform: 'kubernetes', baseUrl: '' } }));
        if (h.docker) {
          const cs = await api.containers();
          setContainers(cs);
          const pre = query('container');
          if (!id && pre) {
            const c = cs.find((x) => x.name === pre);
            if (c) setDraft((d) => ({ ...d, name: d.name || `Carga em ${c.service || c.name}`, target: { container: c.name, baseUrl: suggestedUrl(c) } }));
          }
        }
        if (h.kubernetes) {
          const ds = await api.deployments();
          setDeployments(ds);
          const pre = query('deployment');
          if (!id && pre) {
            const d = ds.find((x) => `${x.namespace}/${x.name}` === pre);
            if (d)
              setDraft((dr) => ({
                ...dr,
                name: dr.name || `Carga em ${d.name}`,
                target: { platform: 'kubernetes', namespace: d.namespace, deployment: d.name, baseUrl: d.urls[0] ?? '' },
              }));
          }
        }
      })
      .catch((e: Error) => setError(e.message));
    if (id) {
      api
        .scenario(id)
        .then((sc) => setDraft({ ...sc, mode: sc.mode || 'load', faults: sc.faults ?? [], probePath: sc.probePath ?? '/health', slo: sc.slo ?? defaultSLO, endpoints: sc.endpoints ?? empty.endpoints }))
        .catch((e: Error) => setError(e.message));
    }
  }, [id]);

  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  // Troca a cada login novo (importado ou ligado), para o editor reler a lista de usuários.
  const [authKey, setAuthKey] = useState(0);
  const useJourneys = draft.journeys !== undefined;
  const setEndpoint = (i: number, patch: Partial<Endpoint>) =>
    set({ endpoints: draft.endpoints.map((e, j) => (j === i ? { ...e, ...patch } : e)) });

  const pickContainer = (name: string) => {
    const c = containers.find((x) => x.name === name);
    set({ target: { container: name, baseUrl: c ? suggestedUrl(c) : draft.target.baseUrl } });
  };

  const pickDeployment = (key: string) => {
    const d = deployments.find((x) => `${x.namespace}/${x.name}` === key);
    const [namespace, deployment] = key.split('/');
    set({ target: { platform: 'kubernetes', namespace, deployment, baseUrl: d?.urls[0] ?? draft.target.baseUrl } });
  };

  const platform: Platform = targetPlatform(draft.target);
  const k8s = platform === 'kubernetes';
  const setPlatform = (p: Platform) => {
    if (p === platform) return;
    set({ target: p === 'kubernetes' ? { platform: p, baseUrl: '' } : { container: '', baseUrl: '' } });
  };
  const depKey = draft.target.namespace && draft.target.deployment ? `${draft.target.namespace}/${draft.target.deployment}` : '';
  const urlOptions = k8s ? deployments.find((d) => `${d.namespace}/${d.name}` === depKey)?.urls ?? [] : [];

  const preview = useMemo(() => {
    const pts = [{ t: 0, vus: 0 }];
    let t = 0;
    for (const s of profileStages(draft.profile)) {
      t += s.durationSeconds;
      pts.push({ t, vus: s.target });
    }
    return pts;
  }, [draft.profile]);

  const faults = draft.faults ?? [];
  const setFaults = (fs: Fault[]) => set({ faults: fs });
  const sel = faults.find((f) => f.id === selected) ?? null;
  const setSel = (patch: Partial<Fault>) => setFaults(faults.map((f) => (f.id === selected ? { ...f, ...patch } : f)));
  const duration = draft.profile.durationSeconds;
  const open = openModel(draft.profile);
  // Ao ligar a taxa de chegada, sugere VUs pré-alocados para respostas de até ~0,5 s.
  const setModel = (toOpen: boolean) => {
    if (toOpen === open) return;
    const p = draft.profile;
    set({ profile: toOpen ? { ...p, rate: 100, vus: Math.max(p.vus, 50) } : { ...p, rate: undefined } });
  };
  const issues = draft.mode === 'load' ? [] : faultIssues(faults, duration);

  const addFault = (type: FaultType) => {
    setAddError(null);
    const want = Math.max(1, Math.min(10, Math.floor(duration / 6)));
    const slot = freeSlot(faults, duration, want);
    if (!slot) {
      setAddError('Não há espaço livre na linha do tempo. Encurte ou remova uma falha, ou aumente a duração.');
      return;
    }
    const f: Fault = { id: newFaultId(), type, startSeconds: slot.start, durationSeconds: slot.dur, params: {} };
    setFaults([...faults, f]);
    setSelected(f.id);
  };

  const save = async (andRun: boolean) => {
    if (useJourneys && !draft.journeys?.length) {
      setError('adicione pelo menos uma jornada, ou volte para a lista de endpoints');
      return;
    }
    setSaving(true);
    setError(null);
    try {
      const saved = draft.id ? await api.updateScenario(draft as Scenario) : await api.createScenario(draft);
      if (andRun) {
        const run = await api.startRun(saved.id);
        go(`/execucoes/${run.id}`);
      } else {
        go('/cenarios');
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const known = containers.some((c) => c.name === draft.target.container);
  const availableTypes = faultTypes.filter((t) => k8s || !faultMeta[t].k8sOnly);
  // Dependências possíveis: os outros Deployments do cluster.
  const depOptions = deployments.filter((d) => `${d.namespace}/${d.name}` !== depKey);
  const selDepKey = sel?.dependency ? `${sel.dependency.namespace}/${sel.dependency.deployment}` : '';
  const pickFaultDep = (key: string) => {
    if (!key) return setSel({ dependency: undefined, linkOnly: undefined });
    const [namespace, deployment] = key.split('/');
    setSel({ dependency: { namespace, deployment } });
  };
  const knownDep = deployments.some((d) => `${d.namespace}/${d.name}` === depKey);
  const bothPlatforms = !!health?.docker && !!health?.kubernetes;

  return (
    <section className="editor">
      <h1>{id ? 'Editar cenário' : 'Novo cenário'}</h1>

      <fieldset>
        <legend>Cenário</legend>
        <label>
          Nome
          <input value={draft.name} onChange={(e) => set({ name: e.target.value })} placeholder="ex.: Catálogo em patamar" />
        </label>
      </fieldset>

      <fieldset>
        <legend>O que rodar</legend>
        <div className="profile-types">
          {(Object.keys(modeLabel) as Mode[]).map((m) => (
            <label key={m} className={`choice ${draft.mode === m ? 'selected' : ''}`}>
              <input type="radio" name="mode" checked={draft.mode === m} onChange={() => set({ mode: m })} />
              <strong>{modeLabel[m]}</strong>
              <span className="muted">{modeHelp[m]}</span>
            </label>
          ))}
        </div>
      </fieldset>

      <fieldset>
        <legend>Alvo</legend>
        {(bothPlatforms || (health && ((k8s && !health.kubernetes) || (!k8s && !health.docker)))) && (
          <div className="profile-types">
            {(['docker', 'kubernetes'] as Platform[]).map((p) => (
              <label key={p} className={`choice ${platform === p ? 'selected' : ''}`}>
                <input type="radio" name="platform" checked={platform === p} onChange={() => setPlatform(p)} />
                <strong>{p === 'docker' ? 'Container Docker' : 'Deployment Kubernetes'}</strong>
                <span className="muted">
                  {p === 'docker'
                    ? health?.docker
                      ? 'Um container do Docker local.'
                      : 'O backend não alcança o Docker daqui.'
                    : health?.kubernetes
                      ? 'Os pods de um Deployment do cluster; falhas pelo Chaos Mesh.'
                      : 'O backend não está rodando num cluster.'}
                </span>
              </label>
            ))}
          </div>
        )}
        {k8s ? (
          <div className="row">
            <label>
              Deployment
              <select value={depKey} onChange={(e) => pickDeployment(e.target.value)}>
                <option value="">Escolha…</option>
                {!knownDep && depKey && <option value={depKey}>{depKey} (não encontrado)</option>}
                {deployments.map((d) => (
                  <option key={`${d.namespace}/${d.name}`} value={`${d.namespace}/${d.name}`}>
                    {d.namespace}/{d.name} ({d.ready}/{d.replicas} prontos)
                  </option>
                ))}
              </select>
            </label>
            <label className="grow">
              URL base (vista de dentro do cluster)
              <input
                list="k8s-urls"
                value={draft.target.baseUrl}
                onChange={(e) => set({ target: { ...draft.target, baseUrl: e.target.value } })}
                placeholder="http://demo-api.demo:8080"
              />
              <datalist id="k8s-urls">
                {urlOptions.map((u) => (
                  <option key={u} value={u} />
                ))}
              </datalist>
            </label>
          </div>
        ) : (
        <div className="row">
          <label>
            Container
            <select value={draft.target.container} onChange={(e) => pickContainer(e.target.value)}>
              <option value="">Escolha…</option>
              {!known && draft.target.container && <option value={draft.target.container}>{draft.target.container} (parado)</option>}
              {containers.map((c) => (
                <option key={c.id} value={c.name}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          <label className="grow">
            URL base (vista de dentro da rede do Docker)
            <input
              value={draft.target.baseUrl}
              onChange={(e) => set({ target: { ...draft.target, baseUrl: e.target.value } })}
              placeholder="http://demo-api:8080"
            />
          </label>
        </div>
        )}
      </fieldset>

      {draft.mode === 'chaos' && (
        <fieldset>
          <legend>Duração e sonda</legend>
          <div className="row">
            <label>
              Duração (segundos)
              <input
                type="number"
                min={10}
                max={3600}
                value={duration}
                onChange={(e) => set({ profile: { ...draft.profile, durationSeconds: Number(e.target.value) } })}
              />
            </label>
            <label className="grow">
              Endpoint da sonda (GET a cada 1 s)
              <input value={draft.probePath ?? ''} onChange={(e) => set({ probePath: e.target.value })} placeholder="/health" />
            </label>
          </div>
        </fieldset>
      )}

      {draft.mode !== 'chaos' && (
      <fieldset>
        <legend>Tráfego</legend>
        <div className="profile-types" style={{ marginBottom: 12 }}>
          <label className={`choice${useJourneys ? '' : ' selected'}`}>
            <input type="radio" checked={!useJourneys} onChange={() => set({ journeys: undefined })} />
            <strong>Lista de endpoints</strong>
            <span className="muted">Cada requisição sorteia um endpoint pelo peso. Sucesso = status 2xx ou 3xx.</span>
          </label>
          <label className={`choice${useJourneys ? ' selected' : ''}`}>
            <input type="radio" checked={useJourneys} onChange={() => set({ journeys: draft.journeys?.length ? draft.journeys : [newJourney(1)] })} />
            <strong>Jornadas</strong>
            <span className="muted">Passos em sequência, com dados gerados, valores guardados da resposta e conferências. Importa collection do Postman.</span>
          </label>
        </div>
        {useJourneys ? (
          <JourneyEditor
            journeys={draft.journeys ?? []}
            onChange={(journeys) => set({ journeys })}
            users={draft.auth?.users.map((u) => u.username)}
            onAuth={(auth) => {
              set({ auth });
              setAuthKey((k) => k + 1);
            }}
          />
        ) : (
        <>
          <table className="endpoints">
            <thead>
              <tr>
                <th>Método</th>
                <th>Caminho</th>
                <th>Corpo (JSON, opcional)</th>
                <th title="Proporção de requisições entre os endpoints">Peso</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {draft.endpoints.map((e, i) => (
                <tr key={i}>
                  <td>
                    <select value={e.method} onChange={(ev) => setEndpoint(i, { method: ev.target.value })}>
                      {methods.map((m) => (
                        <option key={m}>{m}</option>
                      ))}
                    </select>
                  </td>
                  <td>
                    <input value={e.path} onChange={(ev) => setEndpoint(i, { path: ev.target.value })} placeholder="/items" />
                  </td>
                  <td>
                    <input
                      value={e.body ?? ''}
                      disabled={e.method === 'GET'}
                      onChange={(ev) =>
                        setEndpoint(i, {
                          body: ev.target.value,
                          headers: ev.target.value ? { 'Content-Type': 'application/json' } : undefined,
                        })
                      }
                      placeholder={e.method === 'GET' ? '—' : '{"nome": "x"}'}
                    />
                  </td>
                  <td>
                    <input
                      type="number"
                      min={1}
                      className="narrow"
                      value={e.weight}
                      onChange={(ev) => setEndpoint(i, { weight: Math.max(1, Number(ev.target.value)) })}
                    />
                  </td>
                  <td>
                    <button
                      className="link danger"
                      disabled={draft.endpoints.length === 1}
                      onClick={() => set({ endpoints: draft.endpoints.filter((_, j) => j !== i) })}
                    >
                      Remover
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <button onClick={() => set({ endpoints: [...draft.endpoints, { method: 'GET', path: '/', weight: 1 }] })}>
            Adicionar endpoint
          </button>
        </>
        )}
      </fieldset>
      )}

      {(draft.mode !== 'chaos' || !!draft.auth || (draft.invariants?.length ?? 0) > 0) && (
      <fieldset>
        <legend>{draft.mode === 'chaos' ? 'Login (usado pelas invariantes)' : 'Login dos usuários virtuais'}</legend>
        <label className="check">
          <input
            type="checkbox"
            checked={!!draft.auth}
            onChange={(e) => {
              set({ auth: e.target.checked ? newAuth() : undefined });
              setAuthKey((k) => k + 1);
            }}
          />
          A aplicação pede login: cada usuário virtual entra com um usuário e manda o token em todas as requisições
        </label>
        {draft.auth && <AuthEditor key={authKey} auth={draft.auth} onChange={(auth) => set({ auth })} />}
      </fieldset>
      )}

      {draft.mode !== 'chaos' && (
      <fieldset>
        <legend>Rotas do alvo (OpenAPI)</legend>
        <CatalogPanel draft={draft} onCatalog={(catalog) => set({ catalog })} />
      </fieldset>
      )}

      {draft.mode !== 'chaos' && (
      <fieldset>
        <legend>Perfil de carga</legend>
        <div className="profile-types">
          {(Object.keys(profileLabel) as ProfileType[]).map((t) => (
            <label key={t} className={`choice ${draft.profile.type === t ? 'selected' : ''}`}>
              <input
                type="radio"
                name="profile"
                checked={draft.profile.type === t}
                onChange={() => set({ profile: { ...draft.profile, type: t } })}
              />
              <strong>{profileLabel[t]}</strong>
              <span className="muted">{profileHelp[t]}</span>
            </label>
          ))}
        </div>
        <div className="profile-types">
          <label className={`choice ${!open ? 'selected' : ''}`}>
            <input type="radio" name="model" checked={!open} onChange={() => setModel(false)} />
            <strong>Usuários virtuais</strong>
            <span className="muted">Cada usuário espera a resposta antes do próximo pedido. Se a API fica lenta, a carga cai junto.</span>
          </label>
          <label className={`choice ${open ? 'selected' : ''}`}>
            <input type="radio" name="model" checked={open} onChange={() => setModel(true)} />
            <strong>Taxa de chegada</strong>
            <span className="muted">Requisições por segundo fixas, responda a API rápido ou devagar. Use para comparar duas versões.</span>
          </label>
        </div>
        <div className="row">
          {open && (
            <label title={useJourneys ? 'Com jornadas, cada chegada é uma jornada inteira (vários passos)' : undefined}>
              {useJourneys ? 'Jornadas por segundo (pico)' : 'Requisições por segundo (pico)'}
              <input
                type="number"
                min={1}
                max={20000}
                value={draft.profile.rate ?? 0}
                onChange={(e) => set({ profile: { ...draft.profile, rate: Math.max(1, Number(e.target.value)) } })}
              />
            </label>
          )}
          <label>
            {open ? 'VUs pré-alocados' : 'Usuários virtuais (pico)'}
            <input
              type="number"
              min={1}
              max={5000}
              value={draft.profile.vus}
              onChange={(e) => set({ profile: { ...draft.profile, vus: Number(e.target.value) } })}
            />
          </label>
          <label>
            Aquecimento (segundos)
            <input
              type="number"
              min={0}
              max={3600}
              value={draft.profile.warmupSeconds ?? 0}
              onChange={(e) => set({ profile: { ...draft.profile, warmupSeconds: Number(e.target.value) || undefined } })}
            />
          </label>
          <label>
            Duração (segundos)
            <input
              type="number"
              min={10}
              max={3600}
              value={draft.profile.durationSeconds}
              onChange={(e) => set({ profile: { ...draft.profile, durationSeconds: Number(e.target.value) } })}
            />
          </label>
        </div>
        <p className="muted small">
          {open
            ? 'VUs pré-alocados são o teto de requisições simultâneas: taxa × tempo de resposta esperado em segundos, com folga. Se faltar, o k6 descarta requisições e a execução avisa. '
            : ''}
          As requisições iniciadas durante o aquecimento ficam fora dos números da janela estável e por endpoint.
        </p>
        {draft.mode === 'load' && (
        <div className="chart small">
          <div className="chart-title">Prévia: {open ? 'requisições por segundo' : 'usuários virtuais'} ao longo do tempo</div>
          <ResponsiveContainer width="100%" height={160}>
            <AreaChart data={preview} margin={{ top: 8, right: 16, bottom: 0, left: 0 }}>
              <CartesianGrid stroke="var(--grid)" vertical={false} />
              <XAxis dataKey="t" type="number" domain={[0, 'dataMax']} unit=" s" stroke="var(--axis)" tick={{ fill: 'var(--text-secondary)', fontSize: 12 }} />
              <YAxis allowDecimals={false} width={40} stroke="var(--axis)" tick={{ fill: 'var(--text-secondary)', fontSize: 12 }} />
              <Tooltip
                contentStyle={{ background: 'var(--surface-2)', border: '1px solid var(--grid)' }}
                formatter={(v: number) => (open ? [`${v} req/s`, 'Taxa'] : [`${v} VUs`, 'Usuários'])}
                labelFormatter={(t: number) => `${t} s`}
              />
              <Area type="linear" dataKey="vus" stroke="var(--series-1)" strokeWidth={2} fill="var(--series-1)" fillOpacity={0.15} isAnimationActive={false} />
            </AreaChart>
          </ResponsiveContainer>
        </div>
        )}
      </fieldset>
      )}

      {draft.mode !== 'load' && (
        <fieldset className="faults">
          <legend>Falhas na linha do tempo</legend>
          <p className="muted small">
            Adicione uma falha e arraste o bloco para escolher quando ela acontece; puxe as bordas para mudar a duração. Neste
            marco, uma falha por vez. Toda falha é desfeita no fim do bloco, ao abortar ou se o backend reiniciar.
          </p>
          <div className="fault-add">
            {availableTypes.map((t) => (
              <button key={t} onClick={() => addFault(t)} style={{ ['--c' as string]: faultMeta[t].color }}>
                <span className="swatch" /> {faultMeta[t].label}
              </button>
            ))}
          </div>
          {addError && <p className="error">{addError}</p>}
          <Timeline
            duration={duration}
            faults={faults}
            selectedId={selected}
            onSelect={setSelected}
            onChange={setFaults}
            curve={draft.mode === 'both' ? preview : undefined}
          />
          {draft.mode === 'both' && <p className="muted small">A área clara atrás dos blocos é a curva de usuários virtuais do perfil de carga.</p>}
          {issues.map((i) => (
            <p key={i} className="error">
              {i}
            </p>
          ))}
          {sel ? (
            <div className="fault-form" style={{ ['--c' as string]: faultMeta[sel.type].color }}>
              <div className="row">
                <label>
                  Falha
                  <select value={sel.type} onChange={(e) => setSel({ type: e.target.value as FaultType, params: {} })}>
                    {availableTypes.map((t) => (
                      <option key={t} value={t}>
                        {faultMeta[t].label}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  Início (s)
                  <input type="number" min={0} value={sel.startSeconds} onChange={(e) => setSel({ startSeconds: Math.max(0, Number(e.target.value)) })} />
                </label>
                <label>
                  Duração (s)
                  <input type="number" min={1} value={sel.durationSeconds} onChange={(e) => setSel({ durationSeconds: Math.max(1, Number(e.target.value)) })} />
                </label>
                {k8s && (
                  <label title="Onde a falha é aplicada">
                    Aplicar em
                    <select value={selDepKey} onChange={(e) => pickFaultDep(e.target.value)}>
                      <option value="">Alvo ({draft.target.deployment || 'Deployment'})</option>
                      {selDepKey && !depOptions.some((d) => `${d.namespace}/${d.name}` === selDepKey) && (
                        <option value={selDepKey}>{selDepKey} (não encontrado)</option>
                      )}
                      {depOptions.map((d) => (
                        <option key={`${d.namespace}/${d.name}`} value={`${d.namespace}/${d.name}`}>
                          Dependência: {d.namespace}/{d.name}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
                {k8s && sel.dependency && faultMeta[sel.type].network && (
                  <label className="check" title="A falha fica nos pods do alvo, só no tráfego que vai para a dependência">
                    <input type="checkbox" checked={!!sel.linkOnly} onChange={(e) => setSel({ linkOnly: e.target.checked || undefined })} />
                    Só no caminho do alvo até ela
                  </label>
                )}
                {k8s && (
                  <label title="pods">
                    Pods atingidos
                    <select
                      value={sel.params.pods || (sel.type === 'kill_restart' ? 'one' : 'all')}
                      onChange={(e) => setSel({ params: { ...sel.params, pods: e.target.value } })}
                    >
                      <option value="one">Um pod (sorteado)</option>
                      <option value="all">Todos os pods</option>
                    </select>
                  </label>
                )}
                {faultMeta[sel.type].params.map((p) => (
                  <label key={p.key} title={p.key} className={p.key === 'volume-path' || p.key === 'patterns' ? 'wide' : undefined}>
                    {p.label}
                    {p.unit ? ` (${p.unit})` : ''}
                    <input
                      type={p.text ? 'text' : 'number'}
                      min={p.min}
                      max={p.max}
                      value={sel.params[p.key] ?? p.def}
                      placeholder={p.help}
                      onChange={(e) => setSel({ params: { ...sel.params, [p.key]: e.target.value } })}
                    />
                  </label>
                ))}
              </div>
              <p className="muted small">
                {k8s ? faultMeta[sel.type].k8sHelp : faultMeta[sel.type].help}
                {faultMeta[sel.type].params
                  .filter((p) => p.help)
                  .map((p) => ` ${p.label}: ${p.help}.`)
                  .join('')}
                {k8s && sel.dependency && (sel.linkOnly
                  ? ` Só os pacotes do alvo para ${sel.dependency.deployment} são afetados; o resto do tráfego segue normal.`
                  : ` A falha atinge os pods de ${sel.dependency.namespace}/${sel.dependency.deployment}; a carga continua no alvo e o veredito mede o efeito nele.`)}
              </p>
              <button className="link danger" onClick={() => { setFaults(faults.filter((f) => f.id !== sel.id)); setSelected(null); }}>
                Remover falha
              </button>
            </div>
          ) : (
            faults.length > 0 && <p className="muted small">Clique num bloco para editar os parâmetros.</p>
          )}
        </fieldset>
      )}

      <fieldset>
        <legend>Invariantes (regras que valem sempre)</legend>
        <InvariantEditor
          invariants={draft.invariants ?? []}
          onChange={(invariants) => set({ invariants: invariants.length ? invariants : undefined })}
          users={loginUsers(draft)}
          samplePath={samplePath(draft)}
          duration={duration}
        />
      </fieldset>

      <SLOFields draft={draft} set={set} />

      <CodeFields draft={draft} set={set} />

      {error && <p className="error">Erro: {error}</p>}
      <div className="actions">
        <button className="primary" disabled={saving} onClick={() => save(true)}>
          Salvar e rodar
        </button>
        <button disabled={saving} onClick={() => save(false)}>
          Salvar
        </button>
        <a href="#/cenarios">Cancelar</a>
      </div>
    </section>
  );
}

// SLOs do veredito: cada segundo da execução fica dentro ou fora deles, e a nota sai daí.
function SLOFields({ draft, set }: { draft: Draft; set: (p: Partial<Draft>) => void }) {
  const slo = draft.slo ?? defaultSLO;
  const setSLO = (patch: Partial<SLO>) => set({ slo: { ...slo, ...patch } });
  const chaosOnly = draft.mode === 'chaos';
  return (
    <fieldset>
      <legend>Critérios de aprovação (SLOs)</legend>
      <p className="muted small">
        Cada segundo da execução fica dentro ou fora destes limites. A nota de resiliência (0 a 100) sai do tempo dentro deles durante cada falha e de quanto a
        aplicação demora para voltar depois. Os valores já vêm com uma sugestão.
      </p>
      <div className="row">
        <label>
          {chaosOnly ? 'Latência da sonda até (ms)' : 'p95 até (ms)'}
          <input type="number" min={1} value={slo.p95Ms} onChange={(e) => setSLO({ p95Ms: Number(e.target.value) })} />
        </label>
        {!chaosOnly && (
          <label>
            Taxa de erro até (%)
            <input type="number" min={0} max={100} step={0.1} value={slo.errorRatePct} onChange={(e) => setSLO({ errorRatePct: Number(e.target.value) })} />
          </label>
        )}
        {!chaosOnly && draft.journeys !== undefined && (
          <label title="Mínimo de conferências das jornadas aprovadas em cada segundo e na execução inteira (0 = sem esse critério)">
            Conferências aprovadas (%)
            <input
              type="number"
              min={0}
              max={100}
              step={0.1}
              value={slo.checksPassPct ?? 99}
              onChange={(e) => setSLO({ checksPassPct: Number(e.target.value) })}
            />
          </label>
        )}
        {chaosOnly && (
          <label>
            Disponibilidade mínima (%)
            <input type="number" min={0} max={100} step={0.1} value={slo.availabilityPct} onChange={(e) => setSLO({ availabilityPct: Number(e.target.value) })} />
          </label>
        )}
        {!chaosOnly && (
          <label title="Uma requisição que passa deste tempo é cancelada e conta como erro">
            Timeout por requisição (s)
            <input
              type="number"
              min={1}
              max={120}
              value={draft.requestTimeoutSeconds ?? 10}
              onChange={(e) => set({ requestTimeoutSeconds: Number(e.target.value) })}
            />
          </label>
        )}
      </div>
      <button type="button" className="link" onClick={() => set({ slo: defaultSLO, requestTimeoutSeconds: undefined })}>
        Voltar aos valores sugeridos
      </button>
    </fieldset>
  );
}

// Repositório da aplicação: a IA navega no código para explicar o resultado e sugerir correções.
function CodeFields({ draft, set }: { draft: Draft; set: (p: Partial<Draft>) => void }) {
  const code = draft.code ?? { repo: '', branch: 'main', path: '' };
  const setCode = (patch: Partial<typeof code>) => set({ code: { ...code, ...patch } });
  return (
    <fieldset>
      <legend>Código da aplicação (opcional)</legend>
      <p className="muted small">
        Com o repositório no GitHub, a IA lê o código na análise e no chat e aponta arquivo e linha nas sugestões de correção. Repositório privado precisa do{' '}
        <code>GITHUB_TOKEN</code> no <code>.env</code> (veja Configurações).
      </p>
      <div className="row">
        <label className="grow">
          Repositório
          <input value={code.repo} placeholder="dono/repo ou https://github.com/dono/repo" onChange={(e) => setCode({ repo: e.target.value })} />
        </label>
        <label>
          Branch
          <input value={code.branch} placeholder="main" onChange={(e) => setCode({ branch: e.target.value })} />
        </label>
        <label>
          Subpasta (opcional)
          <input value={code.path ?? ''} placeholder="ex.: services/api" onChange={(e) => setCode({ path: e.target.value })} />
        </label>
      </div>
      <p className="muted small">
        Para uma correção sugerida poder virar um PR em rascunho, diga como construir e testar o repositório. O build roda num pod isolado do
        cluster, com essa imagem e esse comando, antes de qualquer PR ser aberto. Vazio = correções automáticas desligadas neste cenário.
      </p>
      <div className="row">
        <label>
          Imagem de build (opcional)
          <input value={code.testImage ?? ''} placeholder="ex.: maven:3.9-eclipse-temurin-17" onChange={(e) => setCode({ testImage: e.target.value })} />
        </label>
        <label>
          Comando de build e testes
          <input value={code.testCommand ?? ''} placeholder="ex.: mvn -B -q verify" onChange={(e) => setCode({ testCommand: e.target.value })} />
        </label>
      </div>
      <p className="muted small">
        Para a correção ser re-testada depois do PR (versão atual contra a do PR, num experimento A/B com o resultado comentado no PR), diga como o
        CI do repositório constrói a imagem. O modelo do workflow está em <code>deploy/target-ci/nac-build.yml</code>. Vazio = o ciclo para no PR.
      </p>
      <div className="row">
        <label>
          Workflow de build (opcional)
          <input value={code.buildWorkflow ?? ''} placeholder="ex.: nac-build.yml" onChange={(e) => setCode({ buildWorkflow: e.target.value })} />
        </label>
        <label>
          Imagem publicada (sem tag)
          <input value={code.image ?? ''} placeholder="ex.: ghcr.io/dono/repo" onChange={(e) => setCode({ image: e.target.value })} />
        </label>
      </div>
      <div className="row">
        <label>
          Repositório do workflow (opcional)
          <input value={code.buildRepo ?? ''} placeholder="vazio = o da aplicação" onChange={(e) => setCode({ buildRepo: e.target.value })} />
        </label>
        <label>
          Branch do workflow
          <input value={code.buildBranch ?? ''} placeholder="main" onChange={(e) => setCode({ buildBranch: e.target.value })} />
        </label>
      </div>
      <label className="inline" title="Um PR deste repositório que não diz quais cenários rodar é comparado com a base em todos os marcados">
        <input type="checkbox" checked={!!code.gate} onChange={(e) => setCode({ gate: e.target.checked || undefined })} /> Usar no gate de release
        (o CI de um PR compara a candidata com a base neste cenário e barra se piorar ou quebrar um SLO; precisa do workflow de build)
      </label>
    </fieldset>
  );
}

// Usuários do login do cenário, para o "entrar como" das invariantes.
// O primeiro é o padrão das invariantes: o primeiro usuário virtual (os "só entrar como" vão ao fim).
function loginUsers(d: Draft): string[] {
  const us = d.auth?.users ?? [];
  return [...us.filter((u) => !u.onlyAs), ...us.filter((u) => u.onlyAs)].map((u) => u.username).filter(Boolean);
}

// Um caminho de exemplo para os modelos de invariante: o primeiro GET do tráfego.
function samplePath(d: Draft): string {
  for (const j of d.journeys ?? []) for (const st of j.steps) if (st.method === 'GET' && !st.path.includes('{{')) return st.path;
  for (const e of d.endpoints ?? []) if (e.method === 'GET') return e.path;
  return d.probePath ?? '/';
}
