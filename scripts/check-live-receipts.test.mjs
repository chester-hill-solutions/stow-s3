import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {VERIFIED_SCOPE, livePlan, verifyReceipts} from './check-live-receipts.mjs';
const commit = 'a'.repeat(40);
const receipt = profile => ({
  profile, provider: profile, status: 'verified', scope: VERIFIED_SCOPE, commit, run: '410', attempt: '1',
});
const standard = () => ['aws-s3', 'cloudflare-r2', 'custom'].map(receipt);
const digest = 'd'.repeat(64);
const release = () => [
  {...receipt('cloudflare-r2'), binary_sha256: digest, release_version: '0.5.1', endpoint_class: 'cloudflare-r2'},
  {...receipt('custom'), binary_sha256: digest, release_version: '0.5.1', endpoint_class: 'railway'},
];
const verify = (input, version) => verifyReceipts(input, commit, '410', '1', version, digest);

test('only exact 0.5.1 accepts the two versioned R2 and Railway receipts', () => {
  verify(release().reverse(), '0.5.1');
  assert.throws(() => verify(standard(), '0.5.1'));
  assert.throws(() => verify([...release(), receipt('aws-s3')], '0.5.1'));
  assert.throws(() => verify(standard().slice(1), '0.5.1'));
  for (const version of ['0.4.4', '0.5.0', '0.5.0-rc.6', '0.5.1-rc.1', '0.5.1+build.1', '0.5.2', '1.0.0-beta.1']) {
    verify(standard().reverse(), version);
    assert.throws(() => verify(release(), version));
    for (const field of ['release_version', 'endpoint_class', 'binary_sha256']) {
      for (const value of [release()[1][field], null, ...(field === 'release_version' ? [version] : [])]) {
        const input = standard();
        input[2][field] = value;
        assert.throws(() => verify(input, version), `${version}: unexpected ${field}`);
      }
    }
  }
});

test('the gate requires an explicit normalized release version', () => {
  assert.throws(() => verifyReceipts(standard(), commit, '410', '1'));
  for (const version of [null, 5, ['0.5.1'], '', 'v0.5.1', ' 0.5.1', '0.5.1\n', '0.5', '0.5.1.1',
    '00.5.1', '0.05.0', '0.5.00', '0.5.1-', '0.5.1-rc..1', '0.5.1-rc.01', '0.5.1-rc_1']) {
    for (const input of [standard(), release()]) {
      assert.throws(() => verify(input, version), JSON.stringify(version));
    }
  }
});

test('both 0.5.1 receipts bind the exact version and endpoint class to their profile', () => {
  for (const index of [0, 1]) {
    for (const field of ['release_version', 'endpoint_class', 'binary_sha256']) {
      const input = release();
      delete input[index][field];
      assert.throws(() => verify(input, '0.5.1'));
    }
    for (const change of [
      {binary_sha256: 'c'.repeat(64)}, {release_version: '0.5.0'}, {release_version: '0.5.1-rc.1'}, {release_version: 'v0.5.1'},
      {release_version: ['0.5.1']}, {release_version: null}, {endpoint_class: 'custom'},
      {endpoint_class: release()[1 - index].endpoint_class},
    ]) {
      const input = release();
      Object.assign(input[index], change);
      assert.throws(() => verify(input, '0.5.1'), `${index}: ${JSON.stringify(change)}`);
    }
  }
});

function archiveFixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'stow-artifact-'));
  t.after(() => rmSync(root, {recursive: true, force: true}));
  const app = join(root, 'stow-s3');
  const archive = join(root, 'stow-linux-amd64.tar.gz');
  const binary = Buffer.alloc(64);
  binary.set([127, 69, 76, 70, 2, 1]);
  binary[16] = 3;
  binary[18] = 62;
  const sha = createHash('sha256').update(binary).digest('hex');
  const pack = () => {
    writeFileSync(app, binary, {mode: 0o755});
    execFileSync('tar', ['-czf', archive, '-C', root, 'stow-s3', 'LICENSE', 'README.md']);
  };
  for (const name of ['LICENSE', 'README.md']) writeFileSync(join(root, name), '');
  return {root, binary, archive, pack, sha};
}

for (const [version, receipts] of [['0.5.1', release], ['0.5.2', standard]]) {
  test(`${version}: every profile must be verified for this commit, run and attempt`, () => {
    for (const [index, row] of receipts().entries()) {
      assert.throws(() => verify(receipts().filter(r => r.profile !== row.profile), version));
      const duplicate = receipts();
      duplicate[index] = duplicate[(index + 1) % duplicate.length];
      assert.throws(() => verify(duplicate, version));
      for (const change of [
        {status: 'unverified'}, {scope: 'none'}, {provider: 'railway'}, {profile: 'unknown'},
        {dry_run: true}, {mock: true}, {exception: 'custom'}, {scope: `${VERIFIED_SCOPE} `},
        {commit: 'b'.repeat(40)}, {run: '409'}, {attempt: '2'}, {run: undefined}, {attempt: undefined},
      ]) {
        const input = receipts();
        Object.assign(input[index], change);
        assert.throws(() => verify(input, version), `${row.profile}: ${JSON.stringify(change)}`);
      }
    }
    assert.throws(() => verifyReceipts(receipts(), commit, '411', '1', version));
    assert.throws(() => verifyReceipts(receipts(), commit, '410', '3', version));
    for (const [sha, run, attempt] of [
      [commit], [commit, '410'],
      [commit, 'local', '1'], [commit, '410', '0'], ['abc', '410', '1'],
    ]) {
      const matching = receipts().map(row => ({...row, commit: sha, run, attempt}));
      assert.throws(() => verifyReceipts(matching, sha, run, attempt, version));
    }
  });

  test(`${version}: CLI requires the exact receipt filenames and workflow context`, t => {
    const {root, pack, sha} = archiveFixture(t);
    const dir = join(root, 'live-receipts');
    mkdirSync(dir);
    const rows = receipts();
    if (version === '0.5.1') {
      pack();
      for (const row of rows) row.binary_sha256 = sha;
    }
    const write = (name, row) => writeFileSync(join(dir, name), JSON.stringify(row));
    const cli = (args, env = {}) => execFileSync(process.execPath,
      ['scripts/check-live-receipts.mjs', dir, commit, ...args], {
        env: {PATH: process.env.PATH, GITHUB_RUN_ID: '410', GITHUB_RUN_ATTEMPT: '1', GITHUB_EVENT_NAME: 'push',
          GITHUB_REF: `refs/tags/v${version}`, GITHUB_SHA: commit, ...env}, stdio: 'pipe',
      });
    for (const row of rows) write(`${row.profile}.json`, row);
    cli([version]);
    assert.throws(() => cli([]));
    assert.throws(() => cli([`v${version}`]));
    assert.throws(() => cli([version], {GITHUB_RUN_ID: '409'}));
    assert.throws(() => cli([version], {GITHUB_RUN_ATTEMPT: undefined}));

    const [r2, custom] = rows.slice(-2);
    write('custom.json', r2);
    write('cloudflare-r2.json', custom);
    assert.throws(() => cli([version]), 'swapped filenames');
    write('custom.json', custom);
    write('cloudflare-r2.json', r2);
    write('extra.json', custom);
    assert.throws(() => cli([version]), 'unexpected receipt');
    rmSync(join(dir, 'extra.json'));
    if (version === '0.5.1') {
      write('aws-s3.json', receipt('aws-s3'));
      assert.throws(() => cli([version]), 'unexpected AWS receipt');
      rmSync(join(dir, 'aws-s3.json'));
    }
    renameSync(join(dir, 'custom.json'), join(dir, 'railway.json'));
    assert.throws(() => cli([version]), 'renamed receipt');
  });
}

test('stable evidence binds both receipts to the validated release executable', t => {
  const {root, binary, archive, pack, sha} = archiveFixture(t);
  const dir = join(root, 'live-receipts');
  mkdirSync(dir);
  const rows = release().map(row => ({...row, binary_sha256: sha}));
  const check = (env = {}) => execFileSync(process.execPath, ['scripts/check-live-receipts.mjs', dir, commit, '0.5.1'], {
    env: {PATH: process.env.PATH, GITHUB_RUN_ID: '410', GITHUB_RUN_ATTEMPT: '1',
      GITHUB_EVENT_NAME: 'push', GITHUB_REF: 'refs/tags/v0.5.1', GITHUB_SHA: commit, ...env}, stdio: 'pipe',
  });
  for (const row of rows) writeFileSync(join(dir, `${row.profile}.json`), JSON.stringify(row));
  assert.throws(check, 'missing archive');
  pack();
  assert.match(check().toString(), new RegExp(sha));
  for (const env of [{GITHUB_REF: 'refs/tags/v0.5.0'}, {GITHUB_RUN_ATTEMPT: '2'},
    {GITHUB_EVENT_NAME: 'workflow_dispatch'}, {GITHUB_SHA: 'b'.repeat(40)}]) {
    assert.throws(() => check(env), /tag push/);
  }
  assert.throws(() => verifyReceipts(rows.map(row => ({...row, attempt: '2'})), commit, '410', '2', '0.5.1', sha));
  const staged = join(root, 'live');
  const stage = () => execFileSync('python3', ['-ESB', 'conformance/native/live_artifact.py', archive,
    '--stage', staged], {stdio: 'pipe'});
  assert.equal(stage().toString().trim(), sha);
  assert.deepEqual(readFileSync(staged), binary);
  assert.throws(stage, 'must not overwrite a staged executable');
  binary[63] = 1;
  pack();
  assert.throws(check, 'both receipts match each other but differ from the archive');
  binary[18] = 183;
  pack();
  assert.throws(check, /wrong ELF/);
  for (const invalid of [undefined, '', sha.toUpperCase(), sha.slice(1), [sha]]) {
    assert.throws(() => verifyReceipts(rows, commit, '410', '1', '0.5.1', invalid));
  }
});

test('the two-environment matrix is confined to the approved branch and stable release tag', () => {
  const branch = 'refs/heads/post-rc6/zero-go';
  const pair = ['cloudflare-r2', 'custom'];
  const tag = 'refs/tags/v0.5.1';
  const plan = (provider, event, ref, version = '0.5.1', required = 'true', overrides = {}) =>
    livePlan(provider, event, ref, version, required, {
      GITHUB_RUN_ATTEMPT: '1', DRY_INPUT: String(event !== 'push'), RELEASE_ARCHIVE: 'true', ...overrides,
    });
  const selected = 'stable-0.5.1';
  assert.deepEqual(plan(selected, 'workflow_dispatch', branch), pair);
  assert.deepEqual(plan(selected, 'push', tag), pair);
  for (const [event, ref, overrides] of [
    ['push', tag, {GITHUB_RUN_ATTEMPT: '2'}], ['push', tag, {DRY_INPUT: 'true'}],
    ['push', tag, {RELEASE_ARCHIVE: 'false'}], ['workflow_dispatch', branch, {DRY_INPUT: 'false'}],
    ['workflow_dispatch', branch, {RELEASE_ARCHIVE: 'null'}],
  ]) assert.throws(() => plan(selected, event, ref, '0.5.1', 'true', overrides));
  assert.throws(() => plan(selected, 'push', 'refs/tags/v0.5.0'));
  assert.throws(() => plan('stable-0.5.0', 'push', 'refs/tags/v0.5.0', '0.5.0'));
  for (const args of [
    ['push', branch], ['schedule', branch], ['workflow_dispatch', 'refs/heads/main'],
    ['workflow_dispatch', tag], ['push', `${tag}-rc.1`], ['workflow_dispatch', branch, '0.5.2'],
    ['workflow_dispatch', branch, '0.5.1', 'false'], ['workflow_dispatch', branch, '0.5.1', ''],
  ]) assert.throws(() => plan(selected, ...args));
  for (const invalid of ['', 'STABLE-0.5.1', 'stable-0.5.1 ', 'stable-0.5.2', 'cloudflare-r2-custom']) {
    assert.throws(() => plan(invalid, 'workflow_dispatch', branch));
  }
  assert.throws(() => plan('auto', 'push', tag));
  assert.deepEqual(plan('aws-s3', 'workflow_dispatch', branch), ['aws-s3']);
  assert.deepEqual(plan('auto', 'push', `${tag}-rc.1`, '0.5.1-rc.1'), ['aws-s3', ...pair]);
  assert.deepEqual(plan('auto', 'schedule', 'refs/heads/main'), ['aws-s3', ...pair]);
});

test('tag qualification verifies both outputs together; release rehearsal cannot select live writes', () => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const workflow = readFileSync('.github/workflows/release.yml', 'utf8');
  assert.doesNotMatch(live.split('  schedule:')[0], /stable-0\.5\.1/);
  assert.match(live, /RELEASE_ARCHIVE: \${{ toJSON\(inputs\.release_archive\) }}\s+DRY_INPUT: \${{ toJSON\(inputs\.dry_run\) }}/);
  assert.match(live, /REQUIRED: \${{ toJSON\(inputs.require_configured\) }}\s+run: node scripts\/check-live-receipts.mjs --matrix/);
  assert.match(live, /provider: \${{ fromJSON\(needs.plan.outputs.profiles\) }}/);
  assert.match(live, /STOW_CONFORMANCE_RELEASE_VERSION: \${{ inputs.provider == 'stable-0.5.1' && '0.5.1' \|\| '' }}/);
  assert.match(live, /STOW_UPSTREAM_ADDRESSING: .*matrix.provider == 'custom' && 'virtual-hosted' \|\| 'path'/);
  assert.match(live, /evidence:\s+needs: \[plan, upstream\]\s+if: inputs.provider == 'stable-0.5.1' && !inputs.dry_run/);
  assert.match(live, /node scripts\/check-live-receipts.mjs dist\/live-receipts "\$GITHUB_SHA" 0\.5\.1/);
  assert.match(live, /cancel-in-progress: false/);
  assert.doesNotMatch(live, /contents: write|id-token: write|continue-on-error:/);
  assert.match(workflow, /live_gate:[^]+?if: needs.plan.outputs.publish_packages == 'true'[^]+?dry_run: \${{ github.event_name != 'push' }}/);
  assert.match(workflow, /provider: \${{ needs.plan.outputs.version == '0.5.1' && 'stable-0.5.1' \|\| 'auto' }}/);
  assert.match(workflow, /Limit release to the approved tag or branch rehearsal[^]+?exit 1[^]+?Require executed provider evidence/);
  assert.match(workflow, /VERSION: \${{ needs.plan.outputs.version }}\s+run: \|\s+test "\$GITHUB_REF" = "refs\/tags\/v\$VERSION"\s+node scripts\/check-live-receipts.mjs dist\/live-receipts "\$GITHUB_SHA" "\$VERSION"/);
});

test('the release caller forwards only the four provider secrets to the environment job', () => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const release = readFileSync('.github/workflows/release.yml', 'utf8');
  const gate = release.split('\n  live_gate:\n')[1].split('\n  release:\n')[0];
  const names = ['STOW_LIVE_ENDPOINT', 'STOW_LIVE_ACCESS_KEY_ID', 'STOW_LIVE_SECRET_ACCESS_KEY', 'STOW_LIVE_SESSION_TOKEN'];
  const call = live.split('  workflow_dispatch:')[0];
  assert.deepEqual([...call.matchAll(/^      (STOW_LIVE_\w+):$/gm)].map(m => m[1]), names);
  const upstream = live.split('\n  upstream:\n')[1].split('\n  evidence:\n')[0];
  assert.match(upstream, /^    environment: \${{ matrix\.provider }}$/m);
  assert.match(gate, /^    uses: \.\/\.github\/workflows\/live\.yml$/m);
  const forwarded = gate.match(/^    secrets:\n((?:      .+\n)+)/m)?.[1];
  assert.equal(forwarded, names.map(name => `      ${name}: \${{ secrets.${name} }}\n`).join(''));
  assert.doesNotMatch(release, /secrets:\s*inherit/);
  assert.doesNotMatch(release.replace(gate, ''), /secrets\.STOW_LIVE_/);
});

test('workflow keeps driver evidence only for an active, successful, matching execution', t => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const writer = live.split("node - <<'JS'\n")[1].split('\n          JS')[0];
  const cwd = mkdtempSync(join(tmpdir(), 'stow-live-'));
  t.after(() => rmSync(cwd, {recursive: true, force: true}));
  const [row] = release();
  const file = join(cwd, 'receipts', 'cloudflare-r2.json');
  const run = overrides => {
    execFileSync(process.execPath, ['-e', writer], {cwd, env: {
      GITHUB_SHA: commit, GITHUB_RUN_ID: '410', GITHUB_RUN_ATTEMPT: '1',
      PROFILE: row.profile, PROVIDER: row.provider, ACTIVE: 'true',
      TEST_OUTCOME: 'success', EXECUTED: VERIFIED_SCOPE, ...overrides,
    }});
    return JSON.parse(readFileSync(file, 'utf8'));
  };
  mkdirSync(join(cwd, 'receipts'));
  assert.equal(run({}).status, 'unverified');
  for (const change of [{ACTIVE: 'false'}, {TEST_OUTCOME: 'failure'}, {EXECUTED: ''},
    {GITHUB_RUN_ATTEMPT: '2'}, {GITHUB_RUN_ID: '409'}, {GITHUB_SHA: 'b'.repeat(40)}]) {
    writeFileSync(file, JSON.stringify(row));
    assert.equal(run(change).status, 'unverified');
  }
  writeFileSync(file, JSON.stringify(row));
  assert.deepEqual(run({}), row);
});

test('live profiles build the pinned native CLI before synthetic and live checks', () => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const steps = live.split('      - name: ');
  const names = steps.map(step => step.split('\n')[0]);
  const start = names.indexOf('Set up Blood');
  assert.ok(start > names.indexOf('Resolve live provider'));
  const gated = steps.slice(start, start + 5);
  for (const step of gated) assert.match(step, /if: steps\.provider\.outputs\.active == 'true'/);
  assert.match(gated[0], /uses: \.\/\.github\/actions\/setup-blood/);
  assert.match(gated[1], /run: make build/);
  for (const step of gated.slice(0, 2)) assert.match(step, /!inputs\.release_archive/);
  assert.match(gated[2], /&& inputs\.release_archive/);
  assert.equal(live.match(/name: attempt-\${{ github.run_attempt }}-stow-linux-amd64/g).length, 2);
  assert.match(gated[3], /live_artifact\.py dist\/stow-linux-amd64\.tar\.gz --stage "\$app"[^]+install -Dm500 "\$app" bin\/stow-s3/);
  assert.match(gated[3], /make -o build test-loopback[^]+sha256sum --check[^]+STOW_BLOOD_APP=\$app[^]+STOW_CONFORMANCE_BINARY_SHA256=\$sha/);
  assert.doesNotMatch(gated[4], /STOW_BLOOD_APP:|make build/);
  const release = readFileSync('.github/workflows/release.yml', 'utf8');
  assert.match(release, /live_gate:\s+name: Live provider gate\s+needs: \[plan, build, test, consumer\]/);
  assert.match(release, /NATIVE_PREFIX: attempt-\${{ github.run_attempt }}-stow-/);
  assert.match(release, /release_archive: \${{ needs.plan.outputs.version == '0.5.1' }}\s+require_configured: true/);
  assert.equal(release.match(/env\.NATIVE_PREFIX/g).length, 3);
  assert.doesNotMatch(live, /setup-go|with-frozen-bridge/);
  assert.doesNotMatch(gated[3], /secrets\.|STOW_CONFORMANCE_DISPOSABLE/);
  assert.match(gated[4], /live-provider\.sh test/);
  assert.match(gated[4], /STOW_CONFORMANCE_DISPOSABLE: \${{ env\.STOW_CONFORMANCE_DRY_RUN == 'false' && '1' \|\| '0' }}/);
  assert.match(live, /workflow_dispatch:\s+inputs:\s+native_readback:[^]+?type: boolean\s+default: false/);
  assert.doesNotMatch(live.split('workflow_dispatch:')[0], /native_readback/);
  assert.match(live, /EXECUTED: \${{ steps.live.outputs.executed }}/);
  assert.match(live, /candidate\.status==='verified'/);
  assert.match(live, /candidate\.scope==='mirror-write-readback-conflict-retry-cleanup'/);
  assert.match(live, /STOW_CONFORMANCE_RECEIPT: receipts\/\$\{\{ matrix\.provider \}\}\.json/);
  assert.match(live, /STOW_CONFORMANCE_PYTHON="\$envdir\/bin\/python"/);
  assert.match(live, /STOW_LIVE_PROFILE: \$\{\{ matrix\.provider \}\}/);
  assert.doesNotMatch(live, /const verified=(?:false|true);/);
});

test('scheduled and default manual profiles stay dry; explicit calls retain their inputs', () => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const [call, dispatch] = live.split('  workflow_dispatch:');
  const defaultDry = block => block.match(/\n      dry_run:\n(?:        .*\n)*?        default: (true|false)/)[1];
  assert.equal(defaultDry(call), 'false');
  assert.equal(defaultDry(dispatch), 'true');
  assert.match(dispatch, /schedule:\s+- cron: "17 3 \* \* 1"/);

  const decision = live.split('      - name: Determine provider access\n')[1].split('      - name: ')[0];
  assert.match(decision, /EVENT_NAME: \${{ github.event_name }}/);
  assert.match(decision, /DRY_INPUT: \${{ toJSON\(inputs.dry_run\) }}/);
  assert.equal(live.split('  upstream:')[1].split('  evidence:')[0].match(/inputs\.dry_run/g).length, 1);
  assert.ok(live.indexOf('Determine provider access') < live.indexOf('Resolve live provider'));
  for (const [event, input, expected] of [
    ['schedule', '', true], ['schedule', 'false', true],
    ['workflow_dispatch', defaultDry(dispatch), true], ['workflow_dispatch', 'null', true],
    ['workflow_dispatch', 'true', true], ['workflow_dispatch', 'false', false],
    ['push', 'true', true], ['push', 'false', false],
  ]) {
    const output = execFileSync('bash', ['-eu', '-c', [
      'GITHUB_ENV=$(mktemp)', 'trap \'rm -f "$GITHUB_ENV"\' EXIT',
      decision.split('run: |\n')[1], 'cat "$GITHUB_ENV"',
    ].join('\n')], {
      encoding: 'utf8', env: { PATH: '/usr/bin:/bin', EVENT_NAME: event, DRY_INPUT: input },
    });
    assert.equal(output.trim(), `STOW_CONFORMANCE_DRY_RUN=${expected}`, `${event} / ${input}`);
  }

  const secrets = live.split('\n').filter(line => line.includes('secrets.'));
  assert.equal(secrets.length, 8);
  for (const line of secrets) assert.match(line, /env\.STOW_CONFORMANCE_DRY_RUN == 'false' && secrets\.STOW_LIVE_\w+ \|\| ''/);
  assert.equal(live.match(/STOW_CONFORMANCE_DRY_RUN=\$dry/g).length, 1);
  assert.doesNotMatch(live, /STOW_CONFORMANCE_DRY_RUN:/);
  assert.match(live, /status:'unverified'/);
});

test('browser qualification requires consent before setup, build and credentials', () => {
  const browser = readFileSync('.github/workflows/browser-live.yml', 'utf8');
  assert.doesNotMatch(browser, /actions\/setup-go|\.go-version/);
  assert.doesNotMatch(browser, /schedule:|workflow_call:/);
  assert.match(browser, /allow_disposable_writes:[^]+?default: false/);
  const consent = browser.indexOf('run: test "$ALLOW" = true');
  const setup = browser.indexOf('uses: ./.github/actions/setup-blood');
  const build = browser.indexOf('run: make build build-wasm');
  assert.ok(consent >= 0 && consent < setup && setup < build && build < browser.indexOf('secrets.'));
});
