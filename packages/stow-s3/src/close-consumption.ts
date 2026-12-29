import { decodeEmbeddedResponse, EMBEDDED_BINARY_PROTOCOL_VERSION, type EmbeddedBinaryResponse } from "./embedded.js";
import { DisposalFailure, markClose, takeClose, withCleanup } from "./runtime-failure.js";

export function workerCloseOutcome<T extends EmbeddedBinaryResponse | Error>(result: T, expected?: number, closed?: number): T {
  return expected !== undefined && expected === closed ? markClose(result, expected) : result;
}

function validate(response: EmbeddedBinaryResponse, version: number): void {
  decodeEmbeddedResponse<void>(JSON.parse(response.metadata), version, response.data);
}

export function withReplyFailure(response: EmbeddedBinaryResponse, version: number, cleanup: unknown): unknown {
  try { validate(response, version); }
  catch (error) { return withCleanup(error, cleanup); }
  return cleanup;
}

export function consumeClose(handle: number, response: EmbeddedBinaryResponse, version: number, release: () => void): void {
  try { release(); }
  catch (error) { throw new DisposalFailure(handle, withReplyFailure(response, version, error)); }
  markClose(response, handle);
}

// The persistent browser adapter forwards to the Worker server. Only the
// final observer unwraps a disposal error, after retiring its own grants.
export async function observeClose(
  handle: number,
  pending: EmbeddedBinaryResponse | Promise<EmbeddedBinaryResponse>,
  retire: (handle: number) => void | Promise<void>,
  boundary: "forward" | "final" = "final",
): Promise<EmbeddedBinaryResponse> {
  // Take the receipt before awaiting retirement. Only the outgoing reply
  // or its replacement failure can carry it to the next observer.
  let response: EmbeddedBinaryResponse | undefined;
  let cause: unknown;
  let marked = false;
  const version = EMBEDDED_BINARY_PROTOCOL_VERSION;
  try {
    response = await pending;
    marked = takeClose(response, handle);
    // Unmarked bridges can confirm consumption only with a valid acknowledgement.
    if (!marked) {
      try { validate(response, version); } catch { return response; }
    }
  } catch (error) {
    if (!(error instanceof Error) || !takeClose(error, handle)) throw error;
    cause = error instanceof DisposalFailure ? error.cause : error;
  }
  try { await retire(handle); }
  catch (error) {
    cause = response ? withReplyFailure(response, version, error) : withCleanup(cause, error);
    response = undefined;
  }
  if (!response) throw boundary === "forward" ? new DisposalFailure(handle, cause) : cause;
  return boundary === "forward" && marked ? markClose({ ...response }, handle) : response;
}
