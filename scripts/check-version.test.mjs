import assert from "node:assert/strict";
import { test } from "node:test";

import {
  capabilityFieldNames,
  capabilityProblems,
  readinessProtocolProblems,
  readinessCapabilitySets,
  optionalLockProblems,
  ownershipProblems,
  versionProblems,
} from "./check-version.mjs";

// The version gate exists because a skew publishes a tarball or a wheel whose
// binary is from a different release than the code that resolves it. Every version
// it compares is found by a regex over a source file or read from a JSON field,
// so the failure this covers is a pattern that quietly stops matching.

const all = (version) => ({
  goVersion: version,
  bloodVersion: version,
  packageVersion: version,
  pythonProjectVersion: version,
  pythonInitVersion: version,
});

test("five agreeing versions pass", () => {
  assert.deepEqual(versionProblems(all("0.2.0")), []);
});

// The case the gate has to survive: the Go constant is renamed or reformatted and
// the regex no longer matches. A gate that treats "could not read it" as "it agrees"
// is worse than no gate, because the skew it exists to catch ships silently.
test("an unreadable Go version is a failure, not agreement", () => {
  const problems = versionProblems({ ...all("0.2.0"), goVersion: undefined });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /declares no version/);
});

test("an unreadable pyproject version is a failure", () => {
  const problems = versionProblems({ ...all("0.2.0"), pythonProjectVersion: undefined });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /no top-level version/);
});

// A missing __version__ in __init__.py is the same story, and it is reported
// against the pyproject version it disagrees with rather than silently skipped.
test("a missing __version__ is named as missing", () => {
  const problems = versionProblems({ ...all("0.2.0"), pythonInitVersion: undefined });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /__version__=missing does not match pyproject version=0\.2\.0/);
});

test("an npm skew is reported", () => {
  const problems = versionProblems({ ...all("0.2.0"), packageVersion: "0.1.0" });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /blood\/app\/admin_cors\.blood=0\.2\.0, packages\/stow-s3=0\.1\.0/);
});

test("a PyPI skew is reported", () => {
  const problems = versionProblems({ ...all("0.2.0"), pythonProjectVersion: "0.1.0" });
  // The pyproject skew against Blood, and the __version__ that still says 0.2.0.
  assert.equal(problems.length, 2);
  assert.ok(problems.some((p) => /packages\/stow-s3-py=0\.1\.0/.test(p)));
  assert.ok(problems.some((p) => /does not match pyproject/.test(p)));
});

// Every disagreement at once, because a release that bumps nothing and everything
// is the case where a report of only the first would waste a round trip.
test("every disagreement is reported, not just the first", () => {
  const problems = versionProblems({
    goVersion: "0.2.0",
    bloodVersion: "0.2.0",
    packageVersion: "0.1.0",
    pythonProjectVersion: "0.1.0",
    pythonInitVersion: "0.0.9",
  });
  assert.equal(problems.length, 3);
});

// Two empty versions are not two "missing" reports, and neither is agreement.
test("nothing found anywhere is still a failure", () => {
  const problems = versionProblems({
    goVersion: undefined,
    packageVersion: undefined,
    pythonProjectVersion: undefined,
    pythonInitVersion: undefined,
  });
  assert.ok(problems.length >= 2);
  assert.ok(problems.every((p) => !/mismatch.*undefined.*undefined/.test(p)));
});

// The readiness version is a second, independent version. The build number and the
// wire protocol move for different reasons, so a build bump must not read as a
// protocol bump. Both rules below are pure for the same reason as versionProblems:
// the failure worth testing is a discovery pattern that stops matching.

const agreeing = { bloodProtocol: "1", typescriptProtocol: "1", pythonProtocol: "1" };

test("three agreeing readiness protocol versions pass", () => {
  assert.deepEqual(readinessProtocolProblems(agreeing), []);
});

test("an unreadable readiness version is a failure, not agreement", () => {
  const problems = readinessProtocolProblems({ ...agreeing, bloodProtocol: undefined });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /main\.blood no longer declares readiness protocolVersion/);
});

test("an unreadable client readiness version is a failure", () => {
  assert.match(
    readinessProtocolProblems({ ...agreeing, typescriptProtocol: undefined })[0],
    /ready\.ts no longer declares READY_PROTOCOL_VERSION/,
  );
  assert.match(
    readinessProtocolProblems({ ...agreeing, pythonProtocol: undefined })[0],
    /ready\.py no longer declares READY_PROTOCOL_VERSION/,
  );
});

test("a readiness version skew names all three", () => {
  const problems = readinessProtocolProblems({ ...agreeing, typescriptProtocol: "2" });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /Blood 1, TypeScript 2, Python 1/);
});

test("capabilityFieldNames reads a declaration block", () => {
  const names = capabilityFieldNames({
    text: 'type Capabilities struct {\n\tA bool `json:"a"`\n\tB int64 `json:"b"`\n}\n',
    marker: "type Capabilities struct {",
    terminators: ["\n}"],
    pattern: /json:"([A-Za-z0-9_]+)"/g,
  });
  assert.deepEqual(names, ["a", "b"]);
});

// The block reader is where the pattern risk lives, so the block boundary has to
// stop at the closing brace rather than running on into the next declaration.
test("capabilityFieldNames stops at the end of the block", () => {
  const names = capabilityFieldNames({
    text: 'type Capabilities struct {\n\tA bool `json:"a"`\n}\ntype Other struct {\n\tC bool `json:"c"`\n}\n',
    marker: "type Capabilities struct {",
    terminators: ["\n}"],
    pattern: /json:"([A-Za-z0-9_]+)"/g,
  });
  assert.deepEqual(names, ["a"]);
});

// A marker that stops matching must return null, not an empty list that the
// comparison below would then read as a set with nothing missing.
test("capabilityFieldNames returns null when the declaration is gone", () => {
  assert.equal(
    capabilityFieldNames({
      text: "nothing here",
      marker: "type Capabilities struct {",
      terminators: ["\n}"],
      pattern: /json:"([A-Za-z0-9_]+)"/g,
    }),
    null,
  );
});

// The convention difference the normalisation exists for: the wire and TypeScript
// are camelCase, the Python dataclass is snake_case, and that is not a disagreement.
test("capability sets agree across naming conventions", () => {
  assert.deepEqual(
    capabilityProblems({
      sets: [
        { language: "Go", names: ["maxBytes", "maxMultipartUploads"] },
        { language: "TypeScript", names: ["maxBytes", "maxMultipartUploads"] },
        { language: "Python", names: ["max_bytes", "max_multipart_uploads"] },
      ],
    }),
    [],
  );
});

// The failure that motivated the gate: a field the writer publishes and a reader
// never declares is a capability no client can report.
test("a capability missing from a reader is reported with both sides named", () => {
  const problems = capabilityProblems({
    sets: [
      { language: "Go", names: ["maxBytes", "maxMultipartUploads"] },
      { language: "TypeScript", names: ["maxBytes"] },
      { language: "Python", names: ["max_bytes", "max_multipart_uploads"] },
    ],
  });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /declared in Go, Python but not in TypeScript/);
});

// The same failure in the other direction: a field a reader declares and the
// writer never sends is one the reader cannot rely on.
test("a capability the writer does not publish is reported", () => {
  const problems = capabilityProblems({
    sets: [
      { language: "Go", names: ["maxBytes"] },
      { language: "TypeScript", names: ["maxBytes", "imaginary"] },
      { language: "Python", names: ["max_bytes"] },
    ],
  });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /imaginary is declared in TypeScript but not in Go, Python/);
});

// A declaration that could not be found must fail loudly. Reporting a field per
// field against an empty set would bury the cause in noise.
test("an undiscovered capability set fails rather than comparing as empty", () => {
  const problems = capabilityProblems({
    sets: [
      { language: "Go", names: null },
      { language: "TypeScript", names: ["maxBytes"] },
      { language: "Python", names: ["max_bytes"] },
    ],
  });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /no longer declared in Go/);
});


test("capability extraction rejects unterminated and empty declarations", () => {
  for (const text of ['type Capabilities struct {\n A bool `json:"a"`', 'type Capabilities struct {\n}']) {
    assert.equal(capabilityFieldNames({ text, marker: "type Capabilities struct {", terminators: ["\n}"], pattern: /json:"([A-Za-z0-9_]+)"/g }), null);
  }
  assert.equal(capabilityProblems({ sets: [{ language: "Go", names: [] }] }).length, 1);
});

test("the real readiness extractor includes Blood capability fields", () => {
  const sets = readinessCapabilitySets({
    bloodReady: 'let ready_json: str = "{\"capabilities\":{\"a\":true,\"b\":${x}}}\n"',
    tsReady: 'export interface StowReadyCapabilities {\n  a: boolean;\n  b: boolean;\n}\n',
    pyReady: 'class StowCapabilities:\n    a: bool\n    b: bool\n\n@dataclass\nclass Other:\n',
  });
  assert.deepEqual(sets[0].names, ["a", "b"]);
  assert.deepEqual(capabilityProblems({ sets }), []);
});

const nativeOptional = {
  "@chester-hill-solutions/stow-s3-darwin-arm64": "0.3.5",
  "@chester-hill-solutions/stow-s3-darwin-x64": "0.3.5",
  "@chester-hill-solutions/stow-s3-linux-arm64": "0.3.5",
  "@chester-hill-solutions/stow-s3-linux-x64": "0.3.5",
};
const optionalLock = () => ({ packages: {
  "": { optionalDependencies: { ...nativeOptional } },
  ...Object.fromEntries(Object.keys(nativeOptional).map((name) => [`node_modules/${name}`, { optional: true, version: "0.3.5" }])),
} });

test("optional carriers can declare their version without registry artifact metadata", () => {
  assert.deepEqual(optionalLockProblems(nativeOptional, optionalLock()), []);
});

test("each native carrier needs a version before npm ci can use its lock record", () => {
  for (const name of Object.keys(nativeOptional)) {
    const lock = optionalLock();
    delete lock.packages[`node_modules/${name}`].version;
    assert.ok(optionalLockProblems(nativeOptional, lock).some((problem) => problem.includes(name)));
  }
});

test("each dropped native carrier lock record is rejected", () => {
  for (const name of Object.keys(nativeOptional)) {
    const lock = optionalLock();
    delete lock.packages[`node_modules/${name}`];
    assert.ok(optionalLockProblems(nativeOptional, lock).some((problem) => problem.includes(name)));
  }
});

test("nonoptional or wrong-version carrier records are rejected", () => {
  for (const name of Object.keys(nativeOptional)) {
    const lock = optionalLock();
    lock.packages[`node_modules/${name}`] = { optional: false };
    assert.ok(optionalLockProblems(nativeOptional, lock).some((problem) => problem.includes(name)));
    lock.packages[`node_modules/${name}`] = { optional: true, version: "0.3.4" };
    assert.ok(optionalLockProblems(nativeOptional, lock).some((problem) => problem.includes(name)));
  }
});

test("missing or mismatched root optional dependency edges are rejected", () => {
  for (const name of Object.keys(nativeOptional)) {
    const lock = optionalLock();
    delete lock.packages[""].optionalDependencies[name];
    assert.ok(optionalLockProblems(nativeOptional, lock).some((problem) => problem.includes(name)));
  }
});

test("the native version anchors the client and compatibility checks", () => {
  assert.match(versionProblems({ ...all("1"), bloodVersion: undefined })[0], /STOW_VERSION/);
  assert.equal(versionProblems({ ...all("1"), bloodVersion: "2" }).length, 3);
});

test("ownership checks require all three markers to agree", () => {
  const markers = { bloodMarker: ".stow-owner", goMarker: ".stow-owner", tsMarker: ".stow-owner" };
  assert.deepEqual(ownershipProblems(markers), []);
  for (const key of Object.keys(markers)) {
    for (const value of [undefined, ".other"]) {
      assert.ok(ownershipProblems({ ...markers, [key]: value }).length);
    }
  }
});

test("filtered exports still enforce the native versions and ownership marker", () => {
  const versions = { ...all("1"), goVersion: undefined, nativeOnly: true };
  const markers = { bloodMarker: ".stow-owner", tsMarker: ".stow-owner", nativeOnly: true };
  assert.deepEqual(versionProblems(versions), []);
  assert.deepEqual(ownershipProblems(markers), []);
  assert.ok(versionProblems({ ...versions, packageVersion: "2" }).length);
  assert.ok(ownershipProblems({ ...markers, tsMarker: ".other" }).length);
  assert.ok(ownershipProblems({ ...markers, bloodMarker: undefined }).length);
});
