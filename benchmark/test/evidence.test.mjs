import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { defaults, scenarios } from "../../packages/stow-s3/scripts/performance/options.mjs";
import { summarizeRuns } from "../../packages/stow-s3/scripts/performance/report.mjs";
import { analyze } from "../analyze.mjs";
import { nodeAgentImplementations } from "../node-agents.mjs";

const script = name => fileURLToPath(new URL(`../${name}`, import.meta.url));
const json = async path => JSON.parse(await readFile(path, "utf8"));
const hash = "a".repeat(64);
const stores = ["stow-memory", "buffer-memory", "afero-memory", "sqlite-memory", "stow-filesystem",
  "afero-filesystem", "atomic-filesystem", "sqlite-filesystem", "tempfile-filesystem"];

async function fixture(t, profileName, version) {
  const dir = await mkdtemp(join(tmpdir(), "offline-evidence-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const save = (file, value) => writeFile(join(dir, file), typeof value === "string" ? value : JSON.stringify(value));
  await mkdir(join(dir, "s3"));
  const profile = await json(script(`profiles/${profileName}.json`));
  const { targets, nodeAgent, ...settings } = profile;
  const versions = { ...await json(script("versions.json")), go: "historical" };
  const build = { versions, binaries: { "stow-s3": hash, "s3proxy.jar": hash, minio: hash, rustfs: hash },
    harnessSha256: hash, wasmSha256: hash, sdkLockfileSha256: hash, source: { payloadSha256: hash } };
  const metadata = { build, cpu: "fixture", cgroup: { cpuMax: "max", memoryMax: "max" } };
  const run = { version, runId: "offline", profileName, metadata, complete: true, finishedAt: new Date(0).toISOString() };
  const config = { ...defaults, ...settings, backends: ["memory"] };
  const results = [];
  const suite = { version: 1, complete: true, config, targets, versions, metadata: { generator: metadata, target: metadata }, results };
  const samples = (names, count) => names.flatMap(implementation => [4096, 1048576].flatMap(bytes =>
    Array.from({length: count}, (_, sample) => ({ implementation, bytes, sample, startupMs: 1, firstWriteMs: 2, verified: true, peakRssBytes: 100 }))));
  if (nodeAgent) {
    const records = samples(nodeAgentImplementations, nodeAgent.samples);
    run.nodeAgent = { complete: true, samples: records.length };
    await save("node-agent.json", { version: 1, complete: true, results: records });
  }
  if (version === 2) build.evidenceVersion = 2;
  else {
    build.binaries["embedded.test"] = build.benchmarkModuleSumSha256 = hash;
    Object.assign(versions, { afero: "1.15.0", sqliteDriver: "github.com/mattn/go-sqlite3@v1.14.52" });
    profile.agent = { samples: 20, implementationCount: 9, sizes: [4096, 1048576] };
    profile.embedded = { count: 3, cpu: "1,4", benchtime: "300ms", expectedSamples: 486 };
    run.agent = { complete: true, args: ["-test.run=^$", "-test.bench=^BenchmarkAgentStartup$", "-test.benchtime=20x", "-test.count=1", "-test.cpu=1"] };
    run.embedded = { complete: true, args: ["-test.run=^$", "-test.bench=^BenchmarkComparison$", "-test.benchmem", "-test.benchtime=300ms", "-test.count=3", "-test.cpu=1,4"] };
    await save("agent.txt", samples(stores, 20).map(r => `AGENT_SAMPLE ${JSON.stringify(r)}\n`).join("") + "PASS\n");
    const lines = [];
    for (const name of stores) for (const op of profile.workloads) for (const size of [4096,1048576,8388608])
      for (const cpu of ["","-4"]) lines.push(`BenchmarkComparison/${name}/${op}/${size}B${cpu} 1 2 ns/op 3 MB/s 4 B/op 5 allocs/op\n`.repeat(3));
    await save("embedded.txt", lines.join("") + "PASS\n");
  }
  function window(measuredSeconds) {
    const windowSuccessful = Math.ceil(measuredSeconds);
    const perSecond = Array.from({ length: windowSuccessful }, (_, second) =>
      ({ second, offered: second === 0 ? 2 : 1, successful: 1, dropped: 0, failed: 0 }));
    return { measuredSeconds, perSecond, offered: windowSuccessful + 1, successful: windowSuccessful + 1,
      windowSuccessful, failed: 0, dropped: 0, drainMs: 1, filesPerSecond: windowSuccessful / measuredSeconds };
  }
  const cgroup = { cpuStat: "nr_periods 1\nnr_throttled 0\nthrottled_usec 0" };
  const sample = { cgroup, generatorCgroup: cgroup, diskAvailableBytes: config.minFreeDiskBytes };
  for (const s of scenarios(config)) for (const implementation of targets) for (let repetition = 1; repetition <= config.repetitions; repetition++) {
    const rawFile = `${implementation}-${s.workload}-${s.bytes}-c${s.concurrency}-r${s.rate}-${repetition}.json`;
    const { perSecond, ...load } = window(config.durationSeconds);
    const raw = { scenario: { ...s, implementation, backend: implementation.endsWith("-memory") ? "memory" : "filesystem" },
      repetition, startupMs: 1, firstWriteMs: 2, firstWriteBytes: 4096, firstWriteVerified: true,
      warmup: config.warmupSeconds ? window(config.warmupSeconds) : null,
      load: { ...load, responseLatencyMs: { p99: 1 }, serviceLatencyMs: { p99: 1 } },
      verification: { verifiedObjects: config.retainedObjects + (s.workload === "put" ? s.concurrency : 0), complete: true, algorithm: "SHA-256", unknownOutcomeKeys: [] }, leftovers: { count: 0, truncated: false },
      measurements: { operations: Object.fromEntries((s.workload === "quarantine" ? ["put","get","verdict","delete"] : [s.workload]).map(op => [op, { failed: 0, requestsPerSecond: 1 }])) },
      resources: { intervalSeconds: 1, serverAverageCpuPercent: 1, serverPeakSampledRssBytes: 100, serverHighWaterRssBytes: 100,
        generatorCpuSeconds: 1, generatorEventLoopDelayMs: { max: 1 }, minimumSampledDiskAvailableBytes: config.minFreeDiskBytes, diskHeadroomMaintained: true } };
    await save(`s3/${rawFile}`, { ...raw, load: { ...raw.load, perSecond }, resources: { ...raw.resources, samples: [sample, sample] } });
    results.push({ ...raw, rawFile });
  }
  run.s3 = { complete: true, runs: results.length, acceptable: true };
  await save("run.json", run);
  await save("profile.json", profile);
  await save("s3/suite.json", suite);
  await save("s3/summary.json", { rows: summarizeRuns(results) });
  const cli = name => execFileSync(process.execPath, [script(name), dir, join(dir,"export.json")], { stdio: "pipe" });
  return { dir, save, cli, run, suite, read: name => json(join(dir, name)) };
}

for (const version of [1, 2]) test(`offline comparison v${version} requires complete matching evidence`, async t => {
  const { dir, save, cli, suite, read } = await fixture(t, "comparison", version);
  cli("analyze.mjs");
  const analysis = await read("analysis.json");
  assert.equal(analysis.s3Runs, 54);
  assert.equal(analysis.nodeAgent.length, 6);
  assert.equal(analysis.nativeSamples, version === 1 ? 486 : undefined);
  assert.equal("agent" in analysis, version === 1);
  assert.equal("embedded" in analysis, version === 1);
  cli("publish.mjs");
  const output = await read("export.json");
  assert.equal(output.version, 2);
  assert.equal(output.s3.length, 18);
  assert.equal(output.serverAgent.length, 6);
  assert.doesNotMatch(JSON.stringify(output), /embedded|nativeSamples|sqliteDriver|afero/);
  await save("analysis.json", { ...analysis, nativeSamples: 1 });
  assert.throws(() => cli("publish.mjs"));
  await save("analysis.json", analysis);
  const reject = async (file, mutate) => {
    const original = await read(file);
    const copy = structuredClone(original);
    mutate(copy);
    await save(file, copy);
    await assert.rejects(analyze(dir));
    await save(file, original);
  };
  for (const v of [undefined, 3, 3-version]) await reject("run.json", r => { r.version = v; });
  await reject("s3/suite.json", s => { s.metadata.target.build.harnessSha256 = "b".repeat(64); });
  await reject("s3/suite.json", s => { s.results[1] = s.results[0]; });
  await reject("s3/summary.json", s => s.rows.pop());
  await reject("node-agent.json", n => { n.results[1] = n.results[0]; });
  const first = suite.results[0];
  for (const mutate of [r => delete r.load.perSecond, r => r.load.perSecond = [], r => r.load.perSecond[1].second = 0,
    ...["offered", "dropped", "failed", "successful"].map(key => r => r.load.perSecond[0][key]++)]) {
    await reject(`s3/${first.rawFile}`, mutate);
  }
  for (const mutate of [r => delete r.leftovers.truncated, r => r.leftovers.truncated = true,
    r => delete r.warmup.perSecond, r => r.load.successful++, r => r.load.windowSuccessful++,
    r => r.load.failed++, r => r.warmup.dropped++, r => r.leftovers.count++,
    r => delete r.firstWriteVerified, r => delete r.verification.complete, r => delete r.resources.diskHeadroomMaintained]) {
    const file = `s3/${first.rawFile}`, original = await read(file), copy = structuredClone(original);
    mutate(copy);
    suite.results[0] = structuredClone(first);
    mutate(suite.results[0]);
    await save(file, copy);
    await save("s3/suite.json", suite);
    await assert.rejects(analyze(dir));
    await save(file, original);
    suite.results[0] = first;
  }
  await save("s3/suite.json", suite);
  await analyze(dir);
  if (version === 1) {
    await reject("run.json", r => delete r.agent);
    await reject("profile.json", p => delete p.embedded);
    const legacy = await readFile(join(dir, "embedded.txt"), "utf8");
    for (const malformed of [legacy.replace(/^[^\n]+\n/, ""), legacy.replace("4096B", "8192B"),
      legacy.replaceAll("/4096B", "/1048576B"), legacy.replace("PASS", "FAIL")]) {
      await save("embedded.txt", malformed);
      await assert.rejects(analyze(dir));
    }
    await rm(join(dir, "embedded.txt"));
    await assert.rejects(analyze(dir));
    await save("embedded.txt", legacy);
    await rm(join(dir, "agent.txt"));
    await assert.rejects(analyze(dir));
    assert.throws(() => cli("publish.mjs"));
  } else {
    await reject("run.json", r => delete r.metadata.build.evidenceVersion);
    await save("embedded.txt", "PASS\n");
    await assert.rejects(analyze(dir));
  }
});

for (const name of ["regression", "smoke"]) test(`${name} cannot be exported as comparison`, async t => {
  const { cli, read } = await fixture(t, name, 2);
  cli("analyze.mjs");
  const analysis = await read("analysis.json");
  assert.equal(analysis.s3Runs, 18);
  assert.equal(analysis.nodeAgent.length, name === "smoke" ? 6 : 0);
  assert.throws(() => cli("publish.mjs"));
});
