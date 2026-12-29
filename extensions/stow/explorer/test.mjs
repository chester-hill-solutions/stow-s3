import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { prepareAgent } from '../../../site/test/agent-workspace.mjs';
import { reviews, reviewFixture, lifecycle } from './review.test.mjs';
import { chromium } from 'playwright-core';

const binary = process.env.STOW_BLOOD_APP ?? fileURLToPath(new URL('../../../bin/stow-s3', import.meta.url));
const chrome = [
  process.env.CHROME_BIN,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser',
].find((p) => p && existsSync(p));

async function serve(t, ...args) {
  const child = spawn(binary, ['ui', '--port', '0', ...args], { stdio: ['ignore', 'pipe', 'inherit'] });
  t.after(async () => {
    if (child.exitCode === null && !child.signalCode) {
      child.kill();
      await once(child, 'exit');
    }
  });
  for await (const data of child.stdout) {
    const url = data.toString().match(/http:\/\/127\.0\.0\.1:\d+\/#token=[a-f0-9]{64}/);
    if (url) return new URL(url[0]);
  }
  throw new Error('Explorer failed to start');
}

const command = (...args) => JSON.parse(execFileSync(binary, ['workspace', ...args], { encoding: 'utf8' }));

function prepare(tmp, registry) {
  const root = join(tmp, 'field-notes');
  const task = join(tmp, 'task.json');
  writeFileSync(
    task,
    JSON.stringify({ version: 1, registry_dir: registry, root, bucket: 'field-notes', inputs: [] }),
  );
  const workspace = command('prepare', '--manifest', task).workspace_id;
  const write = (name, content) => writeFileSync(join(root, name), content);
  mkdirSync(join(root, 'reports'));
  write('reports/weather.txt', 'Cloudy');
  write('README.md', 'Working version');
  write('index.html', '<h1>Plain text</h1>');
  write('analysis.ts', 'export const count = 12;');
  write('data.csv', 'time,value\n09:00,12');
  write('notes.txt', '');
  write('large.txt', 'x'.repeat(65537));
  write('.env', 'excluded');
  return { workspace, write, root };
}

function saveVersions({ workspace, write }, registry) {
  const save = () => command('checkpoint', '--id', workspace, '--registry-dir', registry).checkpoint_id;
  write('README.md', 'First version');
  const first = save();
  write('README.md', 'Next version');
  const second = save();
  assert.notEqual(first, second);
  write('README.md', 'Working version');
  return first;
}

async function openBucket(t, tmp) {
  const objects = join(tmp, 'objects');
  mkdirSync(objects);
  const tool = {
    jsonrpc: '2.0',
    id: 1,
    method: 'tools/call',
    params: {
      name: 'stow_object_save',
      arguments: {
        key: 'reports/daily.txt',
        data_base64: Buffer.from('Daily report').toString('base64'),
        request_key: 'seed',
        content_type: 'text/plain',
        replace: true,
      },
    },
  };
  const args = ['--object-dir', objects, '--bucket', 'objects'];
  const result = execFileSync(binary, ['mcp', ...args, '--create-bucket'], {
    input: JSON.stringify(tool) + '\n',
    encoding: 'utf8',
  });
  assert.match(result, /committed/);
  return serve(t, ...args);
}

async function teamWorkspace(t, tmp) {
  const { ready } = prepareAgent(tmp, binary, 'field');
  const base = join(tmp, 'stow-registry');
  const registry = ready.registry_dir;
  assert.equal(realpathSync(registry), realpathSync(join(base, 'teams', 'field')));
  const decoy = prepare(tmp, base);
  const ids = (...args) => command('list', '--registry-dir', base, ...args).results.map((row) => row.id);
  assert.deepEqual(ids(), [decoy.workspace]);
  assert.deepEqual(ids('--team', 'field'), [ready.workspace_id]);
  assert.deepEqual(ids('--team', 'wrong'), []);
  const stdout = execFileSync(
    binary,
    [
      'mcp',
      '--registry-dir',
      registry,
      '--workspace-id',
      ready.workspace_id,
      '--timeout',
      '10s',
      '--workspace-files',
      '--resources-only',
      '--read-root',
      'repo',
    ],
    {
      encoding: 'utf8',
      input:
        JSON.stringify({
          jsonrpc: '2.0',
          method: 'resources/read',
          id: 1,
          params: {
            uri: `stow://workspaces/${ready.workspace_id}/files/${Buffer.from('repo/README.md').toString('base64url')}`,
          },
        }) + '\n',
    },
  );
  const resource = JSON.parse(stdout).result.contents[0];
  assert.equal(resource.text, 'Tracked result');
  assert.ok(resource.uri.includes(ready.workspace_id));
  return {
    url: await serve(t, '--registry-dir', registry),
    workspace: ready.workspace_id,
    decoy: decoy.workspace,
  };
}

async function fixture(t, id) {
  const tmp = mkdtempSync(join(tmpdir(), 'stow-explorer-'));
  try {
    if (id === 'team') return await teamWorkspace(t, tmp);
    if (id === 'bucket') return { url: await openBucket(t, tmp) };
    const registry = join(tmp, 'registry');
    mkdirSync(registry);
    const url = await serve(t, '--registry-dir', registry);
    const seed = () => prepare(tmp, registry);
    if (id === 'first-run' || id === 'contract') return { url, seed, registry };
    const files = seed();
    const first = ['history', 'restore', 'cleanup', 'references'].includes(id)
      ? saveVersions(files, registry)
      : undefined;
    return {
      url,
      ...files,
      first,
      registry,
      command,
      binary,
      ...reviewFixture(id, files, registry, command),
    };
  } finally {
    // Register after the server shutdown hook, including when seeding fails.
    t.after(() => rmSync(tmp, { recursive: true, force: true }));
  }
}

if (process.argv[2] !== '--uat')
  test('native prepare refuses unsupported repository entries before creating a workspace', (t) => {
    const tmp = mkdtempSync(join(tmpdir(), 'stow-unsupported-repo-'));
    t.after(() => rmSync(tmp, { recursive: true, force: true }));
    const manifest = join(tmp, 'task.json');
    const root = join(tmp, 'workspace');
    const registry = join(tmp, 'registry');
    writeFileSync(
      manifest,
      JSON.stringify({
        version: 1,
        root,
        registry_dir: registry,
        repositories: [{ source: './src', destination: 'repo', ref: 'HEAD' }],
      }),
    );
    assert.throws(() => command('prepare', '--manifest', manifest), /repositories are unsupported/);
    assert.equal(existsSync(root), false);
    assert.equal(existsSync(registry), false);
  });

if (process.argv[2] !== '--uat')
  test('A failed export preserves the seeded directory and its saved version', (t) => {
    const tmp = mkdtempSync(join(tmpdir(), 'stow-export-'));
    t.after(() => rmSync(tmp, { recursive: true, force: true }));
    const registry = join(tmp, 'registry');
    const root = join(tmp, 'work');
    const manifest = join(tmp, 'manifest.json');
    mkdirSync(join(tmp, 'source', 'nested'), { recursive: true });
    writeFileSync(join(tmp, 'source', 'nested', 'note.txt'), 'saved');
    writeFileSync(manifest, JSON.stringify({
      version: 1, registry_dir: registry, root, working_directory: 'inputs',
      inputs: [{ source: './source', destination: 'inputs' }],
    }));
    const prepared = command('prepare', '--manifest', manifest);
    assert.equal(realpathSync(prepared.working_directory), realpathSync(join(root, 'inputs')));
    const note = join(root, 'inputs', 'nested', 'note.txt');
    assert.equal(readFileSync(note, 'utf8'), 'saved');
    const scope = ['--registry-dir', registry];
    const saved = command('checkpoint', '--id', prepared.workspace_id, ...scope);
    writeFileSync(note, 'later edit');
    const args = ['export', '--checkpoint-id', saved.checkpoint_id, ...scope, '--output'];
    assert.throws(() => command(...args, tmp), { status: 1 });
    assert.equal(readFileSync(note, 'utf8'), 'later edit');
    assert.equal(readFileSync(join(tmp, 'source', 'nested', 'note.txt'), 'utf8'), 'saved');
    const archive = join(tmp, 'saved.tar.gz');
    command(...args, archive);
    assert.equal(command('preview', '--archive', archive).checkpoint_id, saved.checkpoint_id);
  });

async function contract(t) {
  const { url, seed, registry } = await fixture(t, 'contract');
  const endpoint = new URL('/read', url);
  const headers = { Origin: url.origin, Authorization: `Bearer ${url.hash.slice(7)}` };
  const post = (params, auth = headers) =>
    fetch(endpoint, { method: 'POST', headers: auth, body: JSON.stringify(params) });
  assert.equal((await post({ op: 'catalog' }, {})).status, 403);
  assert.equal((await post({ op: 'catalog' }, { ...headers, Origin: 'https://example.org' })).status, 403);
  assert.equal((await post({ op: 'catalog' }, { Origin: url.origin })).status, 403);
  assert.deepEqual((await (await post({ op: 'catalog' })).json()).results, []);
  const files = seed();
  saveVersions(files, registry);
  const { workspace } = files;
  assert.equal((await post({ op: 'stow_checkpoint_create', workspace })).status, 404);
  const history = await (await post({ op: 'history', workspace })).json();
  assert.equal(history.items.length, 2);
  assert.equal(history.partial, false);
  const uri = `stow://workspaces/${workspace}/tree-pages/v1/Lg`;
  const read = async (uri) => (await post({ op: 'read', workspace, uri })).json();
  assert.ok((await read(uri)).result.contents.length);
  const unsupported = await read(`${uri}?unsupported=true`);
  assert.ok(unsupported.error);
  assert.equal(unsupported.result, undefined);
}

async function tabTo(page, target) {
  for (let i = 0; i < 30; i++) {
    await page.keyboard.press('Tab');
    if (await target.evaluate((el) => el === document.activeElement)) {
      assert.ok(
        await target.evaluate(
          (el) => el.matches(':focus-visible') && getComputedStyle(el).outlineStyle !== 'none',
        ),
      );
      return;
    }
  }
  assert.fail('Expected control was unreachable with Tab');
}

const profiles = {
  ...reviews,
  async team({ page, button, workspace, decoy, shot }) {
    await page.getByRole('navigation', { name: 'Storage' }).getByText(workspace).waitFor();
    assert.equal(await page.getByText(decoy).count(), 0);
    await button('repo').click();
    await button('README.md').click();
    await page.getByText('Tracked result').waitFor();
    await shot('team');
  },
  async 'first-run'({ page, button, seed, shot }) {
    await page.getByRole('heading', { name: 'No workspaces yet.' }).waitFor();
    await page.getByText('stow-s3 workspace prepare --manifest task.json').waitFor();
    await shot('empty');
    seed();
    await button('Refresh storage').click();
    await button('README.md').waitFor();
    await page.getByText('Saved checkpoints will appear here.').waitFor();
  },
  async workspace({ page, button, shot }) {
    await button('README.md').waitFor();
    assert.equal(await button('.env').count(), 0);
    await shot('files');
    const filter = page.getByRole('searchbox');
    await filter.fill('ana');
    assert.equal(await button('README.md').count(), 0);
    await button('analysis.ts').waitFor();
    await filter.fill('');
    await button('Size').click();
    assert.equal(await page.locator('tbody tr').nth(1).locator('button').innerText(), 'notes.txt');
    await button('Name').click();
    await button('README.md').click();
    await page.getByText('Working version').waitFor();
    await button('reports').click();
    await button('weather.txt').click();
    await page.getByText('Cloudy').waitFor();
    await page.getByRole('link', { name: 'Root' }).click();
    await button('large.txt').click();
    await page.getByText(/Preview limited/).waitFor();
    await button('index.html').click();
    await page.getByText('<h1>Plain text</h1>').waitFor();
  },
  async history({ page, button, first, shot, root }) {
    await page.getByTitle(first).click();
    await button('README.md').click();
    await page.getByText('First version').waitFor();
    await shot('saved');
    await button('Compare').click();
    await page.getByText('Next version').waitFor();
    await page.getByText('First version').waitFor();
    assert.deepEqual(await page.locator('.pair pre').allTextContents(), ['First version', 'Next version']);
    await shot('compare');
    await button('Working files').click();
    await button('README.md').click();
    await page.getByText('Working version').waitFor();
    assert.equal(readFileSync(join(root, 'README.md'), 'utf8'), 'Working version');
  },
  async keyboard({ page, button, shot }) {
    const file = button('README.md');
    await file.waitFor();
    await tabTo(page, page.getByRole('searchbox'));
    await page.keyboard.type('readme');
    await tabTo(page, file);
    await page.keyboard.press('Enter');
    await page.getByText('Working version').waitFor();
    await tabTo(page, button('Close preview'));
    await shot('focus');
    await page.keyboard.press('Space');
    await page.getByRole('heading', { name: 'Workspace details' }).waitFor();
    assert.ok(await file.evaluate((el) => el === document.activeElement));
  },
  async mobile({ page, button, shot }) {
    await button('README.md').tap();
    await page.getByText('Working version').waitFor();
    await shot('mobile');
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await button('Close preview').tap();
    await button('reports').tap();
    await button('weather.txt').tap();
    await page.getByText('Cloudy').waitFor();
  },
  async reconnect({ page, button, write, shot }) {
    await button('README.md').click();
    await page.getByText('Working version').waitFor();
    write('README.md', 'Revised outside Explorer');
    await page.reload();
    await button('README.md').click();
    await page.getByText('Revised outside Explorer').waitFor();
    await shot('reopened');
  },
  async bucket({ page, button, shot }) {
    await page.getByRole('searchbox').fill('missing');
    await button('Find').click();
    await page.getByText('No matches').waitFor();
    await page.getByRole('searchbox').fill('reports/');
    await button('Find').click();
    await button('reports/daily.txt').click();
    await page.getByText('Daily report').waitFor();
    await shot('object');
  },
};

async function journey(t, id, browser) {
  const data = await fixture(t, id);
  const page = await browser.newPage(
    id === 'mobile'
      ? { viewport: { width: 375, height: 812 }, hasTouch: true, isMobile: true }
      : { viewport: { width: 1366, height: 850 } },
  );
  t.after(() => page.close());
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(msg.text());
  });
  const button = (name) => page.getByRole('button', { name, exact: true });
  const shot = async (name) => {
    if (process.env.EXPLORER_SHOTS)
      await page.screenshot({
        path: join(process.env.EXPLORER_SHOTS, `${id}-${name}.png`),
        fullPage: true,
        animations: 'disabled',
      });
  };
  try {
    await page.goto(data.url.href);
    await profiles[id]({ ...data, page, button, shot });
    assert.equal(page.url(), data.url.origin + '/');
    assert.deepEqual(errors, []);
  } catch (error) {
    await shot('failure').catch(() => {});
    throw error;
  }
}

const strict = process.argv[2] === '--uat';
const requested = process.argv.slice(3);
const names = Object.keys(profiles);
if (strict && requested.length === 1 && requested[0] === '--list') {
  console.log(names.join('\n'));
} else {
  const selected = strict && requested.length ? [...new Set(requested)] : names;
  for (const id of selected) {
    if (!Object.hasOwn(profiles, id))
      throw new Error(`Unknown UAT profile: ${id}. Choose: ${names.join(', ')}`);
  }
  if (!strict)
    test('Collection keeps adopted, held and current workspaces with checkpoints', (t) => {
      const tmp = mkdtempSync(join(tmpdir(), 'stow-lifecycle-'));
      t.after(() => rmSync(tmp, { recursive: true, force: true }));
      lifecycle(tmp, prepare, command);
    });
  if (!strict) test('Explorer: native read-only contract', contract);
  test('Explorer user acceptance', { timeout: 120000 }, async (t) => {
    if (!chrome && strict) assert.fail('BLOCKED: set CHROME_BIN to run Explorer UAT.');
    const browser = chrome ? await chromium.launch({ executablePath: chrome }) : undefined;
    if (browser) {
      t.after(() => browser.close());
      t.diagnostic(`Chromium ${browser.version()} · ${process.platform} ${process.arch}`);
    }
    for (const id of selected) {
      await t.test(id, { skip: browser ? false : 'Chrome unavailable' }, (child) =>
        journey(child, id, browser),
      );
    }
  });
}
