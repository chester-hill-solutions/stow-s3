import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

export function reviewFixture(id, files, registry, command) {
  if (id === 'limits') {
    for (let i = 0; i < 101; i++) files.write(`page-${i}.txt`, 'marker');
    files.write('zz-end.txt', 'Last file');
    files.write('binary.bin', Buffer.from([0, 255, 2]));
    const cp = command('checkpoint', '--id', files.workspace, '--registry-dir', registry);
    mkdirSync(join(registry, 'checkpoints', 'cp_000000000000000000000000'));
    return { first: cp.checkpoint_id };
  }
  return {};
}

export const reviews = {
  async limits({ page, button, first, shot }) {
    await page.getByText(/Partial history/).waitFor();
    await page.getByRole('searchbox').fill('zz-end');
    await page.getByText('No matches on this page').waitFor();
    await page.getByText(/Filtering and sorting apply/).waitFor();
    await shot('filter');
    await button('Next page').click();
    await button('zz-end.txt').waitFor();
    await page.getByTitle(first).click();
    await button('binary.bin').click();
    await page.getByText(/Binary file/).waitFor();
    await button('large.txt').click();
    const file = page.waitForEvent('download');
    await button('Download saved file').click();
    await page.getByText('Saved file verified.').waitFor();
    assert.equal(readFileSync(await (await file).path(), 'utf8'), 'x'.repeat(65537));
  },
  async restore({ page, button, workspace, registry, command, root, shot }) {
    const history = page.getByRole('navigation', { name: 'Saved views' });
    const second = await history.locator('button[title]').first().getAttribute('title');
    await page.getByTitle(second).click();
    await button('Copy checkpoint ID').waitFor();
    await button('README.md').click();
    await button('Compare working file').click();
    await page.getByText('Contents differ from this checkpoint.').waitFor();
    assert.deepEqual(await page.locator('.preview pre').allTextContents(), [
      'Next version',
      'Working version',
    ]);
    await shot('working');
    const resumed = command('resume', '--registry-dir', registry, '--id', workspace);
    assert.equal(resumed.workspace_id, workspace);
    const restored = join(registry, '..', 'recovered');
    command('restore', '--checkpoint-id', second, '--registry-dir', registry, '--root', restored);
    assert.equal(readFileSync(join(restored, 'README.md'), 'utf8'), 'Next version');
    assert.equal(readFileSync(join(root, 'README.md'), 'utf8'), 'Working version');
  },
  async references({ page, button, workspace, registry, binary, first, write, shot }) {
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    async function copy() {
      await button('README.md').click();
      await button('Copy reference').click();
      await page.getByText('Copied', { exact: true }).waitFor();
      return page.evaluate(() => navigator.clipboard.readText());
    }
    const live = await copy();
    await page.getByTitle(first).click();
    const saved = await copy();
    assert.match(saved, new RegExp(`/checkpoints/${first}/files/`));
    await shot('saved');
    write('README.md', 'New working version');
    function resolve(uri, ...flags) {
      const input =
        JSON.stringify({ jsonrpc: '2.0', method: 'resources/read', id: 1, params: { uri } }) + '\n';
      const output = execFileSync(
        binary,
        [
          'mcp',
          '--registry-dir',
          registry,
          '--workspace-id',
          workspace,
          '--timeout',
          '10s',
          '--workspace-files',
          '--resources-only',
          ...flags,
        ],
        { input, encoding: 'utf8' },
      );
      return JSON.parse(output).result.contents[0].text;
    }
    assert.equal(resolve(live), 'New working version');
    assert.equal(resolve(saved, '--checkpoint-id', first), 'First version');
  },
  async cleanup({ page, registry, workspace, command, root, first, button, shot }) {
    const details = page.getByText('Before cleanup');
    await details.click();
    await page.getByText(/Associated checkpoints: 2/).waitFor();
    const saved = join(registry, 'checkpoints', first);
    const moved = root + '-moved';
    renameSync(root, moved);
    await button('Refresh storage').click();
    await page.getByText(/Check the path before pruning/).waitFor();
    await shot('missing');
    const list = () => command('list', '--registry-dir', registry).results;
    assert.equal(list()[0].readable, false);
    assert.ok(existsSync(saved));
    assert.equal(command('prune', '--registry-dir', registry).removed, 1);
    assert.equal(list().length, 0);
    assert.ok(!existsSync(saved));
    assert.equal(readFileSync(join(moved, 'README.md'), 'utf8'), 'Working version');
    assert.ok(workspace);
  },
};

// Use only synthetic registry records to advance the idle clock and exercise unowned roots.
export function lifecycle(tmp, prepare, command) {
  const registry = join(tmp, 'registry');
  const variants = ['expired', 'adopted', 'held', 'fresh'];
  const cases = variants.map((kind) => {
    const folder = join(tmp, kind);
    mkdirSync(folder);
    const { workspace, root } = prepare(folder, registry);
    const checkpoint = command('checkpoint', '--id', workspace, '--registry-dir', registry).checkpoint_id;
    const record = join(registry, workspace + '.json');
    const data = JSON.parse(readFileSync(record, 'utf8'));
    data.ttl_seconds = kind === 'fresh' ? 3600 : 1;
    if (kind !== 'fresh') data.last_used = '2020-01-01T00:00:00Z';
    if (kind === 'adopted') data.owned = false;
    writeFileSync(record, JSON.stringify(data));
    if (kind === 'held') {
      mkdirSync(join(root, '.stow', 'file-saves'), { recursive: true });
      writeFileSync(join(root, '.stow', 'file-saves', 'pending.json'), '{}');
    }
    return { kind, workspace, root, checkpoint };
  });
  const before = command('list', '--registry-dir', registry).results;
  const { results } = command('collect', '--registry-dir', registry);
  for (const { kind, workspace, root, checkpoint } of cases) {
    const row = before.find((item) => item.id === workspace);
    assert.equal(row.expires_in_seconds <= 0, kind !== 'fresh');
    assert.equal(row.owned, kind !== 'adopted');
    const removed = kind === 'expired';
    assert.equal(results.find((item) => item.id === workspace).removed, removed, kind);
    assert.equal(existsSync(root), !removed, kind);
    assert.equal(existsSync(join(registry, 'checkpoints', checkpoint)), !removed, kind);
  }
}
