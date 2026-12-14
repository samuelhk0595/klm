import { fileURLToPath } from 'node:url';
const modules = fileURLToPath(new URL('../clients/desktop/node_modules/', import.meta.url));
export default { esbuild: { jsx: 'automatic' }, resolve: { alias: [
  { find: /^react\/(.*)$/, replacement: modules + 'react/$1' },
  { find: 'react', replacement: modules + 'react/index.js' },
  { find: /^react-dom\/(.*)$/, replacement: modules + 'react-dom/$1' },
  { find: 'react-dom', replacement: modules + 'react-dom/index.js' },
] } };
