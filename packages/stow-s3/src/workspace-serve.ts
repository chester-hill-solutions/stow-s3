import { spawn, type ChildProcess } from "node:child_process";
import type { Readable } from "node:stream";
import { resolveStowBinary } from "./bin.js";
import { decodeWorkspaceJSON, type WorkspaceJSON } from "./workspace.js";
import { stopChild, assertRequestLimit } from "./start.js";

export interface ServeWorkspaceOptions {
  readonly maxRequestBytes?: number;
  maxConcurrentRequests?: number;
  readonly id: string;
  readonly registryDir?: string;
  readonly team?: string;
  readonly maxBytes?: number;
  readonly maxObjects?: number;
  readonly timeoutMs?: number;
  readonly signal?: AbortSignal;
}

export interface ServedWorkspace {
  readonly ready: WorkspaceJSON;
  /** Stop serving and release the workspace claim; preserve all workspace data. */
  close(): Promise<void>;
}

export async function serveWorkspace(options: ServeWorkspaceOptions): Promise<ServedWorkspace> {
  assertRequestLimit(options.maxRequestBytes);
  assertRequestLimit(options.maxConcurrentRequests, "maxConcurrentRequests");
  if (!options.id) throw new Error("workspace id is required");
  if (options.signal?.aborted) throw new Error("workspace startup cancelled");
  const args = ["workspace", "serve", "--id", options.id, "--ready-fd", "3", "--parent-pid", String(process.pid)];
  const flags = { "max-request-bytes": options.maxRequestBytes, "max-concurrent-requests": options.maxConcurrentRequests, "registry-dir": options.registryDir, team: options.team, "max-bytes": options.maxBytes, "max-objects": options.maxObjects };
  for (const [key, value] of Object.entries(flags)) {
    if (value !== undefined) args.push(`--${key}`, String(value));
  }
  const child = spawn(resolveStowBinary(), args, { stdio: ["ignore", "ignore", "pipe", "pipe"] });
  let closing: Promise<void> | undefined;
  const close = (): Promise<void> => closing ??= stopChild(child, 11_000, 15_000);
  try {
    const ready = await readWorkspaceReady(child, options);
    return { ready, close };
  } catch (error) {
    await close();
    throw error;
  }
}

function readWorkspaceReady(child: ChildProcess, options: ServeWorkspaceOptions): Promise<WorkspaceJSON> {
  const stream = child.stdio[3] as Readable;
  let diagnostics = Buffer.alloc(0);
  child.stderr?.on("data", (chunk: Buffer) => {
    diagnostics = Buffer.concat([diagnostics, chunk]).subarray(-65536);
  });
  return new Promise((resolve, reject) => {
    const record = Buffer.alloc(256 * 1024);
    let size = 0;
    const finish = (error?: Error, ready?: WorkspaceJSON): void => {
      clearTimeout(timer);
      stream.off("data", onData);
      stream.off("end", onEnd);
      // A failed spawn has no pid and emits its error on the next tick, even after abort.
      if (child.pid !== undefined) child.off("error", onError);
      child.off("exit", onExit);
      options.signal?.removeEventListener("abort", onAbort);
      if (error) reject(error);
      else if (ready) resolve(ready);
    };
    const onError = (error: Error): void => finish(error);
    const onExit = (): void => finish(new Error(`workspace server exited before readiness: ${diagnostics}`));
    const onEnd = (): void => finish(new Error(`workspace readiness ended before a record: ${diagnostics}`));
    const onAbort = (): void => finish(new Error("workspace startup cancelled"));
    const onData = (chunk: Buffer): void => {
      const newline = chunk.indexOf("\n");
      const length = newline < 0 ? chunk.length : newline + 1;
      if (size + length > record.length) return finish(new Error("workspace readiness exceeds limit"));
      size += chunk.copy(record, size, 0, length);
      if (newline < 0) return;
      try {
        const ready = decodeWorkspaceJSON(record.toString("utf8", 0, size - 1));
        for (const name of ["workspace_id", "root", "bucket", "endpoint", "region", "access_key_id", "secret_access_key"]) {
          if (typeof ready[name] !== "string" || ready[name] === "") throw new Error(`invalid workspace readiness field ${name}`);
        }
        if (ready["version"] !== 1) throw new Error("unsupported workspace readiness version");
        finish(undefined, ready);
      } catch (error) { finish(error instanceof Error ? error : new Error(String(error))); }
    };
    const timer = setTimeout(() => finish(new Error(`workspace readiness timed out: ${diagnostics}`)), options.timeoutMs ?? 15_000);
    stream.on("data", onData);
    stream.once("end", onEnd);
    child.once("error", onError);
    child.once("exit", onExit);
    options.signal?.addEventListener("abort", onAbort, { once: true });
    if (options.signal?.aborted) onAbort();
  });
}
