import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {VERIFIED_SCOPE,verifyReceipts} from './check-live-receipts.mjs';
const commit = 'a'.repeat(40);
const receipts = () => ['aws-s3', 'cloudflare-r2', 'custom'].map(profile => ({
  profile, provider: profile, status: 'verified', scope: VERIFIED_SCOPE, commit, run: '410', attempt: '2',
}));
const verify = input => verifyReceipts(input, commit, '410', '2');

test('three actual provider outcomes satisfy the release gate in the same attempt', () => {
  verify(receipts().reverse());
});

test('missing or duplicate profiles, dry runs and stale evidence cannot qualify a release', () => {
  assert.throws(() => verify(receipts().slice(1)), /three provider receipts/);
  for (const change of [
    {status: 'unverified'}, {scope: 'none'}, {provider: 'custom'}, {profile: 'aws-s3'},
    {commit: 'b'.repeat(40)}, {run: '409'}, {attempt: '1'}, {run: undefined}, {attempt: undefined},
  ]) {
    const input = receipts();
    Object.assign(input[1], change);
    assert.throws(() => verify(input), /missing verified cloudflare-r2/);
  }
});

test('all receipts agreeing on a different run or missing context still fail', () => {
  assert.throws(() => verifyReceipts(receipts(), commit, '411', '2'), /missing verified/);
  for (const context of [[commit], [commit, '410'], [commit, 'local', '2'], [commit, '410', '0'], ['abc', '410', '2']]) {
    assert.throws(() => verifyReceipts(receipts(), ...context), /full release commit/);
  }
});

test('live profiles build the pinned native CLI before synthetic and live checks', () => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const steps = live.split('      - name: ');
  const names = steps.map(step => step.split('\n')[0]);
  const start = names.indexOf('Set up Blood');
  assert.ok(start > names.indexOf('Resolve live provider'));
  const gated = steps.slice(start, start + 4);
  for (const step of gated) assert.match(step, /if: steps\.provider\.outputs\.active == 'true'/);
  assert.match(gated[0], /uses: \.\/\.github\/actions\/setup-blood/);
  assert.match(gated[1], /run: make build/);
  assert.match(gated[2], /make test-loopback/);
  assert.doesNotMatch(live, /setup-go|with-frozen-bridge/);
  assert.doesNotMatch(gated[2], /secrets\.|STOW_CONFORMANCE_DISPOSABLE/);
  assert.match(gated[3], /live-provider\.sh test/);
  assert.match(gated[3], /STOW_CONFORMANCE_DISPOSABLE: \${{ env\.STOW_CONFORMANCE_DRY_RUN == 'false' && '1' \|\| '0' }}/);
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
  assert.equal(live.match(/inputs\.dry_run/g).length, 1);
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
