import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { requireAccess } from './access.mjs';

const run = promisify(execFile);
const canonical = (path) =>
  typeof path === 'string' &&
  path.length <= 2048 &&
  !/[\\\x00-\x1f\x7f]/.test(path) &&
  path.split('/').every((part) => part && part !== '.' && part !== '..');
const inside = (dir, path) => canonical(path) && (dir === '.' || path.startsWith(dir + '/'));

export async function native(binary, registry, workspace) {
  const options = { timeout: 15000, maxBuffer: 2 ** 20 };
  const listing = await run(binary, ['workspace', 'list', '--registry-dir', registry], options);
  const row = JSON.parse(listing.stdout).results.find((item) => item.id === workspace && item.readable);
  requireAccess(row, 'Select a registered, readable workspace.');
  const prefix = `stow://workspaces/${workspace}/`;
  const rootUri = (dir) => `${prefix}tree-pages/v1/${Buffer.from(dir).toString('base64url')}`;

  async function rpc(dir, method, params) {
    const flags =
      method === 'resources/read'
        ? ['--resources-only']
        : ['--workspace-edit', '--write-root', dir, '--coordination', 'host_quiesced'];
    const args = [
      'mcp',
      '--timeout',
      '10s',
      '--registry-dir',
      registry,
      '--workspace-id',
      workspace,
      '--workspace-files',
      '--read-root',
      dir,
      ...flags,
    ];
    const child = run(binary, args, options);
    child.child.stdin.on('error', () => {});
    child.child.stdin.end(JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }) + '\n');
    const { result } = JSON.parse((await child).stdout);
    requireAccess(result);
    return result;
  }

  async function read(dir, uri = rootUri(dir)) {
    requireAccess(dir === '.' || canonical(dir));
    requireAccess(typeof uri === 'string' && uri.startsWith(prefix));
    const match = /^(files|tree-pages\/v1)\/([\w-]+)(?:\/([\w-]+))?$/.exec(uri.slice(prefix.length));
    requireAccess(match && uri.length < 8192);
    const path = Buffer.from(match[2], 'base64url').toString();
    const folder = match[1] !== 'files';
    requireAccess(
      Buffer.from(path).toString('base64url') === match[2] && ((folder && path === dir) || inside(dir, path)),
    );
    const result = await rpc(dir, 'resources/read', { uri });
    const content = result.contents[0];
    requireAccess(content.uri === uri);
    if (folder) {
      const page = JSON.parse(content.text);
      requireAccess(
        page.path === path &&
          page.workspace_id === workspace &&
          page.entries.every((entry) => inside(dir, entry.path)),
      );
    }
    return result;
  }

  async function edit({ op, dir, path, token, key, text }) {
    requireAccess(canonical(dir) && inside(dir, path) && typeof key === 'string' && /^[\w-]{36}$/.test(key));
    let name, args;
    if (op === 'observe') {
      name = 'read_for_save';
      args = { path };
    } else if (op === 'resolve') {
      name = 'resolve_save';
      args = { path, request_key: key };
    } else {
      requireAccess(
        op === 'save' &&
          typeof token === 'string' &&
          token &&
          typeof text === 'string' &&
          Buffer.byteLength(text) <= 65536,
        'Select a text file up to 64 KiB.',
      );
      name = 'save';
      args = {
        path,
        request_key: key,
        observation_token: token,
        data_base64: Buffer.from(text).toString('base64'),
      };
    }
    const reply = await rpc(dir, 'tools/call', { name: `stow_workspace_file_${name}`, arguments: args });
    const result = reply.structuredContent;
    if (op === 'observe') {
      requireAccess(
        result?.outcome === 'observed' &&
          !result.absent &&
          typeof result.text === 'string' &&
          !result.text.includes('\0'),
        'This file cannot be edited here.',
      );
      return { token: result.observation_token, text: result.text };
    }
    return { outcome: result?.outcome ?? 'unknown' };
  }
  return { read, edit, root: row.dir, workspace };
}
