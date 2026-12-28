export declare class WasmStaging {
    private readonly hosted;
    readonly limit: number;
    private generation;
    private readonly writers;
    private currentWriter?;
    constructor(openReceipt: string, hosted?: boolean);
    private accepts;
    begin(request: Record<string, unknown>, asyncMode: boolean): false | ((metadata: string) => void) | undefined;
    observeHostCall(metadata: string): void;
    private settle;
}
//# sourceMappingURL=wasm-staging.d.ts.map