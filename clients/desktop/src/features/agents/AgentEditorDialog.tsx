import { useContext, useEffect, useId, useRef, useState } from 'react';
import { BookOpen, Bot, FileText, Plug, SlidersHorizontal, Workflow, X } from 'lucide-react';
import { Button, IconButton } from '../../design-system/Button';
import { Input } from '../../design-system/Input';
import { RadioGroup } from '../../design-system/RadioGroup';
import { SearchSelect } from '../../design-system/SearchSelect';
import { AutoPage } from '../pagination/AutoPage';
import { Slider } from '../../design-system/Slider';
import { TabNav } from '../../design-system/TabNav';
import { Textarea } from '../../design-system/Textarea';
import { HarnessIcon } from '../chat/HarnessIcon';
import type { Harness } from '../../engine';
import { agentOrigin, agentSlug, type Agent, type AgentAuthoringScope } from './types';
import { AuthoringProject, useAgentModels } from './catalog';
import { SessionCapabilityPicker } from '../library/SessionCapabilityPicker';
import type { MCPSelection } from '../library/api';
import { bindDraftDiscard, flushDrafts, useEngineDraft } from '../drafts/draftStore';
import { beginLocalActivity } from '../engines/localActivities';
import { getAgent } from './api';
import { AgentProblemMessage } from './AgentProblemMessage';
import { AgentPromptEditor } from './AgentPromptEditor';

type EditorSection = 'general' | 'prompt' | 'skills' | 'connections' | 'graphs';

type AgentDraft = {
  skills: string[];
  mcpConnections: MCPSelection[];
  name: string;
  description: string;
  defaultHarness: Harness['id'];
  model: string;
  effort: string;
  prompt: string;
};

function effortLabel(value: string) {
  return value === 'xhigh' ? 'Extra high' : value ? value[0].toUpperCase() + value.slice(1) : '';
}

export function AgentEditorDialog({ agent, agents, projectId: managedProject, managed = false, onSave, onClose, onReload }: {
  agent?: Agent;
  agents: Agent[];
  projectId?: string;
  managed?: boolean;
  onSave: (draft: AgentDraft, scope: 'global' | 'project', revision?: string) => void | Promise<void>;
  onClose: () => void;
  onReload?: () => Promise<void>;
}) {
  const id = useId();
  const contextProject = useContext(AuthoringProject);
  const projectId = managedProject ?? contextProject;
  const key = `form.agent:${projectId ?? ''}:${agent?.id ?? 'new'}`;
  const [scope, setScope] = useEngineDraft<'global' | 'project'>(`${key}.scope`, agent?.source?.scope ?? (projectId ? 'project' : 'global'));
  const modelScope: AgentAuthoringScope | undefined = agent?.source
    ? agent.source.scope === 'global' ? { kind: 'global' } : { kind: 'project', projectId: agent.source.projectId! }
    : managed ? scope === 'global' ? { kind: 'global' } : { kind: 'project', projectId: projectId! } : undefined;
  const dialog = useRef<HTMLDialogElement>(null);
  const [section, setSection] = useState<EditorSection>('general');
  const [promptExpanded, setPromptExpanded] = useState(false);
  useEffect(() => {
    dialog.current?.showModal();
    dialog.current?.querySelector<HTMLInputElement>('input')?.focus();
  }, []);
  const forgetDrafts = bindDraftDiscard();
  const [revision] = useEngineDraft(`${key}.revision`, agent?.revision ?? '', true);
  const [draft, setDraft] = useEngineDraft<Omit<AgentDraft, 'defaultHarness'> & { defaultHarness?: Harness['id'] }>(`${key}.values`, () => ({
    name: agent?.name ?? '',
    description: agent?.description ?? '',
    defaultHarness: agent?.defaultHarness,
    model: agent?.model ?? '',
    effort: agent?.effort ?? '',
    prompt: agent?.prompt ?? '',
    skills: agent?.skills ?? [],
    mcpConnections: agent?.mcpConnections?.map(item => ({ ...item, tools: item.tools ?? [] })) ?? [],
  }));
  const slug = agent?.id ?? agentSlug(draft.name);
  const duplicate = !agent && !!slug && agents.some(item => item.id === slug);
  const nameError = duplicate ? 'An agent with this identifier already exists.' : draft.name.trim() && !agentSlug(draft.name) ? 'Use at least one letter or number in the name.' : '';
  const { models, loading, error: catalogError, retry } = useAgentModels(draft.defaultHarness, modelScope);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<unknown>();
  const [references, setReferences] = useState(agent?.references ?? []);
  const [referencesMore, setReferencesMore] = useState(!!agent?.referencesHasMore);
  const [referencesOffset, setReferencesOffset] = useState(agent?.referencesNextOffset ?? 0);
  const [referencesBusy, setReferencesBusy] = useState(false);
  const referencesController = useRef<AbortController | null>(null);
  useEffect(() => () => referencesController.current?.abort(), []);
  const selectedModel = models.find(model => model.id === draft.model);
  const efforts = selectedModel?.efforts ?? [];
  const generalReady = !!draft.name.trim() && !!slug && !nameError && !!draft.defaultHarness && !!selectedModel && (!efforts.length || efforts.includes(draft.effort));
  const valid = generalReady && !!draft.prompt.trim();
  const hasLibrary = managed || !!projectId;
  const toolCount = draft.mcpConnections.reduce((sum, item) => sum + item.tools.length, 0);
  const tabs = [
    { value: 'general', label: <><SlidersHorizontal aria-hidden="true" />General</> },
    { value: 'prompt', label: <><FileText aria-hidden="true" />Prompt</> },
    ...(hasLibrary ? [
      { value: 'skills', label: <><BookOpen aria-hidden="true" />Skills<span>{draft.skills.length}</span></> },
      { value: 'connections', label: <><Plug aria-hidden="true" /><span className="agent-editor-mcp-label">MCP<span> connections</span></span><span>{draft.mcpConnections.length}</span></> },
    ] as const : []),
    ...(references.length || referencesMore ? [{ value: 'graphs', label: <><Workflow aria-hidden="true" />Graphs</> }] as const : []),
  ] as const;

  function selectModel(modelName: string) {
    const model = models.find(item => item.id === modelName);
    if (!model) return;
    setDraft(current => ({ ...current, model: model.id,
      effort: model.efforts.includes(current.effort) ? current.effort : model.defaultEffort ?? model.efforts[0] ?? '',
    }));
  }

  return <dialog ref={dialog} className={`settings-dialog agent-definition-dialog${promptExpanded ? ' prompt-expanded' : ''}`} aria-labelledby={promptExpanded ? `${id}-prompt-label` : `${id}-title`} onCancel={event => {
    event.stopPropagation();
    if (promptExpanded || saving) event.preventDefault();
    if (promptExpanded) setPromptExpanded(false);
    else if (!saving) onClose();
  }} onClose={event => { event.stopPropagation(); onClose(); }}>
    <form className="agent-definition-form" onKeyDown={event => {
      if (event.key === 'Enter' && event.target instanceof HTMLInputElement && event.target.type === 'search') event.preventDefault();
    }} onSubmit={async event => {
      event.preventDefault();
      if (!valid || !draft.defaultHarness || saving) return;
      const finished = beginLocalActivity('Saving agent');
      setSaving(true); setSaveError(undefined);
      try { await flushDrafts(); await onSave({ ...draft, effort: efforts.length ? draft.effort : '', defaultHarness: draft.defaultHarness, name: draft.name.trim(), description: draft.description.trim() }, scope, revision); forgetDrafts(key); }
      catch (error) { setSaveError(error); }
      finally { setSaving(false); finished(); }
    }}>
      <header className="agent-editor-header">
        <h2 id={`${id}-title`}><Bot aria-hidden="true" />{agent ? 'Edit agent' : 'New agent'}</h2>
        {agent && <span title={agent.name}>{agent.name}</span>}
        <IconButton label="Close agent editor" disabled={saving} onClick={onClose}><X /></IconButton>
      </header>
      <div className="agent-editor-body" inert={saving}>
        <TabNav<EditorSection> label="Agent settings" items={tabs} value={section} onChange={setSection} />
        {section === 'general' && <div className="agent-editor-grid">
          <section className="agent-editor-group">
            <h3>Identity</h3>
            <div className="agent-editor-field">
              <label htmlFor={`${id}-name`}>Name</label>
              <Input id={`${id}-name`} required maxLength={80} value={draft.name} aria-invalid={!!nameError} aria-describedby={nameError ? `${id}-name-error` : undefined} onChange={event => setDraft(current => ({ ...current, name: event.target.value }))} />
              {nameError && <p id={`${id}-name-error`} className="form-error" role="alert">{nameError}</p>}
            </div>
            <div className="agent-editor-field"><label htmlFor={`${id}-slug`}>Identifier</label><Input id={`${id}-slug`} readOnly value={slug} /></div>
            <div className="agent-editor-field"><label htmlFor={`${id}-description`}>Description</label><Textarea id={`${id}-description`} rows={3} maxLength={240} value={draft.description} onChange={event => setDraft(current => ({ ...current, description: event.target.value }))} /></div>
            {agent?.source || (managed && !projectId) ? <div className="agent-editor-field"><strong>Scope</strong><p>{agent?.source ? agentOrigin(agent.source) : 'Global'}</p></div>
              : managed && <RadioGroup<'global' | 'project'> label="Scope" value={scope} options={[{ value: 'project', label: 'This project' }, { value: 'global', label: 'Global' }]} onChange={setScope} />}
          </section>
          <section className="agent-editor-group">
            <h3>Execution</h3>
            <RadioGroup<Harness['id']> label="Default harness" value={draft.defaultHarness} options={[
              { value: 'opencode', label: 'OpenCode', icon: <HarnessIcon harness="opencode" /> },
              { value: 'codex', label: 'Codex', icon: <HarnessIcon harness="codex" /> },
              { value: 'pi', label: 'Pi', icon: <HarnessIcon harness="pi" /> },
            ]} onChange={harness => setDraft(current => ({ ...current, defaultHarness: harness, model: '', effort: '' }))} />
            <div className="agent-editor-field">
              <label htmlFor={`${id}-model`}>Model</label>
              <SearchSelect key={draft.defaultHarness} id={`${id}-model`} label="Model" value={draft.model} disabled={!draft.defaultHarness || loading} options={models.map(model => ({ value: model.id, label: model.name, description: model.provider }))} onChange={selectModel} placeholder={!draft.defaultHarness ? 'Choose a harness first' : loading ? 'Loading models...' : 'Select model'} searchPlaceholder="Search models" emptyMessage="No models available from connected providers" />
              {catalogError && <p className="form-error" role="alert">{catalogError} <Button size="sm" onClick={retry}>Retry</Button></p>}
              {!!draft.model && !loading && !selectedModel && <p className="form-error" role="status">Model {draft.model} is unavailable in this catalog.</p>}
            </div>
            {!!efforts.length && <Slider label="Effort level" min={0} max={efforts.length - 1} value={Math.max(0, efforts.indexOf(draft.effort))} valueText={effortLabel(draft.effort)} marks={efforts.map((effort, index) => ({ value: index, label: effortLabel(effort) }))} onValueChange={index => setDraft(current => ({ ...current, effort: efforts[index] }))} />}
          </section>
        </div>}
        {section === 'prompt' && <AgentPromptEditor id={`${id}-prompt`} value={draft.prompt} expanded={promptExpanded}
          onExpandedChange={setPromptExpanded} onChange={prompt => setDraft(current => ({ ...current, prompt }))} />}
        {(section === 'skills' || section === 'connections') && <div className="agent-editor-library session-library-dialog">
          <SessionCapabilityPicker key={section} agentCategory={section} general={false} disabled={saving} harness={draft.defaultHarness}
            value={{ skills: draft.skills, mcpConnections: draft.mcpConnections }} onChange={selection => setDraft(current => ({ ...current, ...selection }))} />
        </div>}
        {section === 'graphs' && <section className="agent-editor-graphs">
          <h3>Graph references</h3>
          <ul className="agent-graph-references">{references.map(reference => <li key={`${reference.projectId}/${reference.id}`}>{reference.name} · {reference.projectName}</li>)}</ul>
          {agent?.source && <AutoPage hasMore={!!referencesMore} cursor={`${agent.source.sourceUid}/${referencesOffset}`} busy={referencesBusy} error={saveError ? String(saveError) : ''} onLoad={() => {
            if (referencesBusy) return;
            const controller = new AbortController(); referencesController.current = controller;
            setReferencesBusy(true); setSaveError(undefined);
            void getAgent(agent.source!, referencesOffset, controller.signal).then(next => {
              if (controller.signal.aborted) return;
              if (next.revision !== agent.revision) throw new Error('Agent changed. Discard changes and reload before reading more references.');
              setReferences(current => [...current, ...(next.references ?? []).filter(item => !current.some(ref => ref.projectId === item.projectId && ref.id === item.id))]);
              setReferencesMore(next.referencesHasMore); setReferencesOffset(next.referencesNextOffset ?? 0);
            }).catch(error => { if (!controller.signal.aborted) setSaveError(error); }).finally(() => { if (!controller.signal.aborted) setReferencesBusy(false); });
          }} />}
        </section>}
      </div>
      {!!saveError && <div className="agent-editor-error">
        <AgentProblemMessage error={saveError} />
        {onReload && <Button disabled={saving} onClick={() => { setSaving(true); forgetDrafts(key); void onReload().catch(setSaveError).finally(() => setSaving(false)); }}>Discard changes and reload</Button>}
      </div>}
      <footer className="agent-editor-actions">
        <div className="agent-editor-status" inert={saving}>
          {!generalReady && section !== 'general' ? <Button size="sm" variant="ghost" onClick={() => setSection('general')}>Complete General</Button>
            : !draft.prompt.trim() && section !== 'prompt' ? <Button size="sm" variant="ghost" onClick={() => setSection('prompt')}>Add prompt</Button>
            : section === 'connections' ? `${toolCount} ${toolCount === 1 ? 'tool' : 'tools'} selected` : null}
        </div>
        <Button disabled={saving} onClick={() => { forgetDrafts(key); onClose(); }}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={!valid || saving}>{saving ? 'Saving...' : agent ? 'Save changes' : 'Create agent'}</Button>
      </footer>
    </form>
  </dialog>;
}
