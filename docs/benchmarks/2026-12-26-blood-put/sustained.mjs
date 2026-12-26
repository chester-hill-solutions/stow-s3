// Reproduce one sustained trial. Run with a local Stow executable; see README.md.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, rm } from "node:fs/promises";
import { Agent, request } from "node:http";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { basename, join, resolve } from "node:path";
import { Stow } from "../../../packages/stow-s3/dist/index.js";
import { waitForReady } from "../../../packages/stow-s3/dist/ready-reader.js";
import { stopChild } from "../../../packages/stow-s3/dist/start.js";

const require = createRequire(new URL("../../../packages/stow-s3/package.json", import.meta.url));
const { S3Client, CreateBucketCommand, PutObjectCommand, GetObjectCommand } = require("@aws-sdk/client-s3");
const { NodeHttpHandler } = require("@smithy/node-http-handler");

const [binary, bytes = "1048576", mode = "forward", shards = "auto"] = process.argv.slice(2);
if (!binary || !["1024", "1048576"].includes(bytes) || !["forward", "reverse"].includes(mode) ||
    !["auto", "1"].includes(shards) || process.argv.length > 6) {
  throw new Error("Usage: node sustained.mjs BINARY [1048576|1024] [forward|reverse] [auto|1]");
}

const size = Number(bytes);
const n = 16;
const Bucket = "bench-stow";
const phases = ["send", "verify", "replay"];
if (mode === "reverse") phases.reverse();

// Capture the SDK's first signed object PUT and keep it in memory for replay.
// A replacement socket would change which shard serves this key.
class TrackedAgent extends Agent {
  socketsUsed = new Set();
  addRequest(req, options) {
    if (!this.put && req.method === "PUT" && req.path.includes("chunk-")) {
      this.put = { method: req.method, path: req.path, headers: req.getHeaders() };
    }
    req.on("socket", socket => this.socketsUsed.add(socket));
    return super.addRequest(req, options);
  }
}

function connection(config, index) {
  const agent = new TrackedAgent({ keepAlive: true, maxSockets: 1 });
  const client = new S3Client({
    ...config, maxAttempts: 1, requestChecksumCalculation: "WHEN_SUPPORTED",
    requestHandler: new NodeHttpHandler({ httpAgent: agent }),
  });
  const Key = `chunk-${index}`;
  const Body = Buffer.alloc(size, 0x61 + index);
  const etag = `"${createHash("md5").update(Body).digest("hex")}"`;
  return {
    agent, client,
    async send() {
      const result = await client.send(new PutObjectCommand({ Bucket, Key, Body }));
      assert.equal(result.ETag, etag);
    },
    async verify() {
      const result = await client.send(new GetObjectCommand({ Bucket, Key }));
      assert.deepEqual(Buffer.from(await result.Body.transformToByteArray()), Body);
    },
    replay() {
      return new Promise((done, reject) => {
        const req = request(config.endpoint, { ...agent.put, agent }, response => {
          response.on("error", reject);
          response.on("end", () => {
            if (response.statusCode === 200 && response.headers.etag === etag) done();
            else reject(new Error(`Replay failed for ${Key}: HTTP ${response.statusCode} or unexpected ETag`));
          });
          response.resume();
        });
        req.on("error", reject);
        req.setTimeout(10_000, () => req.destroy(new Error("Replay timed out")));
        req.end(Body);
      });
    },
  };
}

function cpuSeconds(pid) {
  const time = execFileSync("ps", ["-o", "time=", "-p", String(pid)], { encoding: "utf8" });
  return time.trim().split(":").reduce((sum, part) => sum * 60 + Number(part), 0);
}

async function measure(pid, clients, phase) {
  const times = [];
  const serverStart = cpuSeconds(pid);
  const clientStart = process.cpuUsage();
  const start = performance.now();
  const counts = await Promise.all(clients.map(async entry => {
    let count = 0;
    do {
      const before = performance.now();
      await entry[phase]();
      times.push(performance.now() - before);
      count++;
    } while (performance.now() < start + 1500);
    return count;
  }));
  const elapsedMs = performance.now() - start;
  const cpu = process.cpuUsage(clientStart);
  const serverSeconds = cpuSeconds(pid) - serverStart;
  await Promise.all(clients.map(c => c.verify()));
  const sockets = new Set();
  for (const { agent } of clients) {
    assert.equal(agent.socketsUsed.size, 1);
    const [socket] = agent.socketsUsed;
    assert.ok(!socket.destroyed);
    sockets.add(socket);
  }
  assert.equal(sockets.size, n);
  times.sort((a, b) => a - b);
  const count = times.length;
  const round = value => Number(value.toFixed(4));
  console.log(JSON.stringify({
    binary: basename(binary), n, size, shards, mode, phase, sockets: sockets.size, count,
    elapsedMs: round(elapsedMs), mib: round(count * size / 1048576 * 1000 / elapsedMs),
    serverCores: round(serverSeconds * 1000 / elapsedMs), clientCores: round((cpu.user + cpu.system) / 1000 / elapsedMs),
    serverUs: round(serverSeconds * 1e6 / count),
    p50: round(times[Math.floor(count * 0.50)]), p95: round(times[Math.floor(count * 0.95)]),
    counts, minCount: Math.min(...counts), maxCount: Math.max(...counts),
  }));
}

// Pin the executable directly, including for the historical Go server. Keep
// cloud credentials and caller-provided Stow configuration out of the child.
const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^(STOW_|AWS_)/.test(name)));
if (shards === "1") env.STOW_HTTP_SHARDS = "1";
const dir = await mkdtemp(join(tmpdir(), "stow-sustained-"));
const server = spawn(resolve(binary), ["serve", "--port", "0", "--backend", "memory", "--data-dir", dir],
  { env, stdio: ["ignore", "pipe", "pipe"] });
const clients = [];
try {
  const { line, message } = await waitForReady(server);
  assert.match(line.endpoint, /^http:\/\/127\.0\.0\.1:\d+$/);
  const config = Stow.awsSdkV3Config({ ...line, region: message.region });
  for (let i = 0; i < n; i++) clients.push(connection(config, i));
  await clients[0].client.send(new CreateBucketCommand({ Bucket }));
  await Promise.all(clients.map(c => c.send()));
  for (const { agent } of clients) {
    assert.ok(agent.put.headers.authorization?.startsWith("AWS4-HMAC-SHA256 "));
    assert.match(agent.put.headers["x-amz-content-sha256"], /^[a-f0-9]{64}$/);
    assert.ok(agent.put.headers["x-amz-checksum-crc32"]);
  }
  for (let i = 0; i < 2; i++) {
    await Promise.all(clients.map(c => c.send()));
    await Promise.all(clients.map(c => c.verify()));
  }
  for (const phase of phases) await measure(server.pid, clients, phase);
} finally {
  for (const { client } of clients) client.destroy();
  try {
    await stopChild(server);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
}
