import assert from "node:assert/strict";
import { ChildProcess } from "node:child_process";
import { getEventListeners } from "node:events";
import fs from "node:fs";
import { access, lstat, mkdir, mkdtemp, readFile, realpath, rename, rm, symlink, writeFile } from "node:fs/promises";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import { describe, it, type TestContext } from "node:test";
import { S3Client } from "@aws-sdk/client-s3";
import { openStow, withStow, type StowSession } from "../dist/session.js";
import { stowBinaryAvailable } from "../dist/bin.js";

const session = { skip: !stowBinaryAvailable() };
type WithInstance = StowSession & { instance: { stop: () => Promise<void> } };

// Only rename directories inside this test's private tree. Restore TMPDIR even
// if acquisition fails before there is a session to close.
async function fixture(t: TestContext) {
  const base = await realpath(await mkdtemp(join(tmpdir(), "session-close-")));
  const parent = join(base, "parent");
  const previous = process.env.TMPDIR;
  const releases: Array<() => Promise<void>> = [];
  t.after(async () => {
    if (previous === undefined) delete process.env.TMPDIR;
    else process.env.TMPDIR = previous;
    t.mock.restoreAll();
    syncBuiltinESMExports();
    for (const release of releases) await release();
    await rm(base, { recursive: true, force: true });
  });
  await mkdir(parent);
  process.env.TMPDIR = parent;
  return { base, parent, releases };
}

// Capture the real methods before injecting failures. Always reap the child
// before the fixture tree is removed, even when the substituted stop rejected.
async function openBroken(t: TestContext, breakClient: boolean, breakServer: boolean) {
  const { parent, releases } = await fixture(t);
  const stow = await openStow() as WithInstance;
  const realStop = stow.instance.stop.bind(stow.instance);
  const realDestroy = stow.s3.destroy.bind(stow.s3);
  releases.push(async () => {
    try { realDestroy(); } finally { await realStop(); }
  });
  const destroy = t.mock.method(stow.s3, "destroy", async () => {
    if (breakClient) throw new Error("client destroy failed");
    realDestroy();
  });
  const stop = t.mock.method(stow.instance, "stop", async () => {
    if (breakServer) throw new Error("server stop failed");
    await realStop();
    await access(stow.dataDir);
  });
  assert.equal(dirname(stow.dataDir), parent);
  return { stow, destroy, stop };
}

function errorText(error: unknown): string {
  if (error instanceof AggregateError) return [error.message, ...error.errors.map(errorText)].join("; ");
  if (error instanceof Error) return `${error.message} ${errorText(error.cause)}`;
  return String(error);
}

function reports(...details: string[]) {
  return (error: unknown) => {
    assert.ok(error instanceof Error);
    const text = errorText(error);
    for (const detail of details) assert.ok(text.includes(detail), `missing ${detail} in ${text}`);
    return true;
  };
}

// Observe only the two directory opens within the fixture. Other file activity
// (including binary resolution) must continue through the real builtins.
function trackPins(t: TestContext, parent: string, failRoot = false) {
  const { openSync, closeSync } = fs;
  const pinned = new Map<number, string>();
  const closed: string[] = [];
  let root = "";
  t.mock.method(fs, "openSync", (...args: Parameters<typeof openSync>) => {
    const [path, flags] = args;
    if (typeof path !== "string" || (path !== parent && dirname(path) !== parent)) {
      return openSync(...args);
    }
    assert.equal(typeof flags, "number");
    assert.ok(Number(flags) & fs.constants.O_NOFOLLOW);
    assert.ok(Number(flags) & fs.constants.O_DIRECTORY);
    if (path !== parent) {
      root = path;
      if (failRoot) throw new Error("root pin failed");
    }
    const fd = openSync(...args);
    pinned.set(fd, path);
    return fd;
  });
  t.mock.method(fs, "closeSync", (fd: number) => {
    closeSync(fd);
    const path = pinned.get(fd);
    if (path) {
      closed.push(path);
      pinned.delete(fd);
    }
  });
  syncBuiltinESMExports();
  return { pinned, closed, get root() { return root; } };
}

async function assertSessionRemoved(parent: string, pins: ReturnType<typeof trackPins>) {
  assert.deepEqual(pins.closed.sort(), [parent, pins.root].sort());
  await assert.rejects(lstat(pins.root), { code: "ENOENT" });
}

describe("session close", session, () => {
  it("still stops the server and removes the directory when client destruction fails", async (t) => {
    const { stow, stop } = await openBroken(t, true, false);
    await assert.rejects(stow.close(), /client destroy failed/);
    assert.equal(stop.mock.callCount(), 1);
    await assert.rejects(lstat(stow.dataDir), { code: "ENOENT" });
  });

  for (const breakClient of [false, true]) {
    it(`retains the directory on uncertain stop${breakClient ? " and reports both failures" : ""}`, async (t) => {
      const { stow } = await openBroken(t, breakClient, true);
      const failures = ["server stop failed", stow.dataDir];
      if (breakClient) failures.push("client destroy failed");
      await assert.rejects(stow.close(), reports(...failures));
      assert.ok((await lstat(stow.dataDir)).isDirectory());
    });
  }


  it("does not treat a fulfilled stop without child exit as proof", async t => {
    const { stow, stop } = await openBroken(t, false, false);
    stop.mock.mockImplementation(async () => {});
    await assert.rejects(stow.close(), reports(stow.dataDir, "shutdown is unconfirmed"));
    await access(stow.dataDir);
  });
});

function primaryFirst(primary: Error, cleanup: Error) {
  return (error: unknown) => {
    assert.ok(error instanceof AggregateError);
    assert.deepEqual(error.errors, [primary, cleanup]);
    assert.equal(error.cause, primary);
    return true;
  };
}

function stallSend(t: TestContext, stage: number, stall: () => Promise<never>) {
  const observed: { calls: number; signal?: AbortSignal } = { calls: 0 };
  t.mock.method(S3Client.prototype, "send", async (_command: unknown, options?: { abortSignal?: AbortSignal }) => {
    if (++observed.calls !== stage) return {};
    observed.signal = options?.abortSignal;
    return stall();
  });
  return observed;
}

describe("session startup", session, () => {
  it("preserves a failed first send if cancellation arrives during client cleanup", async t => {
    const { parent } = await fixture(t);
    const pins = trackPins(t, parent);
    const primary = new Error("request failed");
    const controller = new AbortController();
    t.mock.method(S3Client.prototype, "send", async () => { throw primary; });
    const { destroy } = S3Client.prototype;
    t.mock.method(S3Client.prototype, "destroy", function (this: S3Client) {
      controller.abort();
      destroy.call(this);
    });
    await assert.rejects(openStow({ signal: controller.signal }), error => error === primary);
    await assertSessionRemoved(parent, pins);
  });

  it("keeps startup as the cause when shutdown also fails", async t => {
    const { parent } = await fixture(t);
    const pins = trackPins(t, parent);
    const primary = new Error("bucket failed");
    const cleanup = new Error("shutdown failed");
    t.mock.method(S3Client.prototype, "send", async () => { throw primary; });
    const { kill } = ChildProcess.prototype;
    t.mock.method(ChildProcess.prototype, "kill", function (this: ChildProcess) {
      // Report shutdown failure only once the real child has exited.
      this.prependOnceListener("exit", () => this.emit("error", cleanup));
      return kill.call(this);
    });
    await assert.rejects(openStow(), primaryFirst(primary, cleanup));
    await assertSessionRemoved(parent, pins);
  });

  for (const stage of [1, 2]) {
    it(`aborts bucket send ${stage} when the shared startup deadline expires`, async t => {
      const { parent } = await fixture(t);
      const pins = trackPins(t, parent);
      const now = Date.now();
      const observed = stallSend(t, stage, () => {
        // Exhaust the startup budget without depending on child startup speed.
        t.mock.method(Date, "now", () => now + 60_000);
        return new Promise(() => {});
      });
      const controller = new AbortController();
      await assert.rejects(openStow({ timeoutMs: 30_000, signal: controller.signal }),
        stage === 1 ? /Timed out creating/ : /Timed out confirming/);
      assert.equal(observed.calls, stage);
      assert.ok(observed.signal?.aborted);
      assert.equal(controller.signal.aborted, false);
      assert.equal(getEventListeners(controller.signal, "abort").length, 0);
      await assertSessionRemoved(parent, pins);
    });

    it(`reports cancellation and closes pins during bucket setup step ${stage}`, async t => {
      const { parent } = await fixture(t);
      const pins = trackPins(t, parent);
      const controller = new AbortController();
      let calls = 0;
      t.mock.method(S3Client.prototype, "send", async () => {
        if (++calls === stage) {
          controller.abort();
          if (stage === 1) throw new Error("request interrupted");
        }
        return {};
      });
      await assert.rejects(openStow({ signal: controller.signal }).then(s => s.close()), { code: "cancelled" });
      assert.equal(calls, stage);
      await assertSessionRemoved(parent, pins);
    });

    for (const inside of [true, false]) {
      it(`cancels ${inside ? "inside" : "after"} unresolved bucket send ${stage} and awaits exit`, async t => {
        const { parent } = await fixture(t);
        const pins = trackPins(t, parent);
        const controller = new AbortController();
        if (!inside && typeof AbortSignal.any === "function") {
          // A prior listener on the caller's signal must not strand either send.
          controller.signal.addEventListener("abort", event => event.stopImmediatePropagation(), { once: true });
        }
        const kill = t.mock.method(ChildProcess.prototype, "kill");
        const destroy = t.mock.method(S3Client.prototype, "destroy");
        let fallback: NodeJS.Timeout | undefined;
        let released = false;
        const observed = stallSend(t, stage, () => {
          if (inside) controller.abort();
          else setImmediate(() => controller.abort());
          // Bound a regression without leaving the server or directory behind.
          return new Promise((_, reject) => {
            fallback = setTimeout(() => {
              released = true;
              reject(new Error("send released by test"));
            }, 2000);
          });
        });
        try {
          await assert.rejects(openStow({ signal: controller.signal }).then(s => s.close()), { code: "cancelled" });
        } finally {
          clearTimeout(fallback);
        }
        assert.equal(released, false, "startup waited for the stalled send");
        assert.equal(observed.calls, stage);
        assert.ok(observed.signal?.aborted);
        assert.equal(getEventListeners(controller.signal, "abort").length, 0);
        assert.equal(getEventListeners(observed.signal, "abort").length, 0);
        assert.equal(destroy.mock.callCount(), stage);
        const child = kill.mock.calls[0]?.this;
        assert.ok(child instanceof ChildProcess && (child.exitCode !== null || child.signalCode !== null));
        assert.equal(child.stdout?.listenerCount("data"), 0);
        assert.equal(child.stderr?.listenerCount("data"), 0);
        await assertSessionRemoved(parent, pins);
      });
    }

    it(`keeps the bucket failure first when client ${stage} destruction fails`, async t => {
      const { parent } = await fixture(t);
      const pins = trackPins(t, parent);
      const primary = new Error("bucket failed");
      const cleanup = new Error("destroy failed");
      let calls = 0;
      t.mock.method(S3Client.prototype, "send", async () => {
        if (++calls === stage) throw primary;
        return {};
      });
      const { destroy } = S3Client.prototype;
      t.mock.method(S3Client.prototype, "destroy", function (this: S3Client) {
        destroy.call(this);
        if (calls === stage) throw cleanup;
      });
      await assert.rejects(openStow(), primaryFirst(primary, cleanup));
      await assertSessionRemoved(parent, pins);
    });
  }

  it("keeps the callback as cause when session cleanup fails", async t => {
    const { parent } = await fixture(t);
    const pins = trackPins(t, parent);
    const primary = new Error("callback failed");
    await assert.rejects(withStow(() => {
      fs.writeFileSync(join(pins.root, "keep"), "foreign");
      throw primary;
    }), (error: unknown) => {
      assert.ok(error instanceof AggregateError);
      assert.equal(error.errors[0], primary);
      assert.equal(error.cause, primary);
      return reports("ENOTEMPTY")(error);
    });
    assert.equal(pins.pinned.size, 0);
  });
});

describe("session directory ownership", session, () => {
  it("retains an empty directory substituted with a symlink", async t => {
    const { base } = await fixture(t);
    const stow = await openStow();
    const moved = join(base, "moved");
    try {
      await rename(stow.dataDir, moved);
      await symlink(moved, stow.dataDir, "dir");
    } finally {
      await assert.rejects(stow.close(), reports(stow.dataDir, "directory identity changed"));
    }
    assert.ok((await lstat(stow.dataDir)).isSymbolicLink());
    assert.ok((await lstat(moved)).isDirectory());
  });
  it("stays closed and does not retry after a failed close", async (t) => {
    const { stow, destroy, stop } = await openBroken(t, true, false);
    const closing = stow.close();
    await assert.rejects(closing, /client destroy failed/);
    await assert.rejects(lstat(stow.dataDir), { code: "ENOENT" });
    await mkdir(stow.dataDir);
    assert.equal(stow.close(), closing);
    await assert.rejects(stow.close(), /client destroy failed/);
    assert.equal(destroy.mock.callCount(), 1);
    assert.equal(stop.mock.callCount(), 1);
    await access(stow.dataDir);
  });

  for (const callerFirst of [false, true]) {
    it(`reads dataDir once when the getter first returns ${callerFirst ? "caller storage" : "undefined"}`, async (t) => {
      const { base, parent } = await fixture(t);
      const caller = join(base, "caller");
      await mkdir(caller);
      const sentinel = join(caller, "keep");
      await writeFile(sentinel, "caller");
      let reads = 0;
      const stow = await openStow({
        get dataDir() {
          reads += 1;
          return (reads % 2 === 1) === callerFirst ? caller : undefined;
        },
      });
      try {
        assert.equal(stow.capabilities().backend, callerFirst ? "filesystem" : "memory");
        if (callerFirst) assert.equal(stow.dataDir, caller);
        else assert.equal(dirname(stow.dataDir), parent);
      } finally {
        await stow.close();
      }
      assert.equal(await readFile(sentinel, "utf8"), "caller");
      assert.equal(reads, 1);
      if (!callerFirst) await assert.rejects(lstat(stow.dataDir), { code: "ENOENT" });
    });
  }

  for (const replaceParent of [false, true]) {
    it(`refuses an empty replacement ${replaceParent ? "parent with the original root" : "root"}`, async (t) => {
      const { base, parent } = await fixture(t);
      const stow = await openStow();
      const root = stow.dataDir;
      const moved = join(base, "moved");
      try {
        assert.equal(dirname(root), parent);
        await rename(replaceParent ? parent : root, moved);
        if (replaceParent) {
          await mkdir(parent);
          // Keep the root inode identical so a root-only check cannot pass.
          await rename(join(moved, basename(root)), root);
        } else {
          await mkdir(root);
        }
      } finally {
        await assert.rejects(stow.close(), reports(root, "directory identity changed"));
      }
      assert.ok((await lstat(root)).isDirectory());
      assert.ok((await lstat(moved)).isDirectory());
    });
  }

  it("reports the nonempty path, preserves foreign contents and releases both pins", async (t) => {
    const { parent } = await fixture(t);
    const pins = trackPins(t, parent);
    const stow = await openStow();
    const sentinel = join(stow.dataDir, "keep");
    try {
      assert.deepEqual([...pins.pinned.values()], [parent, stow.dataDir]);
      await writeFile(sentinel, "foreign");
    } finally {
      await assert.rejects(stow.close(), reports(stow.dataDir, "ENOTEMPTY"));
    }
    assert.equal(await readFile(sentinel, "utf8"), "foreign");
    assert.deepEqual(pins.closed.sort(), [parent, stow.dataDir].sort());
  });

  it("reports both bucket setup and cleanup errors with the retained path", async (t) => {
    const { parent } = await fixture(t);
    const pins = trackPins(t, parent);
    t.mock.method(S3Client.prototype, "send", async () => {
      assert.equal(dirname(pins.root), parent);
      await writeFile(join(pins.root, "keep"), "foreign");
      throw new Error("bucket setup failed");
    });
    await assert.rejects(openStow(), (error: unknown) =>
      reports("bucket setup failed", "ENOTEMPTY", pins.root)(error));
    assert.equal(await readFile(join(pins.root, "keep"), "utf8"), "foreign");
    assert.deepEqual(pins.closed.sort(), [parent, pins.root].sort());
  });
});

it("closes the parent pin and reports the retained path if root pinning fails", async (t) => {
  const { parent } = await fixture(t);
  const pins = trackPins(t, parent, true);
  await assert.rejects(openStow().then((stow) => stow.close()), (error: unknown) =>
    reports("root pin failed", pins.root)(error));
  assert.equal(dirname(pins.root), parent);
  assert.ok((await lstat(pins.root)).isDirectory());
  assert.deepEqual(pins.closed, [parent]);
});
