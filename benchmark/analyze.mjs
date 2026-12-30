import { readFile, readdir, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import assert from "node:assert/strict";
import { defaults, scenarios } from "../packages/stow-s3/scripts/performance/options.mjs";
import { summarizeRuns } from "../packages/stow-s3/scripts/performance/report.mjs";
import { nodeAgentImplementations } from "./node-agents.mjs";

const json = async path => JSON.parse(await readFile(path, "utf8"));
const goStores = ["buffer-memory", "afero-memory", "sqlite-memory", "stow-memory", "tempfile-filesystem",
  "atomic-filesystem", "afero-filesystem", "sqlite-filesystem", "stow-filesystem"];
const digest = value => assert.match(value, /^[a-f0-9]{64}$/);
const positive = value => assert.ok(Number.isFinite(value) && value > 0);

async function validateRun(directory, run, profile, suite) {
  assert.ok([1, 2].includes(run.version));
  assert.ok(["smoke", "comparison", "regression"].includes(run.profileName));
  assert.ok(typeof run.runId === "string" && run.runId && Number.isFinite(Date.parse(run.finishedAt)));
  assert.equal(run.complete, true);
  assert.equal(suite.complete, true);
  assert.equal(suite.version, 1);
  const expected = await json(new URL(`./profiles/${run.profileName}.json`, import.meta.url));
  const { targets, nodeAgent, ...settings } = expected;
  assert.deepEqual(suite.targets, targets);
  assert.deepEqual(suite.config, { ...defaults, ...settings, backends: ["memory"] });
  const build = run.metadata.build;
  assert.deepEqual(suite.metadata.generator.build, build);
  assert.deepEqual(suite.metadata.target.build, build);
  assert.deepEqual(suite.versions, build.versions);
  for (const hash of [build.harnessSha256, build.sdkLockfileSha256, build.wasmSha256, build.source.payloadSha256]) digest(hash);
  for (const name of ["rustfsPackageSha256", "s3proxySha256", "minioSourceSha256"]) digest(build.versions[name]);
  const binaries = ["stow-s3", "s3proxy.jar", "minio", "rustfs"];
  const files = await readdir(directory);
  if (run.version === 1) {
    // Version 1 was emitted only by the Go-inclusive runner. Never infer a format from missing files.
    assert.ok(!("evidenceVersion" in build));
    binaries.push("embedded.test");
    digest(build.benchmarkModuleSumSha256);
    assert.ok(build.versions.afero && build.versions.sqliteDriver);
    const smoke = run.profileName === "smoke";
    expected.embedded = nodeAgent
      ? { benchtime: smoke ? "100ms" : "300ms", count: smoke ? 1 : 3, cpu: smoke ? "1,2" : "1,4", expectedSamples: smoke ? 162 : 486 }
      : { benchtime: "500ms", count: 3, cpu: "4", expectedSamples: 18,
          pattern: "BenchmarkComparison/stow-(memory|filesystem)/(put|get|quarantine)/1048576B$" };
    const { pattern, benchtime, count, cpu } = expected.embedded;
    assert.deepEqual(run.embedded, { complete: true, args: ["-test.run=^$", `-test.bench=${pattern ?? "^BenchmarkComparison$"}`,
      "-test.benchmem", `-test.benchtime=${benchtime}`, `-test.count=${count}`, `-test.cpu=${cpu}`] });
    if (nodeAgent) {
      expected.agent = { samples: smoke ? 3 : 20, implementationCount: 9, sizes: [4096, 1048576] };
      assert.deepEqual(run.agent, { complete: true, args: ["-test.run=^$", "-test.bench=^BenchmarkAgentStartup$",
        `-test.benchtime=${expected.agent.samples}x`, "-test.count=1", "-test.cpu=1"] });
    }
  } else {
    assert.equal(build.evidenceVersion, 2);
    assert.ok(!("benchmarkModuleSumSha256" in build) && !("embedded" in run) && !("nativeSamples" in run));
    assert.ok(!("afero" in build.versions || "sqliteDriver" in build.versions));
    assert.ok(!files.includes("embedded.txt") && !files.includes("embedded-report.md"));
  }
  if (!expected.agent) assert.ok(!("agent" in run) && !files.includes("agent.txt"));
  if (!nodeAgent) assert.ok(!("nodeAgent" in run) && !files.includes("node-agent.json"));
  assert.deepEqual(profile, expected);
  assert.deepEqual(Object.keys(build.binaries).sort(), binaries.sort());
  Object.values(build.binaries).forEach(digest);
  for (const name of ["node", "go", "java", "s3proxy", "minio", "rustfs", ...(run.version === 2 ? ["blood"] : [])])
    assert.ok(typeof build.versions[name] === "string" && build.versions[name], `missing ${name} version`);
}

const median = values => {
  const sorted = values.toSorted((a, b) => a - b);
  const middle = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
};
const round = x => Math.round(x * 1000) / 1000;
const latency = values => {
  const sorted = values.toSorted((a,b)=>a-b);
  return { samples: sorted.length, medianMs: median(sorted), minMs: sorted[0], maxMs: sorted.at(-1),
    p95Ms: sorted[Math.ceil(sorted.length * .95) - 1] };
};

function startupRows(records, implementations, samples, node) {
  const groups = new Map();
  for (const record of records) {
    assert.equal(record.verified, true);
    positive(record.startupMs);
    assert.ok(Number.isFinite(record.firstWriteMs) && record.firstWriteMs >= record.startupMs);
    if (node) positive(record.peakRssBytes);
    assert.ok(implementations.includes(record.implementation) && [4096, 1048576].includes(record.bytes));
    const key = JSON.stringify([record.implementation, record.bytes]);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(record);
  }
  assert.equal(groups.size, implementations.length * 2);
  return [...groups].map(([key, batch]) => {
    assert.deepEqual(batch.map(r => r.sample).toSorted((a,b) => a-b), Array.from({length: samples}, (_,i) => i));
    const [implementation, bytes] = JSON.parse(key);
    const versions = new Set(batch.map(r => r.sqliteVersion).filter(Boolean));
    assert.ok(versions.size <= 1);
    return { implementation, bytes, startup: latency(batch.map(r => r.startupMs)),
      firstWrite: latency(batch.map(r => r.firstWriteMs)), verified: true,
      ...(node ? { maxPeakRssBytes: Math.max(...batch.map(r => r.peakRssBytes)) } : {}),
      ...(versions.size ? {sqliteVersion: [...versions][0]} : {}) };
  });
}

async function legacyRows(directory, profile) {
  let agent = [];
  if (profile.agent) {
    const text = await readFile(join(directory, "agent.txt"), "utf8");
    assert.ok(!text.includes("FAIL"));
    assert.equal(text.trimEnd().split("\n").at(-1), "PASS");
    const records = text.split("\n").filter(line => line.startsWith("AGENT_SAMPLE ")).map(line => JSON.parse(line.slice(13)));
    agent = startupRows(records, goStores, profile.agent.samples, false);
  }
  const groups = new Map();
  const text = await readFile(join(directory, "embedded.txt"), "utf8");
  const pattern = /^BenchmarkComparison\/([^/]+)\/([^/]+)\/(\d+)B(?:-(\d+))?\s+(\d+)\s+([\d.]+) ns\/op\s+([\d.]+) MB\/s\s+(\d+) B\/op\s+(\d+) allocs\/op\s*$/;
  let nativeSamples = 0;
  for (const line of text.split("\n")) {
    if (!line.startsWith("Benchmark")) continue;
    const match = line.match(pattern);
    assert.ok(match, `unrecognized benchmark row: ${line}`);
    const [, implementation, workload, bytes, cpu, iterations, ns, mb, allocated, allocs] = match;
    assert.ok((profile.agent ? goStores : profile.targets).includes(implementation));
    assert.ok(profile.workloads.includes(workload) && (profile.agent ? [4096,1048576,8388608] : profile.sizes).includes(Number(bytes)));
    assert.ok(profile.embedded.cpu.split(",").includes(cpu ?? "1"));
    [iterations, ns, mb].forEach(value => positive(Number(value)));
    for (const field of [iterations, allocated, allocs]) assert.ok(Number.isSafeInteger(Number(field)));
    const key = JSON.stringify([implementation, workload, Number(bytes), Number(cpu ?? 1)]);
    const values = groups.get(key) ?? [];
    values.push({ iterations: Number(iterations), ns: Number(ns), mib: Number(mb) * 1e6 / 1048576, allocated: Number(allocated), allocs: Number(allocs) });
    groups.set(key, values); nativeSamples++;
  }
  assert.equal(nativeSamples, profile.embedded.expectedSamples);
  assert.ok(!text.includes("FAIL"));
  assert.ok(text.trimEnd().split("\n").at(-1) === "PASS");
  const embedded = [...groups].map(([key, values]) => {
    assert.equal(values.length, profile.embedded.count);
    const [implementation, workload, bytes, cpu] = JSON.parse(key);
    return { implementation, workload, bytes, cpu, repetitions: values.length,
      medianNsPerOp: round(median(values.map(v => v.ns))),
      payloadMiBPerSecond: round(median(values.map(v => v.mib))),
      minPayloadMiBPerSecond: round(Math.min(...values.map(v => v.mib))),
      maxPayloadMiBPerSecond: round(Math.max(...values.map(v => v.mib))),
      medianAllocatedBytesPerOp: median(values.map(v => v.allocated)),
      medianAllocationsPerOp: median(values.map(v => v.allocs)) };
  });
  return { nativeSamples, agent, embedded };
}

function validateWindow(window, seconds) {
  assert.equal(window.measuredSeconds, seconds);
  assert.equal(window.failed, 0);
  assert.equal(window.dropped, 0);
  assert.ok(Array.isArray(window.perSecond) && window.perSecond.length > 0);
  const totals = { offered: 0, dropped: 0, failed: 0, successful: 0 };
  let previous = -1;
  for (const bucket of window.perSecond) {
    // runLoad omits idle seconds and counts completions only through the deadline.
    assert.ok(Number.isInteger(bucket.second) && bucket.second > previous && bucket.second < seconds);
    previous = bucket.second;
    for (const key of Object.keys(totals)) {
      assert.ok(Number.isSafeInteger(bucket[key]) && bucket[key] >= 0, key);
      totals[key] += bucket[key];
    }
  }
  assert.deepEqual(totals, { offered: window.offered, dropped: window.dropped, failed: window.failed,
    successful: window.windowSuccessful });
  assert.equal(window.successful, window.offered); // Includes drain; failures and drops are forbidden.
  assert.ok(window.windowSuccessful > 0 && window.windowSuccessful <= window.successful);
}

export async function analyze(directory) {
  const read = name => json(join(directory, name));
  const [run, profile, suite, summary] = await Promise.all(["run.json", "profile.json", "s3/suite.json", "s3/summary.json"].map(read));
  await validateRun(directory, run, profile, suite);
  const legacy = run.version === 1;
  const extra = legacy ? await legacyRows(directory, profile) : {};
  let nodeAgent = [];
  if (profile.nodeAgent) {
    const evidence = await read("node-agent.json");
    assert.equal(evidence.version, 1);
    assert.equal(evidence.complete, true);
    assert.deepEqual(run.nodeAgent, { complete: true, samples: evidence.results.length });
    const names = [...nodeAgentImplementations];
    if (legacy && !suite.versions.blood) names[0] = "stow-wasm-memory";
    nodeAgent = startupRows(evidence.results, names, profile.nodeAgent.samples, true);
  }

  const cases = new Map();
  for (const scenario of scenarios(suite.config)) {
    for (let repetition = 1; repetition <= profile.repetitions; repetition++) {
      for (const implementation of profile.targets) {
        const {workload, bytes, concurrency, rate} = scenario;
        cases.set(`${implementation}-${workload}-${bytes}-c${concurrency}-r${rate}-${repetition}.json`, {
          repetition, scenario: { ...scenario, implementation, backend: implementation.endsWith("-memory") ? "memory" : "filesystem" },
        });
      }
    }
  }
  assert.deepEqual(run.s3, { complete: true, runs: cases.size, acceptable: true });
  assert.equal(suite.results.length, cases.size);
  const resources = [];
  for (const indexed of suite.results) {
    const expected = cases.get(indexed.rawFile);
    assert.ok(expected && cases.delete(indexed.rawFile), "unexpected or repeated S3 case");
    assert.deepEqual(indexed.scenario, expected.scenario);
    if (!legacy || "repetition" in indexed) assert.equal(indexed.repetition, expected.repetition);
    const raw = await read("s3/" + indexed.rawFile);
    const { samples, ...stats } = raw.resources;
    const { perSecond, ...load } = raw.load;
    assert.deepEqual(indexed, { ...raw, load, resources: stats, rawFile: indexed.rawFile });
    validateWindow(raw.load, profile.durationSeconds);
    if (profile.warmupSeconds) validateWindow(raw.warmup, profile.warmupSeconds);
    else assert.equal(raw.warmup, null);
    assert.equal(raw.verification.complete, true);
    assert.equal(raw.verification.verifiedObjects, profile.retainedObjects + (raw.scenario.workload === "put" ? raw.scenario.concurrency : 0));
    assert.equal(raw.verification.algorithm, "SHA-256");
    assert.deepEqual(raw.verification.unknownOutcomeKeys, []);
    assert.equal(raw.leftovers.count, 0);
    assert.equal(raw.leftovers.truncated, false);
    assert.equal(raw.resources.diskHeadroomMaintained, true);
    assert.ok(raw.resources.minimumSampledDiskAvailableBytes >= suite.config.minFreeDiskBytes);
    positive(raw.startupMs);
    assert.equal(raw.firstWriteVerified, true);
    assert.equal(raw.firstWriteBytes, 4096);
    assert.ok(Number.isFinite(raw.firstWriteMs) && raw.firstWriteMs >= raw.startupMs);
    assert.ok(Array.isArray(samples) && samples.length >= 2);
    assert.equal(Math.min(...samples.map(s => s.diskAvailableBytes)), stats.minimumSampledDiskAvailableBytes);
    positive(stats.intervalSeconds);
    positive(load.filesPerSecond);
    const operations = raw.scenario.workload === "quarantine" ? ["delete", "get", "put", "verdict"] : [raw.scenario.workload];
    assert.deepEqual(Object.keys(raw.measurements.operations).sort(), operations);
    for (const op of Object.values(raw.measurements.operations)) {
      assert.equal(op.failed, 0);
      assert.ok(Number.isFinite(op.requestsPerSecond));
    }
    const stat = text => Object.fromEntries(text.split("\n").map(line => { const [key, value] = line.split(/\s+/); return [key, Number(value)]; }));
    const first = raw.resources.samples[0], last = raw.resources.samples.at(-1);
    const throttling = key => {
      const a = stat(first[key].cpuStat), b = stat(last[key].cpuStat);
      const periods = b.nr_periods - a.nr_periods;
      return { periods, throttledPeriods: b.nr_throttled - a.nr_throttled,
        throttledPeriodPercent: periods ? round((b.nr_throttled - a.nr_throttled) / periods * 100) : 0,
        cumulativeThrottledSeconds: round((b.throttled_usec - a.throttled_usec) / 1e6) };
    };
    resources.push({ rawFile: indexed.rawFile, ...raw.scenario,
      serverAverageCpuPercent: round(raw.resources.serverAverageCpuPercent),
      generatorAverageCpuPercent: round(raw.resources.generatorCpuSeconds / raw.resources.intervalSeconds * 100),
      generatorEventLoopMaxMs: round(raw.resources.generatorEventLoopDelayMs.max),
      targetThrottling: throttling("cgroup"), generatorThrottling: throttling("generatorCgroup"),
      minimumDiskAvailableMiB: round(raw.resources.minimumSampledDiskAvailableBytes / 1048576),
      serverHighWaterRssMiB: round(raw.resources.serverHighWaterRssBytes / 1048576),
      startupMs: round(raw.startupMs), ...(profile.nodeAgent ? { firstWriteMs: raw.firstWriteMs, firstWriteVerified: true, firstWriteBytes: raw.firstWriteBytes } : {}) });
  }
  for (const row of resources) {
    for (const value of Object.values(row).flatMap(v => typeof v === "object" ? Object.values(v) : v))
      if (typeof value === "number") assert.ok(Number.isFinite(value) && value >= 0);
  }
  assert.deepEqual(summary.rows, summarizeRuns(suite.results));
  for (const row of summary.rows) {
    for (const [key,value] of Object.entries(row)) if (typeof value !== "string" && typeof value !== "boolean") assert.ok(Number.isFinite(value), key);
  }
  const serverAgent = profile.nodeAgent ? suite.targets.map(implementation=>{
    const records = suite.results.filter(r=>r.scenario.implementation === implementation);
    return { implementation, bytes: 4096, startup: latency(records.map(r=>r.startupMs)),
      firstWrite: latency(records.map(r=>r.firstWriteMs)), verified: true };
  }) : [];
  const analysis = { complete: true, sameBuild: true, s3Runs: resources.length, resources, serverAgent, nodeAgent, ...extra };
  return { run, profile, suite, summary, analysis };
}

if (import.meta.main) {
  const directory = resolve(process.argv[2]);
  const { run, profile, analysis } = await analyze(directory);
  const output = { checkedAt: new Date().toISOString(), evidenceVersion: run.version, runId: run.runId, ...analysis };
  await writeFile(join(directory, "analysis.json"), JSON.stringify(output, null, 2) + "\n");
  if (run.version === 1) {
    const { embedded } = analysis;
    await writeFile(join(directory, "embedded-report.md"), [
      "# Embedded storage comparison", "",
      `Exploratory: ${profile.embedded.count} repetitions, ${profile.embedded.benchtime} per Go benchmark, CPU settings ${profile.embedded.cpu}.`, "",
      "Rates below convert Go's decimal MB/s to binary MiB/s. Reads include SHA-256 verification. Quarantine counts input payload once per completed workflow.",
      "Filesystem rows use ephemeral runner storage. Temporary files and Afero omit the sync guarantees of the atomic-file baseline; Stow also maintains object metadata and admission state.", "",
      "| Implementation | Workload | Bytes/file | CPU | Payload MiB/s (min–max) | Allocated B/op | Allocations/op |",
      "|---|---|---:|---:|---:|---:|---:|",
      ...embedded.map(r => `| ${r.implementation} | ${r.workload} | ${r.bytes} | ${r.cpu} | ${r.payloadMiBPerSecond} (${r.minPayloadMiBPerSecond}–${r.maxPayloadMiBPerSecond}) | ${r.medianAllocatedBytesPerOp} | ${r.medianAllocationsPerOp} |`), "",
      "Allocation counts describe Go heap allocation per operation; they do not measure retained memory, process RSS or a memory leak.", "",
    ].join("\n"));
  }
  console.log(JSON.stringify({ complete: true, evidenceVersion: run.version, s3Runs: analysis.s3Runs, sameBuild: true }));
}
