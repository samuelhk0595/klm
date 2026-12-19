import { useLayoutEffect, useRef, useState } from 'react';
import { Maximize2, Minimize2 } from 'lucide-react';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Button } from '../../design-system/Button';
import { Textarea } from '../../design-system/Textarea';
import './agent-prompt.css';

export function AgentPromptEditor({ id, value, expanded, onExpandedChange, onChange }: {
  id: string;
  value: string;
  expanded: boolean;
  onExpandedChange: (expanded: boolean) => void;
  onChange: (value: string) => void;
}) {
  const [preview, setPreview] = useState(false);
  const editor = useRef<HTMLDivElement>(null);
  const wasExpanded = useRef(false);

  // Keep one textarea mounted so resizing and preview preserve the selection and undo stack.
  useLayoutEffect(() => {
    const input = editor.current?.querySelector('textarea');
    if (!input || !expanded || preview || CSS.supports('field-sizing', 'content')) return;
    const resize = () => {
      const scroller = input.parentElement!;
      const top = scroller.scrollTop;
      input.style.height = 'auto';
      input.style.height = `${input.scrollHeight + input.offsetHeight - input.clientHeight}px`;
      scroller.scrollTop = top;
    };
    resize();
    input.addEventListener('input', resize);
    window.addEventListener('resize', resize);
    return () => {
      input.removeEventListener('input', resize);
      window.removeEventListener('resize', resize);
      input.style.removeProperty('height');
    };
  }, [expanded, preview]);

  useLayoutEffect(() => {
    if (expanded || wasExpanded.current) {
      editor.current?.querySelector<HTMLElement>(preview ? '.markdown-body' : 'textarea')?.focus();
    }
    wasExpanded.current = expanded;
  }, [expanded, preview]);

  return <div ref={editor} className="agent-editor-prompt">
    <div className="agent-prompt-toolbar">
      <label id={`${id}-label`} htmlFor={id}>Prompt</label>
      <div role="group" aria-label="Prompt editing mode">
        <Button size="sm" variant="ghost" aria-pressed={!preview} onClick={() => setPreview(false)}>Write</Button>
        <Button size="sm" variant="ghost" aria-pressed={preview} onClick={() => setPreview(true)}>Preview</Button>
      </div>
      <Button size="sm" variant="ghost" aria-label={expanded ? 'Collapse prompt editor' : 'Expand prompt editor'} aria-expanded={expanded} onClick={() => onExpandedChange(!expanded)}>
        {expanded ? <Minimize2 aria-hidden="true" /> : <Maximize2 aria-hidden="true" />}
        <span>{expanded ? 'Collapse' : 'Expand'}</span>
      </Button>
    </div>
    <div className="agent-prompt-canvas">
      <Textarea id={id} className="agent-prompt-page" required hidden={preview} value={value} onChange={event => onChange(event.target.value)} />
      {preview && <div className="agent-prompt-page markdown-body" role="region" aria-label="Prompt Markdown preview" tabIndex={0}>
        {value.trim() ? <Markdown remarkPlugins={[remarkGfm]} components={{
          img: ({ alt }) => <span>{alt}</span>,
          a: ({ children }) => <span>{children}</span>,
          table: ({ children }) => <div className="markdown-table"><table>{children}</table></div>,
        }}>{value}</Markdown> : <p className="muted">Nothing to preview yet.</p>}
      </div>}
    </div>
  </div>;
}
