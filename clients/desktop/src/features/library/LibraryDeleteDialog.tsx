import { useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Button } from '../../design-system/Button';
import { request } from '../../engine';
import { AutoPage } from '../pagination/AutoPage';
import type { DeletionPreview } from './api';

export type DeletionTarget = { kind: 'skills' | 'mcp'; id: string; name: string; revision?: string };

export function LibraryDeleteDialog({ target, onClose, onRefresh, onDeleted }: {
  target: DeletionTarget; onClose: () => void; onRefresh: () => void; onDeleted: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId();
  const [preview, setPreview] = useState<DeletionPreview>();
  const [error, setError] = useState('');
  const [deleting, setDeleting] = useState(false);
  const [offset, setOffset] = useState(0);
  const path = `/api/library/${target.kind}/${encodeURIComponent(target.id)}`;
  const noun = target.kind === 'mcp' ? 'connection' : 'skill';

  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    request<DeletionPreview>(`${path}/deletion?limit=25&offset=${offset}`, 'GET', undefined, 30000, controller.signal).then(page => {
      if (controller.signal.aborted) return;
      if (!page.revision || (target.revision && target.revision !== page.itemRevision)) {
        throw new Error('This item changed. Close this dialog and review the updated Library.');
      }
      if (page.hasMore && (page.nextOffset ?? 0) <= offset) throw new Error('Could not load all references.');
      if (offset && page.revision !== preview?.revision) throw new Error('References changed. Review the deletion again.');
      setPreview({ ...page, references: [...(preview?.references ?? []), ...page.references] });
    }).catch(reason => {
      if (!controller.signal.aborted) setError(reason instanceof Error ? reason.message : 'Could not check references.');
    });
    return () => controller.abort();
  }, [path, target.revision, offset]);

  async function remove() {
    if (!preview || error || deleting || preview.hasMore) return;
    setDeleting(true);
    try {
      const result = await request<{ removed: boolean }>(path, 'DELETE', { revision: preview.revision });
      if (!result.removed) throw new Error('Deletion could not be confirmed. Refresh Library.');
      onDeleted();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : 'Could not confirm deletion. Refresh Library.');
      setDeleting(false);
    }
  }

  function cancel() {
    if (deleting) return;
    if (error) onRefresh();
    onClose();
  }

  return createPortal(<dialog ref={dialog} className="settings-dialog library-delete-dialog" aria-labelledby={title}
    onCancel={event => { event.stopPropagation(); event.preventDefault(); cancel(); }} onClose={event => event.stopPropagation()}>
    <h2 id={title}>Delete {noun} “{target.name}”?</h2>
    <p>This removes the {noun} from Library and saved selections. Active turns and captured runs keep their snapshots.</p>
    {preview ? <>
      <strong>{preview.references.length ? `References (${preview.total ?? preview.references.length})` : 'No saved references.'}</strong>
      <div className="library-delete-references">
        <ul>{preview.references.map(ref => <li key={`${ref.kind}/${ref.projectId}/${ref.id}`}>
          {ref.title} · {ref.kind.replaceAll('_', ' ')}{ref.kind.startsWith('captured_') && ' (preserved)'}
        </li>)}</ul>
        {!error && preview.hasMore && <AutoPage hasMore cursor={preview.nextOffset!} busy={offset === preview.nextOffset} onLoad={() => setOffset(preview.nextOffset!)} />}
      </div>
      {preview.hasMore && !error && <p className="muted">Scroll to review all references before deleting.</p>}
    </> : !error && <p role="status">Checking references…</p>}
    {error && <p className="form-error" role="alert">{error}</p>}
    <div className="dialog-actions">
      <Button disabled={deleting} onClick={cancel}>{error ? 'Close and refresh' : 'Cancel'}</Button>
      <Button variant="danger-soft" disabled={!preview || !!preview.hasMore || !!error || deleting} onClick={() => void remove()}>
        {deleting ? 'Deleting…' : `Delete ${noun}`}
      </Button>
    </div>
  </dialog>, document.body);
}
