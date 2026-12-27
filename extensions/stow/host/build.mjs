import { build } from 'esbuild';
import { createRequire } from 'node:module';
import { resolve } from 'node:path';
import { mkdirSync } from 'node:fs';

// Match Explorer's sibling-source workflow. Only the two built files and Bun are needed on the host.
export async function buildHost(root, page, hash) {
  const packages = resolve(root, '../../../chester-hill-solutions/packages');
  const auth = createRequire(resolve(packages, 'auth-d1/package.json'));
  const alias = { 'drizzle-orm/bun-sqlite': auth.resolve('drizzle-orm/bun-sqlite') };
  for (const name of ['auth', 'auth-d1', 'validation', 'security-headers']) {
    alias[`@chester-hill-solutions/${name}`] = resolve(packages, name, 'src');
  }
  mkdirSync(resolve(root, '../../bin'), { recursive: true });
  await build({
    absWorkingDir: root,
    entryPoints: ['host/server.mjs'],
    platform: 'node',
    target: 'es2022',
    format: 'esm',
    alias,
    bundle: true,
    external: ['bun:sqlite'],
    outfile: '../../bin/stow-host.mjs',
    define: { HOST_HTML: JSON.stringify(page), HOST_SHA: JSON.stringify(hash) },
  });
}
