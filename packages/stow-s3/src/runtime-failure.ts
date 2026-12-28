import { diagnosticMessage } from "./worker-diagnostics.js";

// Mark only a newly created reply, transport error or disposal wrapper.
// The adapter may reuse its own errors across independent runtimes.
const consumed = new WeakMap<object, number>();

export function markClose<T extends object>(value: T, handle: number): T {
  consumed.set(value, handle);
  return value;
}

export function takeClose(value: object, handle: number): boolean {
  return consumed.get(value) === handle && consumed.delete(value);
}

export class DisposalFailure extends Error {
  constructor(handle: number, cause: unknown) {
    // Even a throwing adapter getter must not prevent the consumption mark.
    super(diagnosticMessage(cause, "runtime disposal failed"), { cause });
    markClose(this, handle);
  }
}

export function withCleanup(error: unknown, cleanup?: unknown): unknown {
  return cleanup === undefined ? error : new AggregateError([error, cleanup], "runtime operation and cleanup failed", { cause: error });
}
