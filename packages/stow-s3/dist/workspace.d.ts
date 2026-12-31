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
    readonly files: readonly {
        path: string;
        size: number;
    }[];
    readonly payload_count: number;
    readonly object_count: number;
    readonly objects: readonly {
        bucket: string;
        key: string;
        size: number;
        metadata_count: number;
    }[];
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
export declare function decodeWorkspaceJSON(raw: string): WorkspaceJSON;
/** Run the native workspace command contract without invoking a shell. */
export declare function runWorkspaceCommand(args: readonly string[]): Promise<WorkspaceJSON>;
export declare function prepareWorkspace(manifestPath: string): Promise<WorkspaceJSON>;
export declare function resumeWorkspace(options: ResumeWorkspaceOptions): Promise<WorkspaceJSON>;
export declare function destroyWorkspace(id: string, registryDir?: string): Promise<WorkspaceJSON>;
/**
 * Enumerate the workspaces this machine knows about, quietest first.
 *
 * Every other verb needs an id, and there was no way to get one short of having
 * kept a note of it. `readable: false` marks an entry whose directory is gone, which
 * is the state a crashed or hand-cleaned run leaves behind and the thing a list is
 * most useful for finding — so every entry is reported, and filtering out the
 * unreadable ones is the caller's one line rather than a flag it has to know about.
 */
export declare function listWorkspaces(options?: {
    readonly registryDir?: string;
    readonly team?: string;
}): Promise<WorkspaceJSON>;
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
export declare function pruneWorkspaces(options?: {
    readonly registryDir?: string;
    readonly team?: string;
    readonly includeAdopted?: boolean;
}): Promise<WorkspaceJSON>;
export declare function collectWorkspaces(registryDir?: string): Promise<WorkspaceJSON>;
export declare function handoffWorkspace(id: string, options?: {
    readonly registryDir?: string;
    readonly team?: string;
    readonly checkpointId?: string;
    /** Write the checkpoint to this path so another machine can adopt the handoff. */
    readonly archive?: string;
    readonly output?: string;
}): Promise<WorkspaceJSON>;
/**
 * Adopt a portable handoff on the machine that received it.
 *
 * The document and the archive it names are verified before anything is written,
 * so a handoff that arrived over a channel is checked rather than trusted.
 */
export declare function adoptWorkspaceHandoff(options: WorkspaceAdoptOptions): Promise<WorkspaceJSON>;
/** Write the difference between two checkpoints to a document the other side can apply. */
export declare function createWorkspaceDelta(options: WorkspaceDeltaOptions): Promise<WorkspaceJSON>;
/** Bring a base checkpoint to the state a delta describes, publishing a new checkpoint. */
export declare function applyWorkspaceDelta(options: WorkspaceApplyOptions): Promise<WorkspaceJSON>;
export declare function checkpointWorkspace(options: WorkspaceCheckpointOptions & {
    preview: true;
}): Promise<WorkspaceCheckpointPreview>;
export declare function checkpointWorkspace(options: WorkspaceCheckpointOptions & {
    requestKey: string;
}): Promise<WorkspaceCheckpointRequest>;
export declare function checkpointWorkspace(options: WorkspaceCheckpointOptions & {
    preview?: false;
    requestKey?: undefined;
}): Promise<WorkspaceCheckpoint>;
export declare function checkpointWorkspace(options: WorkspaceCheckpointOptions): Promise<WorkspaceCheckpoint | WorkspaceCheckpointRequest | WorkspaceCheckpointPreview>;
export declare function diffWorkspaces(from: string, to: string, registryDir?: string, team?: string): Promise<WorkspaceJSON>;
export declare function restoreWorkspaceCheckpoint(checkpointId: string, root: string, registryDir?: string): Promise<WorkspaceJSON>;
export declare function exportWorkspaceCheckpoint(checkpointId: string, output: string, options?: WorkspaceArchiveOptions): Promise<WorkspaceJSON>;
export declare function importWorkspaceCheckpoint(archive: string, options?: WorkspaceArchiveOptions): Promise<WorkspaceJSON>;
export { serveWorkspace } from "./workspace-serve.js";
export type { ServeWorkspaceOptions, ServedWorkspace } from "./workspace-serve.js";
//# sourceMappingURL=workspace.d.ts.map