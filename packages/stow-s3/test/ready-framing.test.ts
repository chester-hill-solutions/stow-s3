import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { createReadyFramer } from "../src/ready-framing.ts";
import { StowProtocolError } from "../src/ready.ts";

describe("readiness record framing", () => {
  it("waits for LF at every byte split, including inside UTF-8 and CRLF", () => {
    const text = '{"version":"é🦦"}';
    const full = Buffer.from(`${text}\r\n`);
    for (let at = 1; at < full.length; at++) {
      const frame = createReadyFramer();
      assert.equal(frame(full.subarray(0, at)), undefined);
      assert.equal(frame(full.subarray(at)), text);
    }
  });

  it("reassembles one byte at a time and stops at the first nonblank record", () => {
    const frame = createReadyFramer();
    const text = '{"protocolVersion":1}';
    for (const byte of Buffer.from(`\n \r\n${text}`)) {
      assert.equal(frame(Buffer.from([byte])), undefined);
    }
    assert.equal(frame(Buffer.from("\nother\n")), text);
  });

  it("rejects an unterminated line once there is no room for LF", () => {
    const frame = createReadyFramer();
    assert.equal(frame(Buffer.alloc(256 * 1024 - 1, 32)), undefined);
    assert.throws(() => frame(Buffer.from(" ")), { code: "protocol_mismatch" });
  });

  it("checks incomplete UTF-8 only when the line ends", () => {
    const frame = createReadyFramer();
    assert.equal(frame(Buffer.from([0xe2])), undefined);
    assert.throws(() => frame(Buffer.from("\n")), { code: "protocol_mismatch" });
  });
});

describe("StowProtocolError codes", () => {
  it("distinguishes cancellation from an internal failure", () => {
    // The session API used to report cancellation as "internal", which told a
    // caller nothing about whether retrying could ever help.
    const cancelled = new StowProtocolError("cancelled", "cancelled while starting");
    assert.equal(cancelled.code, "cancelled");
    assert.ok(cancelled instanceof Error);
  });
});
