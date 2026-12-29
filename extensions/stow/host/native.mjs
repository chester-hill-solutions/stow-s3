import { generateOpaqueToken, hashOpaqueToken } from '@chester-hill-solutions/auth';
import { draftEditor } from './editor.mjs';
import { execFile } from 'node:child_process';
import { createHash } from 'node:crypto';
import { promisify } from 'node:util';
import { requireAccess } from './access.mjs';

const run = promisify(execFile);
const maxTextBytes = 65536;
const canonical = (path) =>
  typeof path === 'string' &&
  path.length <= 2048 &&
  !/[\\\x00-\x1f\x7f]/.test(path) &&
  path.split('/').every((part) => part && part !== '.' && part !== '..');
const inside = (dir, path) => canonical(path) && (dir === '.' || path.startsWith(dir + '/'));

// Resolve looks up the original key. A draft carrying that key may have
// different bytes, so only confirm the edit against its retained digest.
function saveOutcome(result, path, text) {
  if (result.outcome === 'committed') {
    if (result.path !== path || !result.committed) return { outcome: 'unknown' };
    if (text !== undefined && result.sha256 !== createHash('sha256').update(text).digest('hex'))
      return { outcome: 'unknown' };
  }
  return { outcome: result.outcome ?? 'unknown' };
}

export async function native(binary, registry, workspace) {
  const options = { timeout: 15000, maxBuffer: 2 ** 20 };
  const listing = await run(binary, ['workspace', 'list', '--registry-dir', registry], options);
  const row = JSON.parse(listing.stdout).results.find((item) => item.id === workspace && item.readable);
  requireAccess(row, 'Select a registered, readable workspace.');
  const prefix = `stow://workspaces/${workspace}/`;
  const rootUri = (dir) => `${prefix}tree-pages/v1/${Buffer.from(dir).toString('base64url')}`;

  function argumentsFor(dir, editing) {
    const flags = editing
      ? ['--workspace-edit', '--write-root', dir, '--coordination', 'host_quiesced']
      : ['--resources-only'];
    return [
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
  }

  async function readResource(dir, uri) {
    const child = run(binary, argumentsFor(dir, false), options);
    child.child.stdin.on('error', () => {});
    child.child.stdin.end(JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'resources/read', params: { uri } }) + '\n');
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
    const result = await readResource(dir, uri);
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

  // The native workspace admits one editor. The host serializes POSTs; the
  // live draft map owns the editor between requests, never across scopes.
  let active;
  function editorFor(dir) {
    requireAccess(!active || active.dir === dir, 'Finish open drafts in the other directory first.');
    if (!active) {
      const editor = draftEditor(binary, argumentsFor(dir, true), options, () => {
        if (active?.editor === editor) active = undefined;
      });
      active = { dir, editor, drafts: new Map() };
    }
    return active;
  }

  async function release(owner, observation) {
    if (!owner.drafts.size) return owner.editor.close();
    if (!observation) return;
    try {
      await owner.editor.call('release_observation', { observation_token: observation }, new AbortController().signal);
    } catch {
      // A broken transport invalidates all its observations. Keep the known
      // save outcome even if the subsequent release lost its reply.
      await owner.editor.close();
    }
  }

  async function closeDrafts(keep) {
    const owner = active;
    if (!owner) return;
    if (!keep) return owner.editor.close();
    for (const [token, draft] of owner.drafts) {
      if (keep(draft.session, owner.dir)) continue;
      owner.drafts.delete(token);
      await release(owner, draft.observation);
    }
  }

  async function edit({ op, dir, path, token, key, text }, session, signal) {
    requireAccess(session && canonical(dir) && inside(dir, path) && typeof key === 'string' && /^[\w-]{36}$/.test(key));
    if (op === 'save' || text !== undefined)
      requireAccess(
        typeof text === 'string' && Buffer.byteLength(text) <= maxTextBytes,
        'Select a text file up to 64 KiB.',
      );
    if (op === 'save' || op === 'discard') {
      requireAccess(typeof token === 'string' && token);
      const owner = active;
      const handle = hashOpaqueToken(token);
      const draft = owner?.drafts.get(handle);
      if (!draft || owner.dir !== dir || draft.session !== session || draft.path !== path || draft.key !== key)
        return { outcome: 'invalid_observation' };
      owner.drafts.delete(handle);
      try {
        if (op === 'discard') return { outcome: 'discarded' };
        const result = await owner.editor.call('save', {
          path, request_key: key, observation_token: draft.observation,
          data_base64: Buffer.from(text).toString('base64'),
        }, signal);
        return saveOutcome(result, path, text);
      } finally {
        await release(owner, draft.observation);
      }
    }

    requireAccess(op === 'observe' || op === 'resolve');
    const owner = editorFor(dir);
    if (op === 'resolve') {
      try {
        const result = await owner.editor.call('resolve_save', { path, request_key: key }, signal);
        return saveOutcome(result, path, text);
      } finally {
        if (!owner.drafts.size) await owner.editor.close();
      }
    }

    requireAccess(owner.drafts.size < 16, 'Too many open drafts.');
    let observation;
    try {
      const result = await owner.editor.call('read_for_save', { path }, signal);
      observation = result.observation_token;
      // MCP omits the optional text preview at exactly 64 KiB. Use the
      // observed bytes throughout and reject lossy UTF-8 conversion.
      const bytes = Buffer.from(result.data_base64 ?? '', 'base64');
      const content = bytes.toString('utf8');
      requireAccess(
        result.outcome === 'observed' && !result.absent && result.path === path &&
          typeof observation === 'string' && observation &&
          bytes.length <= maxTextBytes && !content.includes('\0') &&
          Buffer.from(content).toString('base64') === result.data_base64,
        'This file cannot be edited here.',
      );
      owner.editor.expireAt(result.expires_at);
      const handle = generateOpaqueToken();
      owner.drafts.set(hashOpaqueToken(handle), { session, path, key, observation });
      return { token: handle, text: content };
    } catch (error) {
      await release(owner, observation);
      throw error;
    }
  }
  return { read, edit, closeDrafts, root: row.dir, workspace };
}
