import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { spawnReadyChild } from "./ready-fixture.ts";
import { waitForReady } from "../dist/ready-reader.js";
import {
  READY_PROTOCOL_VERSION,
  StowProtocolError,
  parseReadyMessage,
} from "../dist/ready.js";

const VALID = {
  protocolVersion: READY_PROTOCOL_VERSION,
  binaryVersion: "0.2.0",
  endpoint: "http://127.0.0.1:43127",
  region: "us-east-1",
  accessKeyId: "generated-access-key",
  secretAccessKey: "generated-secret-key",
  mode: "local",
  backend: "memory",
  capabilities: {
    persistent: false,
    multipart: true,
    upstream: false,
    conditionalWrites: true,
    presignedUrls: true,
    maxBytes: 16777216,
    maxMultipartUploads: 1024,
    maxObjects: 1000,
    maxRequestBytes: 8388608,
  },
};

describe("ready protocol", () => {
  it("parses a complete message", () => {
    const message = parseReadyMessage(JSON.stringify(VALID));
    assert.equal(message.endpoint, VALID.endpoint);
    assert.equal(message.mode, "local");
    assert.equal(message.capabilities.maxBytes, 16777216);
    assert.equal(message.capabilities.maxMultipartUploads, 1024);
    assert.equal(message.capabilities.persistent, false);
  });

  it("rejects an unknown protocol version with a specific error", () => {
    assert.throws(
      () => parseReadyMessage(JSON.stringify({ ...VALID, protocolVersion: 99 })),
      (error: unknown) => {
        assert.ok(error instanceof StowProtocolError);
        assert.equal(error.code, "protocol_mismatch");
        assert.match(error.message, /99/);
        return true;
      },
    );
  });

  it("rejects malformed JSON and non-objects", () => {
    for (const payload of ["not json", "[]", '"a string"', "42"]) {
      assert.throws(() => parseReadyMessage(payload), StowProtocolError, payload);
    }
  });

  it("rejects a message missing a required field", () => {
    for (const field of [
      "endpoint",
      "region",
      "accessKeyId",
      "secretAccessKey",
      "mode",
      "backend",
      "binaryVersion",
    ]) {
      const partial: Record<string, unknown> = { ...VALID };
      delete partial[field];
      assert.throws(
        () => parseReadyMessage(JSON.stringify(partial)),
        (error: unknown) => {
          assert.ok(error instanceof StowProtocolError);
          assert.match(error.message, new RegExp(field));
          return true;
        },
        `expected ${field} to be required`,
      );
    }
  });

  it("rejects a message missing capabilities", () => {
    const partial: Record<string, unknown> = { ...VALID };
    delete partial.capabilities;
    assert.throws(() => parseReadyMessage(JSON.stringify(partial)), StowProtocolError);
  });

  it("rejects a capability with the wrong type", () => {
    const broken = {
      ...VALID,
      capabilities: { ...VALID.capabilities, multipart: "yes" },
    };
    assert.throws(() => parseReadyMessage(JSON.stringify(broken)), (error: unknown) => {
      assert.ok(error instanceof StowProtocolError);
      assert.match(error.message, /multipart/);
      return true;
    });
  });
});

describe("versioned readiness pipe", () => {
  const limit = 256 * 1024;
  const version = "build-🦦";
  const json = Buffer.from(JSON.stringify({ ...VALID, binaryVersion: version }));
  const split = json.indexOf("🦦") + 2;

  async function read(chunks: Buffer[], legacy = false) {
    const { child, pipe, close } = spawnReadyChild();
    try {
      assert.ok(pipe);
      const endListeners = pipe.listenerCount("end");
      const pending = waitForReady(child, 2000);
      for (const chunk of chunks) pipe.emit("data", chunk);
      if (legacy) child.stdout.emit("data", Buffer.from("STOW_READY endpoint=http://localhost access_key=a secret_key=b mode=local\n"));
      try {
        return await pending;
      } finally {
        assert.equal(pipe.listenerCount("data"), 0);
        assert.equal(pipe.listenerCount("end"), endListeners);
        assert.equal(child.listenerCount("exit"), 0);
      }
    } finally {
      await close();
    }
  }

  const mismatch = { code: "protocol_mismatch" };
  for (const fragmented of [false, true]) {
    const delivery = fragmented ? "fragmented" : "complete";
    function chunks(bytes: number) {
      const line = Buffer.concat([json, Buffer.alloc(bytes - json.length - 2, 32), Buffer.from("\r\n")]);
      return fragmented ? [line.subarray(0, split), line.subarray(split, -1), line.subarray(-1)] : [line];
    }

    it(`accepts ${delivery} 256 KiB including CRLF`, async () => {
      assert.equal((await read(chunks(limit))).message.binaryVersion, version);
    });

    it(`rejects ${delivery} 256 KiB + 1 including CRLF`, async () => {
      await assert.rejects(read(chunks(limit + 1)), mismatch);
    });
  }

  it("rejects malformed JSON even when followed by a valid record", async () => {
    await assert.rejects(read([Buffer.concat([Buffer.from("{bad}\n"), json, Buffer.from("\n")])]), mismatch);
  });

  it("rejects malformed UTF-8 inside a JSON string", async () => {
    const invalid = Buffer.from(json);
    invalid[split] = 0xff;
    await assert.rejects(read([invalid, Buffer.from("\n")]), mismatch);
  });

  it("ignores malformed and oversized tails after the first message", async () => {
    const chunk = Buffer.concat([json, Buffer.from("\n"), Buffer.alloc(limit + 1, 0xff)]);
    assert.equal((await read([chunk])).message.binaryVersion, version);
  });

  it("budgets blank lines separately and rejects oversized blanks", async () => {
    const blank = Buffer.alloc(limit - 1, 32);
    const rest = Buffer.concat([Buffer.from("\n\t\r\n"), json, Buffer.from("\n")]);
    assert.equal((await read([blank, rest])).message.binaryVersion, version);
    await assert.rejects(read([blank, Buffer.from(" "), rest]), mismatch);
  });

  it("still accepts legacy stdout while a versioned message is incomplete", async () => {
    assert.equal((await read([json], true)).message.binaryVersion, "unknown");
  });
});
