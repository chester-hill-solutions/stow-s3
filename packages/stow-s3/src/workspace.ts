import { execFile } from "node:child_process";
import { createReadStream } from "node:fs";
import { promisify } from "node:util";
import { resolveStowBinary } from "./bin.js";

const execFileAsync = promisify(execFile);

export type WorkspaceJSON = Readonly<Record<string, unknown>>;

export interface ResumeWorkspaceOptions {
  readonly id?: string;
  readonly handoffPath?: string;
  readonly registryDir?: string;
}

export interface WorkspaceCheckpointOptions extends WorkspaceArchiveOptions {
  readonly id: string;
  readonly parent?: string;
  readonly portable?: boolean;
  /** Pair with a positive native duration. Reuse only for the same selection. */
  readonly requestKey?: string;
  readonly timeout?: string;
  /** Lookup only. A missing receipt returns result.outcome === "not_found". */
  readonly resolve?: boolean;
  readonly preview?: boolean;
  readonly exclude?: readonly string[];
}

interface CheckpointCounts extends WorkspaceJSON {
  readonly files: number;
  readonly bytes: number;
  readonly objects?: number;
}

export interface WorkspaceCheckpoint extends CheckpointCounts {
  readonly version: 1 | 2;
  readonly checkpoint_id: string;
  readonly workspace_id: string;
  readonly created: string;
  readonly parent_checkpoint_id?: string;
  readonly excluded_sensitive_paths?: readonly string[];
}

export interface WorkspaceCheckpointRequest extends WorkspaceJSON {
  readonly version: 1;
  readonly result: {
    readonly outcome: "committed" | "not_found";
    readonly replayed: boolean;
    readonly checkpoint: CheckpointCounts & {
      readonly version?: 1 | 2;
      readonly id: string;
      readonly workspace_id: string;
      readonly parent_id: string;
      readonly created: string;
      readonly excluded: readonly string[] | null;
    };
  };
}

export interface WorkspaceCheckpointPreview extends WorkspaceJSON {
  readonly preview: true;
  readonly version: 1 | 2;
  readonly profile: "files" | "portable";
  readonly truncated: boolean;
  readonly bytes: number;
  readonly max_files: number;
  readonly max_bytes: number;
  readonly include_sensitive: boolean;
  readonly workspace_max_checkpoints: number;
  readonly workspace_max_checkpoint_bytes: number;
  readonly registry_max_checkpoints: number;
  readonly registry_max_checkpoint_bytes: number;
  readonly file_count: number;
  readonly files: readonly { path: string; size: number }[];
  readonly payload_count: number;
  readonly object_count: number;
  readonly objects: readonly { bucket: string; key: string; size: number; metadata_count: number }[];
  readonly bucket_count: number;
  readonly buckets: readonly string[];
  readonly primary_bucket?: string;
  readonly working_directory?: string;
  readonly excluded_count: number;
  readonly excluded: readonly string[];
  readonly exclude: readonly string[];
  readonly omissions: readonly string[];
}

export interface WorkspaceArchiveOptions {
  readonly registryDir?: string;
  readonly team?: string;
  readonly maxBytes?: number;
  readonly maxFiles?: number;
  readonly includeSensitive?: boolean;
}

export interface WorkspaceDeltaOptions extends WorkspaceArchiveOptions {
  readonly from: string;
  readonly to: string;
  readonly output: string;
}

/**
 * The base a delta applies to, and the document that says what changes.
 *
 * Both are named rather than defaulted: a delta states "this path was A and is
 * now B", so the point it is applied to is part of its meaning and inferring one
 * would let a change be applied to a state it was never measured against.
 */
export interface WorkspaceApplyOptions extends WorkspaceArchiveOptions {
  readonly delta: string;
  readonly base: string;
  /**
   * The digest `createWorkspaceDelta` reported for the document.
   *
   * The digests inside a delta cover its content bytes and nothing else, so a
   * document altered in transit keeps them and simply names a different
   * destination. Passing this makes the change list verifiable: a document that
   * does not hash to it is refused before anything is staged.
   */
  readonly expectSHA256?: string;
}

export interface WorkspaceAdoptOptions extends WorkspaceArchiveOptions {
  readonly handoffPath: string;
  readonly root: string;
}

export function decodeWorkspaceJSON(raw: string): WorkspaceJSON {
  const value: unknown = JSON.parse(raw);
  if (!isWorkspaceJSON(value)) {
    throw new Error("stow-s3 workspace command returned a non-object JSON value");
  }
  return value;
}

const maxWorkspaceBytes = 16 * 1024 * 1024;

async function executeWorkspace(args: readonly string[], document?: string): Promise<WorkspaceJSON> {
  const { stdout } = await execFileAsync(resolveStowBinary(), ["workspace", ...args], {
    encoding: "utf8",
    maxBuffer: maxWorkspaceBytes,
    // execFile waits for exit even after overflow. A child can ignore SIGTERM.
    killSignal: "SIGKILL",
  });
  if (document === undefined) return decodeWorkspaceJSON(stdout);

  // handoff --output writes the response to disk. Bound the read itself even if
  // the document grows after the child exits.
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of createReadStream(document, { end: maxWorkspaceBytes })) {
    size += chunk.length;
    if (size > maxWorkspaceBytes) throw new RangeError("workspace document exceeds limit");
    chunks.push(chunk);
  }
  return decodeWorkspaceJSON(Buffer.concat(chunks).toString("utf8"));
}

/** Run the native workspace command contract without invoking a shell. */
export function runWorkspaceCommand(args: readonly string[]): Promise<WorkspaceJSON> {
  return executeWorkspace(args);
}

export function prepareWorkspace(manifestPath: string): Promise<WorkspaceJSON> {
  return runWorkspaceCommand(["prepare", "--manifest", manifestPath]);
}

export function resumeWorkspace(options: ResumeWorkspaceOptions): Promise<WorkspaceJSON> {
  const args = ["resume"];
  appendFlag(args, "--id", options.id);
  appendFlag(args, "--handoff", options.handoffPath);
  appendFlag(args, "--registry-dir", options.registryDir);
  return runWorkspaceCommand(args);
}

export function destroyWorkspace(id: string, registryDir?: string): Promise<WorkspaceJSON> {
  const args = ["destroy", "--id", id];
  appendFlag(args, "--registry-dir", registryDir);
  return runWorkspaceCommand(args);
}

/**
 * Enumerate the workspaces this machine knows about, quietest first.
 *
 * Every other verb needs an id, and there was no way to get one short of having
 * kept a note of it. `readable: false` marks an entry whose directory is gone, which
 * is the state a crashed or hand-cleaned run leaves behind and the thing a list is
 * most useful for finding — so every entry is reported, and filtering out the
 * unreadable ones is the caller's one line rather than a flag it has to know about.
 */
export function listWorkspaces(
  options: { readonly registryDir?: string; readonly team?: string } = {},
): Promise<WorkspaceJSON> {
  const args = ["list"];
  appendFlag(args, "--registry-dir", options.registryDir);
  appendFlag(args, "--team", options.team);
  return runWorkspaceCommand(args);
}

/**
 * Remove registry entries whose workspace directory no longer exists.
 *
 * `collect` asks whether a workspace is finished with, a judgement about time and
 * ownership, and destroys directories. This asks whether there is anything there at
 * all, and removes stow's own records and nothing else — so it cannot delete user
 * data, and it needs no lock support.
 *
 * An adopted entry whose directory is gone is the record that the caller ever adopted
 * that project, so it is kept unless `includeAdopted` asks otherwise. A registry can
 * reach a size where a listing is mostly records for directories that no longer exist,
 * and there is otherwise no way to clear them.
 */
export function pruneWorkspaces(
  options: { readonly registryDir?: string; readonly team?: string; readonly includeAdopted?: boolean } = {},
): Promise<WorkspaceJSON> {
  const args = ["prune"];
  appendFlag(args, "--registry-dir", options.registryDir);
  appendFlag(args, "--team", options.team);
  appendBooleanFlag(args, "--include-adopted", options.includeAdopted);
  return runWorkspaceCommand(args);
}

export function collectWorkspaces(registryDir?: string): Promise<WorkspaceJSON> {
  const args = ["collect"];
  appendFlag(args, "--registry-dir", registryDir);
  return runWorkspaceCommand(args);
}

export async function handoffWorkspace(
  id: string,
  options: {
    readonly registryDir?: string;
    readonly team?: string;
    readonly checkpointId?: string;
    /** Write the checkpoint to this path so another machine can adopt the handoff. */
    readonly archive?: string;
    readonly output?: string;
  } = {},
): Promise<WorkspaceJSON> {
  const args = ["handoff", "--id", id];
  appendFlag(args, "--registry-dir", options.registryDir);
  appendFlag(args, "--team", options.team);
  appendFlag(args, "--checkpoint-id", options.checkpointId);
  appendFlag(args, "--archive", options.archive);
  appendFlag(args, "--output", options.output);
  return executeWorkspace(args, options.output);
}

/**
 * Adopt a portable handoff on the machine that received it.
 *
 * The document and the archive it names are verified before anything is written,
 * so a handoff that arrived over a channel is checked rather than trusted.
 */
export function adoptWorkspaceHandoff(options: WorkspaceAdoptOptions): Promise<WorkspaceJSON> {
  const args = ["adopt", "--handoff", options.handoffPath, "--root", options.root];
  appendArchiveOptions(args, options);
  return runWorkspaceCommand(args);
}

/** Write the difference between two checkpoints to a document the other side can apply. */
export function createWorkspaceDelta(options: WorkspaceDeltaOptions): Promise<WorkspaceJSON> {
  const args = ["delta", "--from", options.from, "--to", options.to, "--output", options.output];
  appendArchiveOptions(args, options);
  return runWorkspaceCommand(args);
}

/** Bring a base checkpoint to the state a delta describes, publishing a new checkpoint. */
export function applyWorkspaceDelta(options: WorkspaceApplyOptions): Promise<WorkspaceJSON> {
  const args = ["apply", "--delta", options.delta, "--base", options.base];
  appendFlag(args, "--expect-sha256", options.expectSHA256);
  appendFlag(args, "--registry-dir", options.registryDir);
  // The CLI takes --team on apply, and a checkpoint filed under a team partition is
  // invisible without it, so omitting this made every apply against a partitioned
  // registry fail to find its own base.
  appendFlag(args, "--team", options.team);
  return runWorkspaceCommand(args);
}

const durationUnits = new Map([
  ["h", 3_600_000_000_000], ["m", 60_000_000_000], ["s", 1_000_000_000],
  ["ms", 1_000_000], ["us", 1000], ["µs", 1000], ["μs", 1000], ["ns", 1],
]);

// Match native truncation per component, including sub-nanosecond fractions.
function positiveDuration(value: unknown): boolean {
  if (typeof value !== "string") return false;
  const text = value.trim();
  const part = /([0-9]+(?:\.[0-9]*)?|\.[0-9]+)(ns|[uµμ]s|ms|s|m|h)/y;
  part.lastIndex = text.startsWith("+") ? 1 : 0;
  let total = 0n;
  while (part.lastIndex < text.length) {
    const match = part.exec(text);
    if (!match) return false;
    const factor = durationUnits.get(match[2] ?? "");
    if (!factor) return false;
    const [whole, fraction = ""] = (match[1] ?? "").split(".");
    let sub = 0;
    for (let i = fraction.length - 1; i >= 0; i--) {
      sub = Math.floor(((fraction.charCodeAt(i) - 48) * factor + sub) / 10);
    }
    total += BigInt(whole || "0") * BigInt(factor) + BigInt(sub);
  }
  return total > 0n && total <= 9223372036854775807n;
}

// Node replaces lone UTF-16 surrogates in argv, which could alias a different request or path.
function validArgument(value: string): boolean {
  return !value.includes("\0") && Buffer.from(value).toString() === value;
}

function appendSelection(args: string[], paths: readonly string[] = []): void {
  if (!Array.isArray(paths) || paths.length > 64) throw new TypeError("expected up to 64 exclusions");
  const seen = new Set<string>();
  let bytes = 0;
  for (const path of paths) {
    if (typeof path !== "string" || !path || !validArgument(path) || seen.has(path)) {
      throw new TypeError("expected distinct nonempty exclusion paths");
    }
    const size = Buffer.byteLength(path);
    bytes += size;
    if (size > 1024 || bytes > 8192) throw new RangeError("checkpoint exclusions exceed byte limits");
    seen.add(path);
    args.push("--exclude", path);
  }
}

function appendRequest(args: string[], { requestKey, timeout, resolve, preview }: Pick<WorkspaceCheckpointOptions, "requestKey" | "timeout" | "resolve" | "preview">): void {
  if (requestKey === undefined) {
    if (resolve || timeout !== undefined) throw new TypeError("resolve and timeout require a requestKey");
    return;
  }
  if (preview) throw new TypeError("preview cannot use a requestKey");
  if (typeof requestKey !== "string" || !requestKey || requestKey.trim() !== requestKey ||
      !validArgument(requestKey) || Buffer.byteLength(requestKey) > 256) {
    throw new TypeError("invalid checkpoint requestKey");
  }
  if (timeout === undefined || !positiveDuration(timeout)) throw new TypeError("expected a positive CLI timeout");
  args.push(`--request-key=${requestKey}`, "--timeout", timeout.trim());
  appendBooleanFlag(args, "--resolve", resolve);
}

// Node includes argv in execFile errors. Preserve status and diagnostics without
// exposing the request key through message, stack, cmd or spawnargs.
function redactRequest(error: unknown, key: string): void {
  if (!(error instanceof Error)) return;
  const redact = (text: string) => text.replaceAll(`--request-key=${key}`, "--request-key=[redacted]");
  for (const field of ["message", "stack", "cmd", "spawnargs"]) {
    const value: unknown = Reflect.get(error, field);
    if (typeof value === "string") Reflect.set(error, field, redact(value));
    if (Array.isArray(value)) Reflect.set(error, field, value.map(redact));
  }
}

export function checkpointWorkspace(options: WorkspaceCheckpointOptions & { preview: true }): Promise<WorkspaceCheckpointPreview>;
export function checkpointWorkspace(options: WorkspaceCheckpointOptions & { requestKey: string }): Promise<WorkspaceCheckpointRequest>;
export function checkpointWorkspace(options: WorkspaceCheckpointOptions & { preview?: false; requestKey?: undefined }): Promise<WorkspaceCheckpoint>;
export function checkpointWorkspace(options: WorkspaceCheckpointOptions): Promise<WorkspaceCheckpoint | WorkspaceCheckpointRequest | WorkspaceCheckpointPreview>;
export async function checkpointWorkspace(options: WorkspaceCheckpointOptions): Promise<WorkspaceJSON> {
  const { requestKey, timeout, resolve, preview, portable, includeSensitive } = options;
  const args = ["checkpoint", "--id", options.id];
  for (const flag of [portable, resolve, preview, includeSensitive]) {
    if (flag !== undefined && typeof flag !== "boolean") throw new TypeError("expected a boolean checkpoint flag");
  }
  appendFlag(args, "--registry-dir", options.registryDir);
  appendFlag(args, "--team", options.team);
  appendFlag(args, "--parent", options.parent);
  appendFlag(args, "--max-bytes", options.maxBytes);
  appendFlag(args, "--max-files", options.maxFiles);
  appendBooleanFlag(args, "--include-sensitive", includeSensitive);
  appendBooleanFlag(args, "--portable", portable);
  appendBooleanFlag(args, "--preview", preview);
  appendSelection(args, options.exclude);
  appendRequest(args, { requestKey, timeout, resolve, preview });
  try {
    return await runWorkspaceCommand(args);
  } catch (error) {
    if (requestKey !== undefined) redactRequest(error, requestKey);
    throw error;
  }
}

export function diffWorkspaces(
  from: string,
  to: string,
  registryDir?: string,
  team?: string,
): Promise<WorkspaceJSON> {
  const args = ["diff", "--from", from, "--to", to];
  appendFlag(args, "--registry-dir", registryDir);
  appendFlag(args, "--team", team);
  return runWorkspaceCommand(args);
}

export function restoreWorkspaceCheckpoint(
  checkpointId: string,
  root: string,
  registryDir?: string,
): Promise<WorkspaceJSON> {
  const args = ["restore", "--checkpoint-id", checkpointId, "--root", root];
  appendFlag(args, "--registry-dir", registryDir);
  return runWorkspaceCommand(args);
}

export function exportWorkspaceCheckpoint(
  checkpointId: string,
  output: string,
  options: WorkspaceArchiveOptions = {},
): Promise<WorkspaceJSON> {
  const args = ["export", "--checkpoint-id", checkpointId, "--output", output];
  appendArchiveOptions(args, options);
  return runWorkspaceCommand(args);
}

export function importWorkspaceCheckpoint(
  archive: string,
  options: WorkspaceArchiveOptions = {},
): Promise<WorkspaceJSON> {
  const args = ["import", "--archive", archive];
  appendArchiveOptions(args, options);
  return runWorkspaceCommand(args);
}

function appendArchiveOptions(args: string[], options: WorkspaceArchiveOptions): void {
  appendFlag(args, "--registry-dir", options.registryDir);
  appendFlag(args, "--team", options.team);
  appendFlag(args, "--max-bytes", options.maxBytes);
  appendFlag(args, "--max-files", options.maxFiles);
  appendBooleanFlag(args, "--include-sensitive", options.includeSensitive);
}

function appendFlag(args: string[], name: string, value: string | number | undefined): void {
  if (value !== undefined) {
    args.push(name, String(value));
  }
}

function appendBooleanFlag(args: string[], name: string, value: boolean | undefined): void {
  if (value) {
    args.push(name);
  }
}

function isWorkspaceJSON(value: unknown): value is WorkspaceJSON {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export { serveWorkspace } from "./workspace-serve.js";
export type { ServeWorkspaceOptions, ServedWorkspace } from "./workspace-serve.js";
