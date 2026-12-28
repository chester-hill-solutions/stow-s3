import type { ContentAdapter, ContentReference, ContentStageOptions, ContentStoreOptions, ContentUsage, StagedContent } from "./content-types.js";
export declare function contentHash(bytes: Uint8Array): Promise<string>;
export declare class ContentSnapshot implements AsyncIterable<Uint8Array> {
    #private;
    constructor(input: Uint8Array);
    static take(input: ContentSnapshot): Uint8Array;
    [Symbol.asyncIterator](): AsyncGenerator<Uint8Array<ArrayBufferLike>, void, unknown>;
}
export declare class ContentStore {
    readonly adapter: ContentAdapter;
    private readonly chunkBytes;
    private readonly cacheLimit;
    private readonly cache;
    private cacheBytes;
    private readonly loading;
    constructor(adapter: ContentAdapter, options?: ContentStoreOptions);
    stage(input: Uint8Array | AsyncIterable<Uint8Array>, options?: ContentStageOptions): Promise<StagedContent>;
    private stageChunks;
    stream(content: ContentReference, options?: {
        start?: number;
        end?: number;
        signal?: AbortSignal;
    }): AsyncIterable<Uint8Array>;
    readRange(content: ContentReference, start?: number, end?: number): Promise<Uint8Array>;
    usage(): Promise<ContentUsage>;
    clearCache(): void;
    private loadChunk;
    private fetchChunk;
    private remember;
}
export declare function validateContent(content: ContentReference): void;
//# sourceMappingURL=content-store.d.ts.map