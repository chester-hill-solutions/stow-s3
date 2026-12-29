export declare function streamParts(source: Uint8Array | AsyncIterable<Uint8Array>, signal?: AbortSignal): AsyncIterable<Uint8Array>;
export declare function abortable<T>(start: () => Promise<T>, signal: AbortSignal): Promise<T>;
//# sourceMappingURL=stream-parts.d.ts.map