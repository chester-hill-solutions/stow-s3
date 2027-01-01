#!/usr/bin/env node
import {readFileSync} from 'node:fs';
import {join} from 'node:path';

export const VERIFIED_SCOPE = 'mirror-write-readback-conflict-retry-cleanup';
const profiles = ['aws-s3', 'cloudflare-r2', 'custom'];

export function verifyReceipts(receipts, commit, run, attempt) {
  const positiveId = value => typeof value === 'string' && /^[1-9]\d*$/.test(value);
  if (typeof commit !== 'string' || !/^[a-f0-9]{40}$/.test(commit) || !positiveId(run) || !positiveId(attempt)) {
    throw new Error('expected the full release commit, workflow run ID and attempt');
  }
  if (receipts.length !== profiles.length) throw new Error('three provider receipts are required');
  for (const profile of profiles) {
    const receipt = receipts.find(row => row?.profile === profile);
    if (receipt?.provider !== profile || receipt.status !== 'verified' || receipt.scope !== VERIFIED_SCOPE ||
        receipt.commit !== commit || receipt.run !== run || receipt.attempt !== attempt) {
      throw new Error(`missing verified ${profile} receipt for this commit and workflow attempt`);
    }
  }
}

if (process.argv[1]?.endsWith('check-live-receipts.mjs')) {
  const [directory, commit] = process.argv.slice(2);
  if (!directory || !commit) throw new Error('usage: check-live-receipts.mjs <directory> <commit>');
  const receipts = profiles.map(name => JSON.parse(readFileSync(join(directory, `${name}.json`), 'utf8')));
  verifyReceipts(receipts, commit, process.env.GITHUB_RUN_ID, process.env.GITHUB_RUN_ATTEMPT);
  console.log('Verified AWS S3, Cloudflare R2, and custom S3 receipts for this commit and workflow attempt');
}
