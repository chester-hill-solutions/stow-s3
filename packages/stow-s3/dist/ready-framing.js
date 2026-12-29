import { isUtf8 } from "node:buffer";
import { StowProtocolError } from "./ready.js";
const MAX_READY_RECORD_BYTES = 256 * 1024;
/** Return the first nonblank line, charging each line for its LF and any CR. */
export function createReadyFramer() {
    const record = Buffer.alloc(MAX_READY_RECORD_BYTES);
    let size = 0;
    return (chunk) => {
        let offset = 0;
        while (offset < chunk.length) {
            // Bound both the search and the copy, even for a huge trailing chunk.
            const remaining = record.length - size;
            const window = chunk.subarray(offset, offset + remaining);
            const newline = window.indexOf(0x0a);
            if (newline < 0) {
                if (window.length === remaining) {
                    throw new StowProtocolError("protocol_mismatch", `readiness record exceeded ${record.length} bytes including newline`);
                }
                size += window.copy(record, size);
                return;
            }
            size += window.copy(record, size, 0, newline);
            if (!isUtf8(record.subarray(0, size))) {
                throw new StowProtocolError("protocol_mismatch", "readiness record is not valid UTF-8");
            }
            const line = record.toString("utf8", 0, record[size - 1] === 0x0d ? size - 1 : size);
            if (line.trim().length > 0)
                return line;
            size = 0;
            offset += newline + 1;
        }
    };
}
//# sourceMappingURL=ready-framing.js.map