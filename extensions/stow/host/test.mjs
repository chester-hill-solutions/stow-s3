import assert from 'node:assert/strict';
import { test } from 'node:test';
import { execFileSync, spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { createServer } from 'node:net';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright-core';

const host = fileURLToPath(new URL('../../../bin/stow-host.mjs', import.meta.url));
const binary = process.env.STOW_BLOOD_APP ?? fileURLToPath(new URL('../../../bin/stow-s3', import.meta.url));
const admin = 'admin@example.org',
  alice = 'alice@example.org',
  bob = 'bob@example.org';
const password = randomUUID();
const chrome = [
  process.env.CHROME_BIN,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
].find((p) => p && existsSync(p));

async function setup(t, editing = true) {
  const tmp = mkdtempSync(join(tmpdir(), 'stow-shares-'));
  const root = join(tmp, 'files');
  const task = join(tmp, 'task.json');
  const registry = join(tmp, 'registry');
  let server;
  async function stop() {
    if (server && server.exitCode === null && !server.signalCode) {
      server.kill();
      await once(server, 'exit');
    }
  }
  t.after(async () => {
    await stop();
    rmSync(tmp, { recursive: true, force: true });
  });
  writeFileSync(task, JSON.stringify({ version: 1, root, registry_dir: registry, inputs: [] }));
  const workspace = JSON.parse(
    execFileSync(binary, ['workspace', 'prepare', '--manifest', task]),
  ).workspace_id;
  for (const dir of ['reports', 'reports/team', 'reports-old', 'finance']) {
    mkdirSync(join(root, dir));
    writeFileSync(join(root, dir, 'notes.txt'), `Notes for ${dir}`);
  }
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const port = String(socket.address().port);
  socket.close();
  await once(socket, 'close');
  const origin = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    STOW_BIN: binary,
    STOW_ORIGIN: origin,
    STOW_PORT: port,
    STOW_REGISTRY: registry,
    STOW_STATE: join(tmp, 'access'),
    STOW_WORKSPACE: workspace,
    STOW_COORDINATION: editing ? 'host_quiesced' : '',
  };
  execFileSync('bun', [host, '--init', admin], { env, input: password });
  async function start() {
    server = spawn('bun', [host], { env, stdio: ['ignore', 'pipe', 'inherit'] });
    const ready = await Promise.race([once(server.stdout, 'data'), once(server, 'exit')]);
    assert.match(String(ready[0]), /Stow Explorer listening/);
  }
  await start();
  function client() {
    let cookie = '';
    return async (op, params = {}, status = 200) => {
      const response = await fetch(origin, {
        method: 'POST',
        headers: { origin, cookie, 'content-type': 'application/json' },
        body: JSON.stringify({ op, ...params }),
      });
      const setCookie = response.headers.get('set-cookie');
      if (setCookie) {
        assert.match(setCookie, /HttpOnly/i);
        cookie = setCookie.split(';')[0];
      }
      const data = await response.json();
      assert.equal(response.status, status, `${op}: ${response.status} ${data.error ?? ''}`);
      return data;
    };
  }
  return {
    root,
    env,
    origin,
    client,
    workspace,
    restart: async () => {
      await stop();
      await start();
    },
  };
}

test('read-only host, expiry, additional grants and account sign-out', async (t) => {
  const { client, env, origin } = await setup(t, false);
  const owner = client(),
    member = client();
  await owner('login', { email: admin, password });
  const invitation = { email: alice, dir: 'reports/team', role: 'reader' };
  assert.equal((await owner('profile')).editing, false);
  await owner('invite', { ...invitation, role: 'editor' }, 403);
  await owner('invite', { ...invitation, role: 'admin' }, 403);
  await owner('invite', { ...invitation, dir: '.' }, 403);
  const expired = await owner('invite', invitation);
  execFileSync('bun', [
    '-e',
    `import { Database } from 'bun:sqlite';
    const db=new Database(process.argv[1]);
    db.run("UPDATE workspace_invitation SET expires_at=0 WHERE status='pending'"); db.close();`,
    join(env.STOW_STATE, 'accounts.sqlite'),
  ]);
  await member('login', { ...expired, password }, 403);
  assert.equal((await owner('profile')).user.pending.length, 0);
  const valid = await owner('invite', invitation);
  await member('login', { ...valid, password });
  const finance = await owner('invite', { ...invitation, dir: 'finance' });
  await member('login', { ...finance, password: randomUUID() }, 403);
  await member('login', { ...finance, password });
  assert.deepEqual(
    (await member('profile')).user.folders.map((f) => f.dir),
    ['finance', 'reports/team'],
  );
  await member('read', { dir: 'reports' }, 403);
  await member('logout');
  await member('read', { dir: 'finance' }, 401);
  assert.equal((await fetch(origin)).headers.get('cache-control'), 'no-store');
  assert.throws(
    () =>
      execFileSync('bun', [host], {
        env: { ...env, STOW_ORIGIN: 'https://another.example.org' },
        stdio: 'pipe',
      }),
    /different origin/,
  );
});
test('persistent directory roles, single-use invitations, scoped files and live permission changes', async (t) => {
  const { client, restart, workspace, root } = await setup(t);
  const owner = client(),
    reader = client(),
    other = client();
  await owner('login', { email: admin, password });
  const dir = 'reports',
    path = 'reports/notes.txt';
  const grant = { email: alice, dir, role: 'reader' };
  const uri = (p) => `stow://workspaces/${workspace}/files/${Buffer.from(p).toString('base64url')}`;
  const pending = await owner('invite', grant);
  await owner('cancel', { dir, id: pending.invite });
  await reader('login', { ...pending, password }, 403);
  const first = await owner('invite', grant);
  const current = await owner('invite', grant);
  await reader('login', { ...first, password }, 403);
  await reader('login', { ...current, email: bob, password }, 403);
  await reader('login', { ...current, password });
  await other('login', { ...current, password }, 403);
  const second = await owner('invite', { dir: 'finance', role: 'editor', email: bob });
  await other('login', { ...second, password });
  const { user } = await reader('profile');
  assert.deepEqual(user.folders, [{ dir, role: 'reader' }]);
  assert.equal(user.members, undefined);
  await reader('invite', grant, 403);
  await reader('read', { dir: 'finance' }, 403);
  await other('read', { dir }, 403);
  await reader('read', { dir, uri: uri('reports-old/notes.txt') }, 403);
  await reader('read', { dir, uri: uri('finance/notes.txt') }, 403);
  await reader('read', { dir, uri: `stow://workspaces/${workspace}/checkpoints/cp_1/v1` }, 403);
  assert.equal(
    (await reader('read', { dir, uri: uri('reports/team/notes.txt') })).contents[0].text,
    'Notes for reports/team',
  );
  const key = randomUUID();
  await reader('observe', { dir, path, key }, 403);
  const id = (await owner('profile')).user.members.find((m) => m.email === alice).id;
  await owner('role', { id, role: 'editor' });
  await restart();
  const draft = await reader('observe', { dir, path, key });
  const save = { key, path, dir, token: draft.token, text: 'Edited by Alice' };
  assert.equal((await reader('save', save)).outcome, 'committed');
  assert.equal((await reader('resolve', { dir, path, key })).outcome, 'committed');
  assert.equal(readFileSync(join(root, path), 'utf8'), save.text);
  const next = await reader('observe', { dir, path, key: randomUUID() });
  writeFileSync(join(root, path), 'Concurrent change');
  assert.equal(
    (await reader('save', { ...save, token: next.token, key: randomUUID() })).outcome,
    'not_committed',
  );
  assert.equal(readFileSync(join(root, path), 'utf8'), 'Concurrent change');
  await owner('role', { id, role: 'reader' });
  await reader('save', save, 403);
  await owner('revoke', { id });
  await reader('read', { dir }, 401);
  await reader('login', { email: alice, password });
  await reader('read', { dir }, 403);
  await other('read', { dir: 'finance' });
});

test(
  'Chrome: invite, accept, download, edit and revoke in separate profiles',
  { timeout: 90000 },
  async (t) => {
    assert.ok(chrome, 'Set CHROME_BIN for the hosted browser profile.');
    const { origin, root } = await setup(t);
    const browser = await chromium.launch({ executablePath: chrome });
    t.after(() => browser.close());
    const owner = await browser.newPage({ viewport: { width: 1280, height: 850 } });
    const guest = await browser.newPage({ viewport: { width: 375, height: 812 } });
    for (const page of [owner, guest]) {
      page.setDefaultTimeout(10000);
      page.on('pageerror', (err) => t.diagnostic(err.message));
    }
    const button = (page, name) => page.getByRole('button', { name, exact: true });
    const login = async (page, email) => {
      await page.getByLabel('Email', { exact: true }).fill(email);
      await page.getByLabel(/^Password/).fill(password);
      await page.locator('button[type=submit]').click();
    };
    await owner.goto(origin);
    await login(owner, admin);
    await button(owner, 'reports').click();
    await button(owner, 'Share folder').click();
    await owner.getByLabel('Recipient email').fill(alice);
    await button(owner, 'Create invitation').click();
    const link = await owner.locator('.delivery code').innerText();
    assert.equal(new URL(link).origin, origin);
    await guest.goto(link);
    await login(guest, alice);
    await button(guest, 'notes.txt').click();
    await guest.getByText('Notes for reports', { exact: true }).waitFor();
    assert.equal(guest.url(), origin + '/');
    assert.equal(await button(guest, 'Edit text').count(), 0);
    assert.equal(await button(guest, 'finance').count(), 0);
    const download = guest.waitForEvent('download');
    await button(guest, 'Download').click();
    assert.equal(readFileSync(await (await download).path(), 'utf8'), 'Notes for reports');
    await button(owner, 'Refresh access').click();
    await owner.getByLabel(/^Role for alice/).waitFor();
    const shot = async (page, name) => {
      if (process.env.EXPLORER_SHOTS)
        await page.screenshot({
          path: join(process.env.EXPLORER_SHOTS, 'host-' + name + '.png'),
          fullPage: true,
          animations: 'disabled',
        });
    };
    assert.equal(await owner.locator('.delivery').count(), 0);
    await shot(owner, 'access');
    await shot(guest, 'reader');
    await owner.getByLabel(/^Role for alice/).selectOption('editor');
    await owner.getByText('Members', { exact: true }).waitFor();
    await owner.locator('.row select:enabled').waitFor();
    await guest.reload();
    await button(guest, 'notes.txt').click();
    await button(guest, 'Edit text').click();
    await guest.locator('textarea').fill('Updated on mobile');
    assert.ok(
      await guest.getByRole('dialog').evaluate((el) => {
        const box = el.getBoundingClientRect();
        return box.top >= 0 && box.bottom <= innerHeight && box.left >= 0 && box.right <= innerWidth;
      }),
    );
    await shot(guest, 'editor');
    await button(guest, 'Save changes').click();
    await guest.getByText(/Saved notes.txt/).waitFor();
    assert.equal(readFileSync(join(root, 'reports/notes.txt'), 'utf8'), 'Updated on mobile');
    assert.ok(await guest.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await button(owner, 'Remove access').click();
    await button(owner, 'Confirm removal').click();
    await owner.getByText(/People appear here/).waitFor();
    await guest.reload();
    await button(guest, 'Sign in').waitFor();
  },
);
