import { type ContentStore } from "./content-store.js";
import { type EmbeddedBinaryResponse } from "./embedded.js";
import type { HostObjectStoreBridge } from "./wasm-bridge.js";
/** Host persistence beneath the shared object runtime; bytes are never replayed at open. */
export declare class ContentObjectHost implements HostObjectStoreBridge {
    #private;
    readonly store: ContentStore;
    /** Installed by the host-backed runtime to evaluate its shared atomic write predicates. */
    checkConditions?: (metadata: string) => string;
    private readonly catalog;
    private readonly puts;
    private readonly reads;
    private state;
    private active?;
    private readonly queuedWrites;
    private readonly pending;
    private stagingLimit;
    constructor(store: ContentStore, options?: {
        name?: string;
        maxStreams?: number;
    });
    private readonly maxStreams;
    get hasWriter(): boolean;
    acquireWriter(): Promise<{
        session: ContentObjectHost;
        opened: (maxBytes?: number) => void;
        drain: () => Promise<void>;
        release: () => void;
    }>;
    private retire;
    private drain;
    private completion;
    hasActiveStage(stageId: string): boolean;
    private admit;
    call(metadata: string, data: Uint8Array): Promise<EmbeddedBinaryResponse>;
    private dispatch;
    private catalogOperation;
    private listObjects;
    private startPut;
    private writePut;
    private commitPut;
    private openObject;
    private readObject;
    private abortPut;
    private closeRead;
    private checkStreamLimit;
    private releaseStreams;
}
//# sourceMappingURL=content-object-host.d.ts.map