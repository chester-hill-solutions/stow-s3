#!/usr/bin/env node
import {readFileSync, readdirSync} from 'node:fs';
import {execFileSync} from 'node:child_process';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {isDeepStrictEqual} from 'node:util';

export const VERIFIED_SCOPE = 'mirror-write-readback-conflict-retry-cleanup';
const all = ['aws-s3', 'cloudflare-r2', 'custom'];
const stable = '0.5.1';
const endpoints = {'cloudflare-r2': 'cloudflare-r2', custom: 'railway'};

function profilesFor(version) {
  // Use only normalized versions from the release plan. Never coerce a tag,
  // prerelease or build identifier to the version covered by the exception.
  const format = /^(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}(?:-([a-zA-Z0-9.-]+))?(?:\+([a-zA-Z0-9.-]+))?$/;
  const match = typeof version === 'string' && format.exec(version);
  if (!match || match[1]?.split('.').some(id => !id || /^0\d+$/.test(id)) ||
      match[2]?.split('.').includes('')) {
    throw new Error('expected an explicit normalized release version');
  }
  return version === stable ? Object.keys(endpoints) : all;
}

// Resolve the matrix before any provider environment or secret is requested.
export function livePlan(provider, event, ref, packageVersion, required, context) {
  if (event === 'push' && ref === `refs/tags/v${stable}` && provider !== `stable-${stable}`) {
    throw new Error('missing stable provider selection');
  }
  if (provider === `stable-${stable}`) {
    const rehearsal = event === 'workflow_dispatch' && ref === 'refs/heads/post-rc6/zero-go' &&
      context.DRY_INPUT === 'true';
    const tag = event === 'push' && ref === `refs/tags/v${stable}` &&
      context.GITHUB_RUN_ATTEMPT === '1' && context.DRY_INPUT === 'false';
    if ((!rehearsal && !tag) || context.RELEASE_ARCHIVE !== 'true' || packageVersion !== stable || required !== 'true') {
      throw new Error(`stable-${stable} requires a dry branch rehearsal or the first tag attempt with its release archive`);
    }
    return profilesFor(stable);
  }
  if (provider !== 'auto' && !all.includes(provider)) throw new Error('unknown live provider selection');
  return provider === 'auto' ? all : [provider];
}

export function verifyReceipts(receipts, commit, run, attempt, version, binarySha256) {
  const positiveId = value => typeof value === 'string' && /^[1-9]\d*$/.test(value);
  if (typeof commit !== 'string' || !/^[a-f0-9]{40}$/.test(commit) || !positiveId(run) || !positiveId(attempt)) {
    throw new Error('expected the full release commit, workflow run ID and attempt');
  }
  const profiles = profilesFor(version);
  if (version === stable && attempt !== '1') throw new Error('expected first release attempt');
  if (version === stable && (typeof binarySha256 !== 'string' || !/^[a-f0-9]{64}$/.test(binarySha256))) {
    throw new Error('expected the Linux amd64 executable SHA-256');
  }
  if (!Array.isArray(receipts) || receipts.length !== profiles.length) {
    throw new Error(`${profiles.length === 2 ? 'two' : 'three'} provider receipts are required`);
  }
  for (const profile of profiles) {
    const receipt = receipts.find(row => row?.profile === profile);
    const expected = {profile, provider: profile, status: 'verified', scope: VERIFIED_SCOPE, commit, run, attempt};
    if (version === stable) {
      expected.release_version = version;
      expected.endpoint_class = endpoints[profile];
      expected.binary_sha256 = binarySha256;
    }
    if (!isDeepStrictEqual(receipt, expected)) {
      throw new Error(`missing verified ${profile} receipt for this commit and workflow attempt`);
    }
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const args = process.argv.slice(2);
  const env = process.env;
  if (args.length === 1 && args[0] === '--matrix') {
    const manifest = JSON.parse(readFileSync('packages/stow-s3/package.json', 'utf8'));
    const profiles = livePlan(env.PROVIDER, env.GITHUB_EVENT_NAME, env.GITHUB_REF, manifest.version, env.REQUIRED, env);
    console.log(`profiles=${JSON.stringify(profiles)}`);
  } else {
    const [directory, commit, version] = args;
    if (args.length !== 3 || !directory || !commit) throw new Error('usage: check-live-receipts.mjs <directory> <commit> <version>');
    const profiles = profilesFor(version);
    const files = readdirSync(directory, {withFileTypes: true});
    if (files.length !== profiles.length || profiles.some(profile =>
      !files.some(file => file.isFile() && file.name === `${profile}.json`))) {
      throw new Error('unexpected provider receipt files');
    }
    const receipts = profiles.map(profile => {
      const receipt = JSON.parse(readFileSync(join(directory, `${profile}.json`), 'utf8'));
      if (receipt?.profile !== profile) throw new Error(`wrong receipt file for ${profile}`);
      return receipt;
    });
    let binarySha256;
    if (version === stable) {
      if (env.GITHUB_EVENT_NAME !== 'push' || env.GITHUB_REF !== `refs/tags/v${stable}` ||
          env.GITHUB_RUN_ATTEMPT !== '1' || env.GITHUB_SHA !== commit) {
        throw new Error(`expected v${stable} tag push at the release commit on attempt 1`);
      }
      binarySha256 = execFileSync('python3', ['-ESB', 'conformance/native/live_artifact.py',
        join(directory, '..', 'stow-linux-amd64.tar.gz')], {encoding: 'utf8'}).trim();
    }
    verifyReceipts(receipts, commit, env.GITHUB_RUN_ID, env.GITHUB_RUN_ATTEMPT, version, binarySha256);
    if (binarySha256) console.log(`Linux amd64 executable SHA-256: ${binarySha256}`);
    console.log(`Verified ${profiles.join(', ')} for ${version} at ${commit}, run ${env.GITHUB_RUN_ID} attempt ${env.GITHUB_RUN_ATTEMPT}`);
  }
}
