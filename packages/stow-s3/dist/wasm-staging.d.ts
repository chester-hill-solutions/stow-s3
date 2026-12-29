export declare class WasmStaging {
    readonly limit: number;
    private generation;
    private readonly writers;
    private readonly legacy?;
    static writing(op: unknown): op is "abortObjectWrite" | "writeObjectChunk" | "commitObjectWrite";
    constructor(openReceipt: string, hosted?: boolean, reportsWriters?: boolean);
    private accepts;
    begin(request: Record<string, unknown>, asyncMode: boolean): false | ((metadata: string, receipt?: unknown) => void) | undefined;
    observeHostCall(metadata: string): void;
    private settle;
}
//# sourceMappingURL=wasm-staging.d.ts.map