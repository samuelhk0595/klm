import { useEffect, useRef, useState } from 'react';
import { AlertCircle, ArrowLeft, BookOpen, ChevronRight, Plug, Plus, RefreshCw, Search, Trash2 } from 'lucide-react';
import { Button, IconButton } from '../../design-system/Button';
import { Input } from '../../design-system/Input';
import { Textarea } from '../../design-system/Textarea';
import { Select } from '../../design-system/Select';
import { Toggle } from '../../design-system/Toggle';
import { ENGINE_URL, request } from '../../engine';
import { IS_DESKTOP, IS_MOBILE_HOST } from '../../platform';
import { getLibrary, libraryPath, type LibraryInventory, type MCPConfig, type MCPConnection } from './api';
import './session-library.css';
import './library.css';
import { LibrarySkillsPaging } from './LibrarySkillsPaging';
import { LibraryDeleteDialog, type DeletionTarget } from './LibraryDeleteDialog';
import { bindDraftDiscard, flushDrafts, useEngineDraft } from '../drafts/draftStore';
import { beginLocalActivity } from '../engines/localActivities';

const failure = (error: unknown) => error instanceof Error ? error.message : 'Library request failed.';
type EditingConnection = Pick<MCPConnection, 'id' | 'name' | 'config' | 'revision' | 'credentialsConfigured'>;

export function LibraryPanel({ onGeneralAgent }: { onGeneralAgent?: () => void }) {
  const [inventory, setInventory] = useState<LibraryInventory>();
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [activeId, setActiveId] = useState('');
  const [inspecting, setInspecting] = useState(false);
  const panel = useRef<HTMLElement>(null);
  const [search, setSearch] = useState('');
  const [remoteSearch, setRemoteSearch] = useState('');
  useEffect(() => { const timer = setTimeout(() => setRemoteSearch(search), 200); return () => clearTimeout(timer); }, [search]);
  const [editing, setEditingState] = useEngineDraft<EditingConnection | 'new' | undefined>('ui.libraryEditing', undefined);
  const setEditing = (value: MCPConnection | 'new' | undefined) => setEditingState(value && value !== 'new' ? { id: value.id, name: value.name, config: value.config, revision: value.revision, credentialsConfigured: value.credentialsConfigured } : value);
  const [busy, setBusy] = useState(false);
  const [deletion, setDeletion] = useState<DeletionTarget>();
  const [authorization, setAuthorization] = useEngineDraft<{ name: string; url: string } | undefined>('ui.libraryAuthorization', undefined);
  const [category, setCategory] = useState<'skills' | 'mcp'>(editing || authorization ? 'mcp' : 'skills');
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true); setLoadError('');
    getLibrary(controller.signal, remoteSearch).then(value => {
      if (!controller.signal.aborted) setInventory(value);
    }, reason => {
      if (!controller.signal.aborted) setLoadError(failure(reason));
    }).finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [attempt,remoteSearch]);
  function refresh() { setError(''); setAttempt(n => n + 1); }
  async function action(fn: () => Promise<unknown>) {
    const finished = beginLocalActivity('Updating Library');
    setBusy(true); setError('');
    try { await fn(); refresh(); } catch (reason) { setError(failure(reason)); } finally { setBusy(false); finished(); }
  }
  function switchCategory(next: typeof category) {
    setCategory(next); setActiveId(''); setInspecting(false); setSearch(''); setRemoteSearch(''); setError('');
  }
  function inspect(id: string) {
    setActiveId(id); setInspecting(true);
    requestAnimationFrame(() => panel.current?.querySelector<HTMLElement>('.session-picker-detail h3')?.focus({ preventScroll: true }));
  }
  if (editing) return <ConnectionEditor key={editing === 'new' ? 'new' : editing.id} connection={editing === 'new' ? undefined : editing} onClose={() => setEditing(undefined)} onSaved={(id, warning) => {
    setEditing(undefined); switchCategory('mcp'); setInventory(undefined); inspect(id); refresh(); if (warning) setError(warning);
  }} />;

  const skills = category === 'skills';
  const entries = (skills ? inventory?.skills : inventory?.connections) ?? [];
  const item = entries.find(entry => entry.id === activeId) ?? entries[0];
  const connection = item && 'config' in item ? item : undefined;
  const pending = loading || search !== remoteSearch;
  const disabled = busy || pending || !!loadError;
  const empty = search ? 'No matches' : skills ? 'No skills installed' : 'No MCP connections';
  const Icon = skills ? BookOpen : Plug;
  return <section ref={panel} className={`library-panel session-library-dialog session-capability-picker${inspecting && item ? ' is-inspecting' : ''}`} aria-label="Library">
    <div className="session-picker-navigation">
      <nav className="session-picker-categories" aria-label="Library categories">
        <button type="button" aria-current={skills ? 'page' : undefined} onClick={() => switchCategory('skills')}><BookOpen aria-hidden="true" />Skills<span>{inventory ? `${inventory.skills.length}${inventory.skillsHasMore ? '+' : ''}` : '…'}</span></button>
        <button type="button" aria-current={!skills ? 'page' : undefined} onClick={() => switchCategory('mcp')}><Plug aria-hidden="true" />MCP connections<span>{inventory?.connections.length ?? '…'}</span></button>
      </nav>
      <IconButton label="Refresh Library" disabled={busy || loading} onClick={refresh}><RefreshCw /></IconButton>
    </div>
    {(error || loadError) && <div className="session-picker-warning" role="alert"><AlertCircle aria-hidden="true" /><p>{error || loadError}</p><Button size="sm" disabled={busy || loading} onClick={refresh}>Refresh</Button></div>}
    {inventory?.recoveryPending && <div className="session-picker-warning"><p>A deletion needs recovery.</p><Button size="sm" disabled={busy} onClick={() => void action(() => request('/api/library/recover', 'POST', {}))}>Retry recovery</Button></div>}
    {authorization && <div className="library-authorization"><strong>Authenticate {authorization.name}</strong><a href={authorization.url} target={IS_MOBILE_HOST ? '_self' : '_blank'} rel="noreferrer">Open authorization page</a><Button size="sm" onClick={() => { setAuthorization(undefined); refresh(); }}>Done / Refresh</Button></div>}
    <div className="session-picker-workspace">
      <div className="session-picker-browser">
        <div className="session-picker-filters">
          <div className="session-picker-search"><Search aria-hidden="true" /><Input type="search" aria-label={skills ? 'Search skills' : 'Search MCP connections'} placeholder={skills ? 'Search skills' : 'Search connections or tools'} value={search} onChange={event => { setSearch(event.target.value); setActiveId(''); setInspecting(false); }} /></div>
          {skills ? onGeneralAgent && <Button size="sm" onClick={onGeneralAgent}>Open KLM Agent</Button> : <Button size="sm" variant="primary" disabled={busy || inventory?.recoveryPending} onClick={() => setEditing('new')}><Plus />Add connection</Button>}
        </div>
        <div className="session-picker-list" key={`${category}/${remoteSearch}`} aria-busy={pending}>
          {pending ? <div className="session-picker-loading" role="status">Loading…</div> : !entries.length ? <div className="session-picker-empty"><Icon aria-hidden="true" /><h3>{loadError ? 'Library unavailable' : empty}</h3></div> : entries.map(entry => {
            const issue = 'config' in entry ? entry.lastTestError : entry.error;
            const summary = 'config' in entry ? `${entry.config.transport === 'stdio' ? 'Stdio' : 'HTTP'} · ${entry.catalog ? `${entry.catalog.tools.length} tools` : 'Not discovered'}` : entry.description;
            return <div key={entry.id} className={`session-picker-row${item?.id === entry.id ? ' is-inspected' : ''}`}>
              <button type="button" className="session-picker-row-open" aria-current={item?.id === entry.id || undefined} onClick={() => inspect(entry.id)}>
                <span><strong>{entry.name || entry.id}</strong><small>{summary || entry.id}</small></span>
                {issue && <AlertCircle className="session-picker-issue-icon" aria-label="Warning" />}<ChevronRight aria-hidden="true" />
              </button>
            </div>;
          })}
          {!pending && skills && inventory && <LibrarySkillsPaging inventory={inventory} query={remoteSearch} onPage={setInventory} />}
        </div>
        {skills && inventory && <div className="session-picker-system"><span>{inventory.skillsRoot}</span></div>}
      </div>
      <section className="session-picker-detail" key={`${category}/${item?.id}`} aria-label="Item details">
        <Button variant="ghost" size="sm" className="session-picker-back" onClick={() => {
          setInspecting(false); requestAnimationFrame(() => panel.current?.querySelector<HTMLButtonElement>('.session-picker-row-open[aria-current]')?.focus());
        }}><ArrowLeft />All {skills ? 'skills' : 'connections'}</Button>
        {item && !pending ? <>
          <div className="session-picker-detail-heading"><span className="session-picker-detail-icon"><Icon aria-hidden="true" /></span><h3 tabIndex={-1}>{item.name || item.id}</h3></div>
          <div className="library-item-actions">
            {connection && <>
              <Button size="sm" disabled={disabled} onClick={() => setEditing(connection)}>Edit</Button>
              <Button size="sm" disabled={disabled} onClick={() => void action(() => request(`${libraryPath(connection.id)}/test`, 'POST', {}))}>Test connection</Button>
              {connection.config.auth === 'oauth' && <Button size="sm" disabled={disabled} onClick={() => void action(async () => {
                const result = await request<{ authorizationUrl: string }>(`${libraryPath(connection.id)}/oauth`, 'POST', IS_DESKTOP ? {} : { returnUrl: `${window.location.origin}${window.location.pathname}?klm-library=1` });
                setAuthorization({ name: connection.name, url: result.authorizationUrl });
              })}>Authenticate</Button>}
              {connection.credentialsConfigured && <Button size="sm" disabled={disabled} onClick={() => void action(() => request(`${libraryPath(connection.id)}/disconnect`, 'POST', {}))}>Disconnect</Button>}
            </>}
            <Button size="sm" variant="danger-soft" disabled={disabled || inventory?.recoveryPending} onClick={() => setDeletion({ kind: category, id: item.id, name: item.name || item.id, revision: item.revision })}><Trash2 />Delete</Button>
          </div>
          {'config' in item ? <ConnectionDetails connection={item} /> : <>
            {item.error && <p className="form-error">{item.error}</p>}
            <div className="session-picker-description"><h4>Description</h4><p>{item.description || 'No description provided.'}</p></div>
            <dl className="session-picker-metadata"><dt>Skill ID</dt><dd>{item.id}</dd><dt>Source</dt><dd>{item.source}</dd>{item.revision && <><dt>Revision</dt><dd title={item.revision}>{item.revision.slice(0, 12)}</dd></>}</dl>
          </>}
        </> : <div className="session-picker-empty session-picker-detail-empty"><Icon aria-hidden="true" /><h3>{skills ? 'Skill details' : 'Connection details'}</h3></div>}
      </section>
    </div>
    {deletion && <LibraryDeleteDialog target={deletion} onClose={() => setDeletion(undefined)} onRefresh={refresh} onDeleted={() => {
      setDeletion(undefined); setActiveId(''); setInspecting(false); setInventory(undefined);
      if (deletion.kind === 'mcp' && authorization?.name === deletion.name) setAuthorization(undefined);
      refresh();
    }} />}
  </section>;
}

function ConnectionDetails({ connection }: { connection: MCPConnection }) {
  const [query, setQuery] = useState('');
  const { config, catalog, credentialsConfigured, lastTestAt, lastTestError } = connection;
  const tools = catalog?.tools ?? [];
  const visible = tools.filter(tool => `${tool.name} ${tool.description ?? ''}`.toLowerCase().includes(query.trim().toLowerCase()));
  return <>
    <dl className="session-picker-metadata">
      <dt>{config.transport === 'stdio' ? 'Executable' : 'Endpoint URL'}</dt><dd>{config.transport === 'stdio' ? config.command : config.url}</dd>
      {config.transport === 'stdio' && <><dt>Working directory</dt><dd>{config.cwd || 'Execution directory'}</dd></>}
      <dt>Authentication</dt><dd>{config.auth === 'none' ? 'None' : config.auth === 'oauth' && !catalog && !lastTestAt ? 'Authenticate to discover tools.' : credentialsConfigured ? 'Credentials configured' : 'Authentication required'}</dd>
      <dt>Last test</dt><dd>{lastTestAt ? new Date(lastTestAt).toLocaleString() : 'Never tested'}</dd>
    </dl>
    {config.transport === 'stdio' && !config.cwd && <p className="session-picker-hint">Set a fixed working directory to discover tools in Library.</p>}
    {lastTestError && <p className="form-error">{lastTestError}</p>}
    <div className="session-picker-tools-heading"><h4>Known tools</h4><span>{catalog ? `${tools.length}${catalog.resources ? ' · Resources' : ''}` : 'Not discovered'}</span></div>
    {!!tools.length && <div className="session-picker-search"><Search aria-hidden="true" /><Input type="search" aria-label="Search tools" placeholder="Search tools" value={query} onChange={event => setQuery(event.target.value)} /></div>}
    <div className="session-picker-tools">{visible.map(tool => <div className="session-picker-tool" key={tool.name}><strong>{tool.name}</strong>{tool.description && <p>{tool.description}</p>}</div>)}</div>
    {!!tools.length && !visible.length && <p className="session-picker-hint">No matching tools.</p>}
  </>;
}

function ConnectionEditor({ connection, onClose, onSaved }: { connection?: EditingConnection; onClose: () => void; onSaved: (id: string, warning?: string) => void }) {
  const key = `form.mcp:${connection?.id ?? 'new'}`;
  const forgetDrafts = bindDraftDiscard();
  const [revision] = useEngineDraft(`${key}.revision`, connection?.revision ?? '', true);
  const [name, setName] = useEngineDraft(`${key}.name`, connection?.name ?? '');
  const [config, setConfig] = useEngineDraft<MCPConfig>(`${key}.config`, connection?.config ?? { transport: 'http', auth: 'none' });
  const [args, setArgs] = useEngineDraft(`${key}.args`, JSON.stringify(connection?.config.args ?? [], null, 2));
  const [replaceSecrets, setReplaceSecrets] = useEngineDraft(`${key}.replaceSecrets`, false);
  const [removeSecrets, setRemoveSecrets] = useEngineDraft(`${key}.removeSecrets`, false);
  const [environment, setEnvironment] = useEngineDraft(`${key}.environment`, '{}');
  const [headers, setHeaders] = useEngineDraft(`${key}.headers`, '{}');
  const [bearer, setBearer] = useEngineDraft(`${key}.bearer`, '');
  const [secret, setSecret] = useEngineDraft(`${key}.secret`, '');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const set = (patch: Partial<MCPConfig>) => setConfig(current => ({ ...current, ...patch }));
  return <form className="settings-form library-connection-form" inert={IS_DESKTOP && saving} onSubmit={async event => {
    event.preventDefault(); setSaving(true); setError('');
    const finished = beginLocalActivity('Saving MCP connection');
    try {
      const parsed: unknown = JSON.parse(args);
      if (!Array.isArray(parsed) || !parsed.every(arg => typeof arg === 'string')) throw new Error('Arguments must be a JSON array of strings.');
      await flushDrafts();
      const saved = await request<{ id: string; discoveryWarning?: string }>(connection ? libraryPath(connection.id) : '/api/library/mcp', connection ? 'PATCH' : 'POST', {
        name, revision, config: { ...config, args: parsed }, removeSecrets,
        ...(replaceSecrets ? { secrets: { environment: JSON.parse(environment), headers: JSON.parse(headers), bearer, clientSecret: secret } } : {}),
      });
      forgetDrafts(key); onSaved(saved.id, saved.discoveryWarning);
    } catch (reason) { setError(failure(reason)); } finally { setSaving(false); finished(); }
  }}>
    <h3>{connection ? 'Edit connection' : 'New MCP connection'}</h3>
    <label>Name<Input required value={name} maxLength={100} onChange={event => setName(event.target.value)} /></label>
    <label>Transport<Select label="Transport" variant="field" value={config.transport} onChange={event => set({ transport: event.target.value as MCPConfig['transport'], auth: 'none' })}><option value="http">Streamable HTTP</option><option value="stdio">Stdio</option></Select></label>
    {config.transport === 'stdio' ? <>
      <label>Executable<Input required value={config.command ?? ''} onChange={event => set({ command: event.target.value })} /></label>
      <label>Arguments (JSON array)<Textarea value={args} onChange={event => setArgs(event.target.value)} rows={3} /></label>
      <label>Working directory<Input value={config.cwd ?? ''} placeholder="Execution directory" onChange={event => set({ cwd: event.target.value })} /></label>
    </> : <label>Endpoint URL<Input required type="url" value={config.url ?? ''} onChange={event => set({ url: event.target.value })} /></label>}
    <label>Authentication<Select label="Authentication" variant="field" value={config.auth} onChange={event => set({ auth: event.target.value as MCPConfig['auth'] })}><option value="none">None</option><option value="manual">Manual credentials</option>{config.transport === 'http' && <option value="oauth">OAuth</option>}</Select></label>
    {config.auth === 'oauth' && <>
      <label>Client ID<Input value={config.clientId ?? ''} placeholder="Dynamic registration when empty" onChange={event => set({ clientId: event.target.value })} /></label>
      <label>Redirect URI<Input required type="url" value={config.redirectUri ?? ''} placeholder={`${ENGINE_URL}/api/library/mcp/oauth/callback`} onChange={event => set({ redirectUri: event.target.value })} /></label>
      <label>Scopes<Input value={(config.scopes ?? []).join(' ')} onChange={event => set({ scopes: event.target.value.split(/\s+/).filter(Boolean) })} /></label>
    </>}
    <Toggle label={connection?.credentialsConfigured ? 'Replace secrets' : 'Set secrets'} checked={replaceSecrets} onCheckedChange={checked => { setReplaceSecrets(checked); setRemoveSecrets(false); }} />
    {connection?.credentialsConfigured && <Toggle label="Remove existing secrets" checked={removeSecrets} onCheckedChange={checked => { setRemoveSecrets(checked); setReplaceSecrets(false); }} />}
    {replaceSecrets && <>
      {config.transport === 'stdio' ? <label>Secret environment (JSON object)<Textarea value={environment} onChange={event => setEnvironment(event.target.value)} rows={3} /></label> : <>
        <label>Secret headers (JSON object)<Textarea value={headers} onChange={event => setHeaders(event.target.value)} rows={3} /></label>
        <label>Bearer token<Input type="password" autoComplete="off" value={bearer} onChange={event => setBearer(event.target.value)} /></label>
      </>}
      {config.auth === 'oauth' && <label>Client secret<Input type="password" autoComplete="off" value={secret} onChange={event => setSecret(event.target.value)} /></label>}
    </>}
    <p className="muted">{config.transport === 'stdio'
      ? config.cwd ? 'Saving starts the local server to discover tools when credentials are ready.' : 'Set a fixed working directory to discover tools on save.'
      : config.auth === 'oauth' ? 'Tools are discovered after authentication.' : 'Saving contacts the server to discover tools when credentials are ready.'}</p>
    {error && <p className="form-error" role="alert">{error}</p>}
    <div className="dialog-actions"><Button disabled={saving} onClick={() => { forgetDrafts(key); onClose(); }}>Cancel</Button><Button type="submit" variant="primary" disabled={saving}>{saving ? 'Saving...' : 'Save connection'}</Button></div>
  </form>;
}
