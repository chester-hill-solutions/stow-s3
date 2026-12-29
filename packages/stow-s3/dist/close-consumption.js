import { decodeEmbeddedResponse, EMBEDDED_BINARY_PROTOCOL_VERSION } from "./embedded.js";
import { DisposalFailure, markClose, takeClose, withCleanup } from "./runtime-failure.js";
export function workerCloseOutcome(result, expected, closed) {
    return expected !== undefined && expected === closed ? markClose(result, expected) : result;
}
function validate(response, version) {
    decodeEmbeddedResponse(JSON.parse(response.metadata), version, response.data);
}
export function withReplyFailure(response, version, cleanup) {
    try {
        validate(response, version);
    }
    catch (error) {
        return withCleanup(error, cleanup);
    }
    return cleanup;
}
export function consumeClose(handle, response, version, release) {
    try {
        release();
    }
    catch (error) {
        throw new DisposalFailure(handle, withReplyFailure(response, version, error));
    }
    markClose(response, handle);
}
// The persistent browser adapter forwards to the Worker server. Only the
// final observer unwraps a disposal error, after retiring its own grants.
export async function observeClose(handle, pending, retire, boundary = "final") {
    // Take the receipt before awaiting retirement. Only the outgoing reply
    // or its replacement failure can carry it to the next observer.
    let response;
    let cause;
    let marked = false;
    const version = EMBEDDED_BINARY_PROTOCOL_VERSION;
    try {
        response = await pending;
        marked = takeClose(response, handle);
        // Unmarked bridges can confirm consumption only with a valid acknowledgement.
        if (!marked) {
            try {
                validate(response, version);
            }
            catch {
                return response;
            }
        }
    }
    catch (error) {
        if (!(error instanceof Error) || !takeClose(error, handle))
            throw error;
        cause = error instanceof DisposalFailure ? error.cause : error;
    }
    try {
        await retire(handle);
    }
    catch (error) {
        cause = response ? withReplyFailure(response, version, error) : withCleanup(cause, error);
        response = undefined;
    }
    if (!response)
        throw boundary === "forward" ? new DisposalFailure(handle, cause) : cause;
    return boundary === "forward" && marked ? markClose({ ...response }, handle) : response;
}
//# sourceMappingURL=close-consumption.js.map