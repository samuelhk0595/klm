import React from 'react';
import { createRoot } from 'react-dom/client';
import { ProjectSettingsDialog } from '../clients/desktop/src/features/projects/ProjectSettingsDialog';
import '../clients/desktop/src/design-system/tokens.css';
import '../clients/desktop/src/design-system/styles.css';
import '../clients/desktop/src/styles.css';

function Fixture() {
  const [open, setOpen] = React.useState(true);
  return <><button onClick={() => setOpen(true)}>Open settings</button>{open && <ProjectSettingsDialog project={{ id: 'project', name: 'Fixture', folder: 'disposable', icon: '' } as any} sessions={[]} onSave={async () => null} onRemove={async () => null} onClose={() => setOpen(false)} onOpenSession={() => {}} tasks={{} as any} />}</>;
}
createRoot(document.getElementById('root')!).render(<Fixture />);
