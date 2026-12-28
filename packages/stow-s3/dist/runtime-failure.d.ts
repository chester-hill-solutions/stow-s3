export declare function markClose<T extends object>(value: T, handle: number): T;
export declare function takeClose(value: object, handle: number): boolean;
export declare class DisposalFailure extends Error {
    constructor(handle: number, cause: unknown);
}
export declare function withCleanup(error: unknown, cleanup?: unknown): unknown;
//# sourceMappingURL=runtime-failure.d.ts.map