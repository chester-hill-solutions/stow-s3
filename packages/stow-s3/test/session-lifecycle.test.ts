import assert from "node:assert/strict";
import { once } from "node:events";
import { spawnReadyChild } from "./ready-fixture.ts";
import { waitForReady } from "../dist/ready-reader.js";
import { execFileSync, spawn } from "node:child_process";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { access, mkdtemp, rm } from "node:fs/promises";
import { describe, it } from "node:test";
import { setImmediate } from "node:timers/promises";
import { ListBucketsCommand, PutObjectCommand } from "@aws-sdk/client-s3";
import { openStow } from "../dist/session.js";
import { StowProtocolError, withStow } from "../dist/index.js";
import { stowBinaryAvailable } from "../dist/bin.js";

// The release gate for session lifecycle: sessions must not leak processes or
// directories, and parallel sessions must not collide. This is what makes
// "disposable" a measured property rather than an intention.
const session = { skip: !stowBinaryAvailable() };

function childProcessCount(): number {
  try {
    return execFileSync("pgrep", ["-P", String(process.pid)], { encoding: "utf8" })
      .split("\n")
      .filter((line) => line.trim().length > 0).length;
  } catch {
    return 0;
  }
}

async function assertRemoved(directories: string[]): Promise<void> {
  for (const directory of directories) {
    await assert.rejects(access(directory), (error: unknown) => {
      assert.equal((error as { code?: string }).code, "ENOENT", `${directory} still exists`);
      return true;
    });
  }
}

for (const mode of ["late", "queued before readiness", "queued before abort"]) {
  it(`guards a readiness pipe error (${mode}) until close`, async () => {
    const { child, pipe, close } = spawnReadyChild();
    const controller = new AbortController();
    try {
      assert.ok(pipe);
      const pending = waitForReady(child, 2000, controller.signal);
      if (mode !== "late") pipe.destroy(new Error("queued pipe error"));
      if (mode === "queued before abort") controller.abort();
      else child.stdout.emit("data", Buffer.from("STOW_READY endpoint=http://localhost access_key=a secret_key=b mode=local\n"));
      const guards = pipe.listenerCount("error");
      if (!guards) pipe.once("error", () => {});
      if (mode === "queued before abort") await assert.rejects(pending, { code: "cancelled" });
      else await pending;
      assert.equal(guards, 1);
      assert.equal(pipe.listenerCount("data"), 0);
      if (mode === "late") pipe.destroy(new Error("late pipe error"));
    } finally {
      await close();
    }
    assert.equal(pipe.listenerCount("error"), 0);
  });
}

for (const before of [true, false]) {
  it(`handles ENOENT when aborted ${before ? "before" : "after"} attaching the reader`, async t => {
    const dir = await mkdtemp(join(tmpdir(), "stow-absent-"));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const controller = new AbortController();
    const child = spawn(join(dir, "absent"));
    if (before) controller.abort();
    const pending = waitForReady(child, 10_000, controller.signal);
    controller.abort();
    const guarded = child.listenerCount("error");
    // Catch the real next-tick error even when the reader drops its listener.
    const failed = once(child, "error");
    await assert.rejects(pending, { code: "cancelled" });
    const [error] = await failed;
    assert.equal(error.code, "ENOENT");
    assert.ok(guarded > 0);
    assert.equal(child.listenerCount("error"), 0);
    assert.equal(child.listenerCount("exit"), 0);
  });
}

it("honors the original signal when a named session is cancelled during acquisition", async t => {
  const dataDir = await mkdtemp(join(tmpdir(), "stow-named-"));
  t.after(() => rm(dataDir, { recursive: true, force: true }));
  const controller = new AbortController();
  const options = { dataDir, bucket: "cancel-session", signal: controller.signal };
  const pending = withStow(() => assert.fail("cancelled session reached the callback"), options);
  options.signal = new AbortController().signal;
  controller.abort();
  await assert.rejects(pending, (error: unknown) =>
    error instanceof StowProtocolError && error.code === "cancelled",
  );
  await access(dataDir);
});

async function openParallel<T extends { close(): Promise<void> }>(count: number, open: (index: number) => Promise<T>) {
  const attempts = Array.from({ length: count }, async (_, index) => open(index));
  try {
    return await Promise.all(attempts);
  } catch (error) {
    // A sibling may still become ready after the first startup failure.
    await Promise.allSettled(attempts.map(async attempt => (await attempt).close()));
    throw error;
  }
}

it("closes early and late parallel sessions before reporting the original startup failure", async () => {
  const failure = new Error("injected startup failure");
  const closed: number[] = [];
  const pending = openParallel(3, async index => {
    if (index === 1) throw failure;
    if (index === 2) await setImmediate();
    return {
      async close() {
        await setImmediate();
        closed.push(index);
        if (index === 0) throw new Error("injected close failure");
      },
    };
  });
  await assert.rejects(pending, (error: unknown) => error === failure);
  assert.deepEqual(closed.sort((a, b) => a - b), [0, 2]);
});

describe("session lifecycle", session, () => {
  it("captures named storage and limits synchronously and preserves them after a synchronous callback", async t => {
    const dataDir = await mkdtemp(join(tmpdir(), "stow-named-"));
    t.after(() => rm(dataDir, { recursive: true, force: true }));
    const options = {
      dataDir,
      bucket: "original-session",
      maxRequestBytes: 4096,
      maxConcurrentRequests: 3,
      signal: new AbortController().signal,
    };
    const pending = withStow((env) => {
      assert.equal(env.bucket, "original-session");
      assert.equal(env.handoff().STOW_BUCKET, "original-session");
      const limits = env.capabilities();
      assert.equal(limits.maxRequestBytes, 4096);
      assert.equal(limits.maxConcurrentRequests, 3);
      return env.dataDir;
    }, options);
    options.dataDir = join(dataDir, "other");
    options.bucket = "replacement-session";
    options.maxRequestBytes = 8192;
    options.maxConcurrentRequests = 5;
    options.signal = AbortSignal.abort();

    assert.equal(await pending, dataDir);
    await access(dataDir);
  });

  it("leaks no processes or directories across 100 sequential sessions", { timeout: 300_000 }, async () => {
    const processesBefore = childProcessCount();
    const directories: string[] = [];

    for (let index = 0; index < 100; index += 1) {
      const env = await openStow();
      directories.push(env.dataDir);
      await env.s3.send(
        new PutObjectCommand({ Bucket: env.bucket, Key: `k-${index}`, Body: `value-${index}` }),
      );
      await env.close();
    }

    assert.equal(
      childProcessCount(),
      processesBefore,
      "every server process must be reaped after its session closes",
    );
    // Each session's own directory rather than a snapshot of /tmp, so a
    // concurrently running suite cannot make this flaky.
    await assertRemoved(directories);
  });

  it("gives 100 parallel sessions unique endpoints, buckets, and credentials", { timeout: 300_000 }, async () => {
    const processesBefore = childProcessCount();
    const sessions = await openParallel(100, () => openStow());
    const directories = sessions.map((env) => env.dataDir);

    try {
      const endpoints = new Set(sessions.map((env) => env.endpoint));
      const buckets = new Set(sessions.map((env) => env.bucket));
      assert.equal(endpoints.size, 100, "each session must get its own port");
      assert.equal(buckets.size, 100, "each session must get its own bucket");
      assert.equal(new Set(directories).size, 100, "each session must get its own directory");

      // Credentials are generated per process, so they must differ too.
      const secrets = new Set(sessions.map((env) => env.handoff().AWS_SECRET_ACCESS_KEY));
      assert.equal(secrets.size, 100, "each session must get its own credentials");

      // Every session must be usable and see only its own bucket.
      for (const env of sessions) {
        const listed = await env.s3.send(new ListBucketsCommand({}));
        assert.deepEqual(listed.Buckets?.map((entry) => entry.Name), [env.bucket]);
      }
    } finally {
      await Promise.all(sessions.map((env) => env.close()));
    }

    assert.equal(childProcessCount(), processesBefore, "no process may survive the parallel run");
    await assertRemoved(directories);
  });
});
