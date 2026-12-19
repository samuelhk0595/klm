import { useEffect, useRef, useState } from 'react';
import { AlertCircle, BookOpen, LockKeyhole, X } from 'lucide-react';
import { Button, IconButton } from '../../design-system/Button';
import { EngineRequestError, request, type Session } from '../../engine';
import { capabilityPath, emptySelection, selectionKey, selectionOf, type ConversationCapabilities } from './api';
import { SessionCapabilityPicker } from './SessionCapabilityPicker';
import './session-library.css';
import { bindDraftDiscard, flushDrafts, hasEngineDraft, useEngineDraft } from '../drafts/draftStore';
import { IS_DESKTOP } from '../../platform';
import { beginLocalActivity } from '../engines/localActivities';
import { editableAgentSession } from '../agents/binding';
import { SessionAgentDialog } from '../agents/SessionAgentDialog';

export function SessionLibraryDialog({ session, onClose }: { session: Session; onClose: () => void }) {
  if (editableAgentSession(session)) return <SessionAgentDialog session={session} onClose={onClose} libraryOnly />;
  return <UnboundSessionLibraryDialog session={session} onClose={onClose} />;
}
function UnboundSessionLibraryDialog({ session, onClose }: { session: Session; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const key = `form.sessionLibrary:${session.id}`;
  const forgetDrafts = bindDraftDiscard();
  const [state, setState] = useEngineDraft<ConversationCapabilities | undefined>(`${key}.base`, undefined);
  const [draft, setDraft] = useEngineDraft(`${key}.selection`, emptySelection);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState(false);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [confirmation, setConfirmation] = useState<'close' | 'reload' | null>(null);
  const locked = false;
  const dirty = !!state && selectionKey(draft) !== selectionKey(state.desired);
  const pending = !!state && (!state.applied || selectionKey(state.desired) !== selectionKey(state.applied.selection));
  const displayed = locked && state?.applied ? selectionOf(state.applied.selection) : draft;
  const toolCount = displayed.mcpConnections.reduce((total, connection) => total + connection.tools.length, 0);

  useEffect(() => {
    const element = dialog.current;
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (element && !element.open) element.showModal();
    return () => { queueMicrotask(() => { if (!element?.isConnected && previous?.isConnected) previous.focus(); }); };
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true); setError(''); setConflict(false);
    request<ConversationCapabilities>(capabilityPath(session.id), 'GET', undefined, 15000, controller.signal).then(value => {
      if (controller.signal.aborted) return;
      // Desktop also retains clean drafts when the dialog is closed with X or Escape.
      const restored = dirty && hasEngineDraft(`${key}.base`) && hasEngineDraft(`${key}.selection`);
      if (restored && selectionKey(draft) !== selectionKey(value.desired) && selectionKey(state?.desired) !== selectionKey(value.desired)) {
        setConflict(true);
        setError('The saved selection changed. Reload to review the latest selection.');
        return;
      }
      setState(value);
      if (!restored) setDraft(selectionOf(value.desired));
    }, reason => {
      if (!controller.signal.aborted) setError(reason instanceof Error ? reason.message : 'Could not load selection.');
    }).finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [session.id, attempt]);
  useEffect(() => {
    if (!confirmation) return;
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    dialog.current?.querySelector<HTMLButtonElement>('.session-library-confirmation button')?.focus();
    return () => { if (previous?.isConnected) previous.focus(); };
  }, [confirmation]);

  function close(preserve = false) {
    if (saving) return;
    if (!dirty) { forgetDrafts(key); onClose(); return; }
    if (IS_DESKTOP && preserve) { onClose(); return; }
    setConfirmation('close');
  }
  function reload() {
    if (saving) return;
    if (dirty) setConfirmation('reload');
    else { forgetDrafts(key); setAttempt(n => n + 1); }
  }
  async function save() {
    if (!state || loading || saving || locked || conflict || !dirty) return;
    const finished = beginLocalActivity('Saving session Library');
    setSaving(true); setError('');
    try {
      await flushDrafts();
      const path = capabilityPath(session.id);
      const update = (revision: ConversationCapabilities['revision']) => request<ConversationCapabilities>(path, 'PATCH', { revision, selection: draft });
      try {
        await update(state.revision);
      } catch (reason) {
        if (!(reason instanceof EngineRequestError) || reason.status !== 409) throw reason;
        const latest = await request<ConversationCapabilities>(path);
        if (latest.revision === state.revision) throw reason;
        const saved = selectionKey(latest.desired);
        if (saved !== selectionKey(draft)) {
          // Retry once only when the revision advanced without changing the user's base.
          if (saved !== selectionKey(state.desired)) { setConflict(true); throw reason; }
          await update(latest.revision);
        }
      }
      forgetDrafts(key); onClose();
    } catch (reason) { setError(reason instanceof Error ? reason.message : 'Could not save selection.'); }
    finally { setSaving(false); finished(); }
  }

  return <dialog ref={dialog} className="settings-dialog session-library-dialog" aria-labelledby="session-library-title" aria-describedby="session-library-session" onCancel={event => { event.preventDefault(); close(true); }} onClose={onClose}>
    <header className="session-library-heading"><div><h2 id="session-library-title"><BookOpen aria-hidden="true" />Session Library</h2><p id="session-library-session">{session.title}</p></div><IconButton label="Close Library" disabled={saving} onClick={() => close(true)}><X /></IconButton></header>
    {error && <div className="session-library-error" role="alert"><AlertCircle aria-hidden="true" /><p>{error}</p><Button size="sm" disabled={saving || loading} onClick={reload}>Reload selection</Button></div>}
    {locked && <div className="session-library-lock" role="status"><LockKeyhole aria-hidden="true" /><p>Read-only during this automation run.</p></div>}
    {!!state?.applied?.diagnostics?.length && <details className="session-library-diagnostics"><summary>Current turn notices <span>{state.applied.diagnostics.length}</span></summary><div>{state.applied.diagnostics.map(message => <p key={message}>{message}</p>)}</div></details>}
    <SessionCapabilityPicker value={displayed} onChange={setDraft} harness={session.harness} general={session.role === 'general_agent'} disabled={!state || loading || saving || locked} />
    <footer className="session-library-footer">
      {confirmation ? <div className="session-library-confirmation" role="alert"><div><strong>{confirmation === 'close' ? 'Discard unsaved changes?' : 'Reload the saved selection?'}</strong><p>Your changes in this dialog will be discarded.</p></div><div><Button onClick={() => setConfirmation(null)}>Keep editing</Button><Button variant="danger-soft" onClick={() => { forgetDrafts(key); if (confirmation === 'close') onClose(); else { setConfirmation(null); setAttempt(n => n + 1); } }}>{confirmation === 'close' ? 'Discard changes' : 'Reload selection'}</Button></div></div> : <>
        <div className="session-library-summary"><strong>{loading ? 'Loading selection…' : !state ? 'Selection unavailable' : `${displayed.skills.length} ${displayed.skills.length === 1 ? 'skill' : 'skills'} · ${displayed.mcpConnections.length} ${displayed.mcpConnections.length === 1 ? 'connection' : 'connections'} · ${toolCount} ${toolCount === 1 ? 'tool' : 'tools'}`}</strong>{state && <span aria-live="polite">{locked ? 'Current automation selection' : dirty ? 'Unsaved changes · Applies next turn' : pending ? 'Saved selection · Applies next turn' : 'Selection up to date'}</span>}</div>
        <div className="session-library-actions"><Button disabled={saving} onClick={() => close()}>{dirty ? 'Cancel' : 'Close'}</Button>{!locked && <Button variant="primary" disabled={!state || loading || saving || conflict || !dirty} onClick={() => void save()}>{saving ? 'Saving…' : 'Save selection'}</Button>}</div>
      </>}
    </footer>
  </dialog>;
}
