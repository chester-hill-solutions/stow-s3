interface StreamRelease {
    handle: number;
    release(): Promise<void>;
}
export declare class StreamReleases {
    private readonly pending;
    get empty(): boolean;
    retire(handle: unknown): void;
    retry(handle: unknown): Promise<void>;
    defer(handle: number, close: () => Promise<void>): StreamRelease;
    rollback(handle: number, close: () => Promise<void>): Promise<void>;
}
export {};
//# sourceMappingURL=stream-releases.d.ts.map