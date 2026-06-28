import { defineConfig } from 'tsup';

// Dual ESM + CJS output plus a separate .d.ts pass, wired to package.json
// `exports`. DB drivers are peer deps and imported lazily by the adapters, so
// they are marked external and never bundled. Output filenames are pinned to the
// exact paths the exports map references (index.js in each dir, index.d.ts).
const external = ['better-sqlite3', 'pg', 'mysql2'];

export default defineConfig([
  {
    entry: { index: 'src/index.ts' },
    format: ['esm'],
    outDir: 'dist/esm',
    target: 'node18',
    clean: true,
    external,
    loader: { '.json': 'json' },
    outExtension: () => ({ js: '.js' }),
  },
  {
    entry: { index: 'src/index.ts' },
    format: ['cjs'],
    outDir: 'dist/cjs',
    target: 'node18',
    external,
    loader: { '.json': 'json' },
    outExtension: () => ({ js: '.js' }),
    // The package is "type": "module", so a bare dist/cjs/index.js would be parsed
    // as ESM and break require(). Drop a scoped package.json marking this subtree
    // as CommonJS so Node treats the .js files here as CJS.
    onSuccess: async () => {
      const { writeFileSync, mkdirSync } = await import('node:fs');
      mkdirSync('dist/cjs', { recursive: true });
      writeFileSync('dist/cjs/package.json', '{\n  "type": "commonjs"\n}\n');
    },
  },
  {
    entry: { index: 'src/index.ts' },
    format: ['esm'],
    dts: { only: true },
    outDir: 'dist/types',
    outExtension: () => ({ dts: '.d.ts' }),
  },
]);
