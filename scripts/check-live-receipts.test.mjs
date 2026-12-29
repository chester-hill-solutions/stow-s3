import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {verifyReceipts} from './check-live-receipts.mjs';
const receipts=()=>['aws-s3','cloudflare-r2','custom'].map(profile=>({profile,provider:profile,status:'verified',commit:'abc'}));
test('three actual provider outcomes satisfy release gate',()=>verifyReceipts(receipts(),'abc'));
test('configuration, dry run, duplicate or stale receipts cannot claim verification',()=>{
 for(const alteration of [r=>r.pop(),r=>r[1].status='unverified',r=>r[1].provider='custom',r=>r[1].commit='old',r=>r[1].profile='aws-s3']) {
  const input=receipts();alteration(input);assert.throws(()=>verifyReceipts(input,'abc'));
 }
});

test('live profiles build the pinned CLI and cgo bridge before synthetic and live checks', () => {
  const live = readFileSync('.github/workflows/live.yml', 'utf8');
  const steps = live.split('      - name: ');
  const names = steps.map(step => step.split('\n')[0]);
  const start = names.indexOf('Set up Blood');
  assert.ok(start > names.indexOf('Resolve live provider'));
  const gated = steps.slice(start, start + 4);
  for (const step of gated) assert.match(step, /if: steps\.provider\.outputs\.active == 'true'/);
  assert.match(gated[0], /uses: \.\/\.github\/actions\/setup-blood/);
  assert.match(gated[1], /run: make build blood-build/);
  assert.match(gated[2], /TestNativeReadbackLoopback/);
  assert.match(gated[2], /ProviderLoopbackSignedS3/);
  assert.doesNotMatch(gated[2], /secrets\.|STOW_CONFORMANCE_DISPOSABLE/);
  assert.match(gated[3], /live-provider\.sh test/);
  assert.match(gated[3], /STOW_CONFORMANCE_DISPOSABLE: "1"/);
  assert.match(live, /workflow_dispatch:\s+inputs:\s+native_readback:[^]+?type: boolean\s+default: false/);
  assert.doesNotMatch(live.split('workflow_dispatch:')[0], /native_readback/);
  assert.match(live, /EXECUTED: \${{ steps.live.outputs.executed }}/);
  assert.match(live, /e\.DRY_RUN==='false'.*e\.PROFILE===e\.PROVIDER.*includes\(e\.EXECUTED\)/);
});

test('browser qualification requires consent before setup, build and credentials', () => {
  const browser = readFileSync('.github/workflows/browser-live.yml', 'utf8');
  assert.doesNotMatch(browser, /schedule:|workflow_call:/);
  assert.match(browser, /allow_disposable_writes:[^]+?default: false/);
  const consent = browser.indexOf('run: test "$ALLOW" = true');
  const setup = browser.indexOf('uses: ./.github/actions/setup-blood');
  const build = browser.indexOf('run: make build build-wasm');
  assert.ok(consent >= 0 && consent < setup && setup < build && build < browser.indexOf('secrets.'));
});
