import type { ChildProcess } from "node:child_process";
export declare function createSessionDirectory(): {
    path: string;
    lifecycle: {
        child?: ChildProcess;
    };
    dispose(stopped: boolean, failures: unknown[]): void;
};
//# sourceMappingURL=session-directory.d.ts.map