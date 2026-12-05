import { useEffect, useRef, useState } from 'react';
import { api, Catalog, Coverage, Scenario } from '../api';

// Catálogo de rotas do alvo (OpenAPI) e a cobertura dele pelo cenário: quais rotas os passos
// exercitam, quais respostas documentadas são conferidas e quais rotas com login são testadas
// sem login e com o login de outro usuário.

type Draft = Pick<Scenario, 'endpoints' | 'journeys' | 'auth' | 'catalog' | 'target'>;

export default function CatalogPanel({ draft, onCatalog }: { draft: Draft; onCatalog: (c: Catalog | undefined) => void }) {
  const [path, setPath] = useState('/v3/api-docs');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [cov, setCov] = useState<Coverage | null>(null);
  const [onlyGaps, setOnlyGaps] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const baseUrl = draft.target?.baseUrl ?? '';

  // Recalcula a cobertura quando o rascunho muda (com uma pausa, para não chamar a cada tecla).
  const key = JSON.stringify([draft.endpoints, draft.journeys, draft.auth?.login, draft.catalog]);
  useEffect(() => {
    if (!draft.catalog) {
      setCov(null);
      return;
    }
    const t = setTimeout(() => {
      api
        .coverage({ endpoints: draft.endpoints, journeys: draft.journeys, auth: draft.auth, catalog: draft.catalog })
        .then(setCov)
        .catch((e) => setErr(String((e as Error).message ?? e)));
    }, 400);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  const load = async (p: Promise<Catalog>) => {
    setErr('');
    setBusy(true);
    try {
      onCatalog(await p);
    } catch (e) {
      setErr(String((e as Error).message ?? e));
    } finally {
      setBusy(false);
      if (file.current) file.current.value = '';
    }
  };

  const c = draft.catalog;
  const items = (cov?.items ?? []).filter((it) => !onlyGaps || !it.steps?.length || (it.unchecked?.length ?? 0) > 0 || (it.secured && !it.noAuth));
  return (
    <div className="catalog">
      <p className="muted small">
        Importe a documentação OpenAPI do alvo para ver quanto da API o cenário cobre: quais rotas os passos chamam, quais respostas documentadas eles
        conferem e quais rotas com login são testadas sem login e com o login de outro usuário. O catálogo não muda a carga.
      </p>
      <div className="actions" style={{ marginBottom: 8, flexWrap: 'wrap' }}>
        <label className="inline">
          Buscar no alvo
          <input className="mono" value={path} onChange={(e) => setPath(e.target.value)} placeholder="/v3/api-docs" style={{ width: 180 }} />
        </label>
        <button type="button" disabled={busy || !baseUrl} title={baseUrl ? `${baseUrl}${path}` : 'Informe a URL base do alvo'} onClick={() => load(api.fetchOpenAPI(baseUrl, path))}>
          {busy ? 'Buscando…' : 'Buscar'}
        </button>
        <button type="button" disabled={busy} onClick={() => file.current?.click()}>
          Importar arquivo (JSON ou YAML)
        </button>
        <input
          ref={file}
          type="file"
          accept=".json,.yaml,.yml,application/json,application/yaml"
          style={{ display: 'none' }}
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (f) load(api.importOpenAPI(await f.text(), f.name));
          }}
        />
        {c && (
          <button type="button" className="link danger" onClick={() => onCatalog(undefined)}>
            Remover catálogo
          </button>
        )}
      </div>
      {err && <p className="error small">{err}</p>}
      {c && (
        <>
          <p className="small" style={{ margin: '8px 0' }}>
            <strong>
              {c.title || 'API'} {c.version && (/^v/i.test(c.version) ? c.version : `v${c.version}`)}
            </strong>{' '}
            <span className="muted">({c.source || 'arquivo'}, {c.operations.length} rotas)</span>
          </p>
          {cov && (
            <div className="coverage-tiles">
              <div className={`tile${cov.covered < cov.operations ? ' warn' : ''}`}>
                <div className="tile-value tnum">{cov.pct.toLocaleString('pt-BR')}%</div>
                <div className="muted small">
                  rotas exercitadas ({cov.covered} de {cov.operations})
                </div>
              </div>
              {cov.secured > 0 && (
                <>
                  <div className={`tile${cov.securedNoAuth < cov.secured ? ' warn' : ''}`}>
                    <div className="tile-value tnum">
                      {cov.securedNoAuth} de {cov.secured}
                    </div>
                    <div className="muted small">rotas com login testadas sem login</div>
                  </div>
                  <div className={`tile${cov.securedOtherUser < cov.secured ? ' warn' : ''}`}>
                    <div className="tile-value tnum">
                      {cov.securedOtherUser} de {cov.secured}
                    </div>
                    <div className="muted small">testadas com o login de outro usuário</div>
                  </div>
                </>
              )}
            </div>
          )}
          {cov && (
            <>
              <label className="check small" style={{ margin: '8px 0' }}>
                <input type="checkbox" checked={onlyGaps} onChange={(e) => setOnlyGaps(e.target.checked)} />
                Mostrar só o que falta
              </label>
              <table className="coverage">
                <thead>
                  <tr>
                    <th>Rota</th>
                    <th title="Passos ou endpoints do cenário que chamam a rota">Passos</th>
                    <th title="Verde: conferida por algum passo. Cinza: documentada e sem conferência. 2xx = critério padrão de sucesso">Respostas</th>
                    <th title="Algum passo chama a rota sem o cabeçalho do login">Sem login</th>
                    <th title="Algum passo chama a rota com o login de outro usuário (BOLA)">Outro usuário</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((it, i) => (
                    <tr key={i} className={it.steps?.length ? '' : 'uncovered'}>
                      <td>
                        <span className="step-method mono">{it.method}</span> <span className="mono">{it.path}</span>
                        {it.summary && <div className="muted small">{it.summary}</div>}
                      </td>
                      <td className="small" title={(it.steps ?? []).join('\n')}>
                        {it.steps?.length ? `${it.steps.length} passo${it.steps.length === 1 ? '' : 's'}` : <span className="error">nenhum</span>}
                      </td>
                      <td className="small">
                        {(it.checked ?? []).map((code) => (
                          <span key={'c' + code} className="chip ok mono">
                            {code}
                          </span>
                        ))}
                        {(it.unchecked ?? []).map((code) => (
                          <span key={'u' + code} className="chip mono" title="documentada, nenhum passo confere">
                            {code}
                          </span>
                        ))}
                      </td>
                      <td className="small">{it.secured ? (it.noAuth ? '✓' : <span className="muted">—</span>) : <span className="muted">aberta</span>}</td>
                      <td className="small">{it.secured ? (it.otherUser ? '✓' : <span className="muted">—</span>) : ''}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {(cov.outside?.length ?? 0) > 0 && (
                <p className="muted small">
                  Fora do catálogo ({cov.outside!.length}): {cov.outside!.join(', ')}. Pode ser rota não documentada ou caminho digitado errado.
                </p>
              )}
            </>
          )}
        </>
      )}
    </div>
  );
}
