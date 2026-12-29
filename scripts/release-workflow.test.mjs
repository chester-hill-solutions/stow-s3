import { spawnSync } from "node:child_process";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const workflow = readFileSync(new URL("../.github/workflows/release.yml", import.meta.url), "utf8");
const steps = workflow.split(/(?=^      - name: )/m);

function step(name) {
  const found = steps.find((block) => block.startsWith(`      - name: ${name}\n`));
  assert.ok(found, `missing release step: ${name}`);
  return found;
}

test("planning checks versions and native builds need no Go setup", () => {
  const [, plan, , build] = workflow.split(/^  (?:plan|test|build|consumer):$/m);
  assert.match(plan, /node scripts\/check-version\.mjs[\s\S]*node scripts\/release-plan\.mjs/);
  assert.match(build, /make build/);
  for (const job of [plan, build]) assert.doesNotMatch(job, /actions\/setup-go|\.go-version/);
});

test("CI keeps independent checks and compiles the benchmark module after pinned lint", () => {
  const ci = readFileSync(new URL("../.github/workflows/ci.yml", import.meta.url), "utf8");
  const jobs = ci.split(/^  (?=[\w-]+:$)/m);
  const targets = { Build: "build", Lint: "lint", Test: "test-race", Conformance: "test-conformance" };
  const [build, lint] = Object.entries(targets).map(([name, target]) => {
    const job = jobs.find(block => block.startsWith(`${name.toLowerCase()}:\n    name: ${name}\n`));
    assert.ok(job?.includes(`\n        run: make ${target}\n`), `missing ${name} check`);
    assert.doesNotMatch(job.replace("        if: runner.os != 'Windows'\n        shell: bash", ""), /^ +(?:needs|if|continue-on-error):/m);
    return job;
  });
  const native = jobs.find(block => block.startsWith("native:\n"));
  assert.ok(native?.includes("      - *setup-flypassed\n"));
  assert.doesNotMatch(native, /setup-go|\.go-version|(?:needs|if|continue-on-error|shell):/);
  assert.match(native, /setup-blood.*setup-node.*setup-python.*setup-bun.*setup-uv.*- run: scripts\/check-native-ci\.sh\n/s);
  assert.doesNotMatch(build, /setup-go|\.go-version|blood-build|benchmark\/go|\bgo\s/);
  assert.match(build, /setup-blood.*run: make build\n.*setup-node.*run: make test-benchmark\n/s);
  assert.match(lint, /setup-go.*go-version-file: \.go-version.*setup-blood.*run: make lint\n.*working-directory: benchmark\/go\n        run: \|\n/s);
  assert.ok(lint.includes("          go mod download\n          go build ./...\n          go test -run '^$' ./...\n"));
});

function condition(block) {
  const found = block.match(/^        if: (.+)$/m);
  assert.ok(found, "anonymous registry verification must have an explicit condition");
  return found[1];
}

test("anonymous npm verification stays required when registry publication is selected", () => {
  const npm = step("Verify exact published npm versions as anonymous consumers");
  assert.equal(condition(npm), "startsWith(github.ref, 'refs/tags/v') && needs.plan.outputs.publish_packages == 'true'");
  assert.match(npm, /npm install .*--userconfig=.*stow-s3@\$version/);
  assert.match(npm, /node smoke-npm-consumer\.mjs "\$version"/);
  assert.match(npm, /--cache="\$RUNNER_TEMP\/anonymous-npm-cache"/);
  assert.match(npm, /cp scripts\/smoke-npm-consumer\.mjs scripts\/assert-consumer-binary\.mjs/);
  assert.doesNotMatch(npm, /pip install|smoke-python-consumer/);
});

test("anonymous Python verification has exactly the PyPI publication condition", () => {
  const python = step("Verify exact published PyPI version as anonymous consumer");
  const publish = step("Publish to PyPI");
  assert.equal(condition(python), condition(publish));
  assert.equal(condition(python), "startsWith(github.ref, 'refs/tags/v') && needs.plan.outputs.publish_packages == 'true' && steps.pypi.outputs.status == 'enabled'");
  assert.match(python, /pip install --index-url=https:\/\/pypi\.org\/simple "stow-s3==\$version"/);
  assert.match(python, /python-consumer\/bin\/python smoke-python-consumer\.py/);
  assert.match(python, /version="\$\{RELEASE_VERSION#v\}"/);
  assert.match(python, /cp scripts\/smoke-python-consumer\.py/);
  assert.doesNotMatch(python, /npm install/);
});

test("all exact PyPI registry installs are gated by successful optional publication", () => {
  const installs = steps.filter((block) => block.includes('pip install --index-url=https://pypi.org/simple "stow-s3==$version"'));
  assert.equal(installs.length, 1);
  assert.equal(condition(installs[0]), condition(step("Publish to PyPI")));
});

test("every registry publish and consumer step is gated by the explicit distribution plan", () => {
  for (const name of ["Publish platform packages", "Publish npm package", "Publish to PyPI", "Verify exact published npm versions as anonymous consumers", "Verify exact published PyPI version as anonymous consumer"]) {
    assert.match(condition(step(name)), /needs\.plan\.outputs\.publish_packages == 'true'/);
    assert.match(condition(step(name)), /startsWith\(github\.ref, 'refs\/tags\/v'\)/);
  }
  for (const name of ["Require release account setup", "Preflight exact npm artifacts", "Download live provider receipts"]) {
    assert.equal(condition(step(name)), "needs.plan.outputs.publish_packages == 'true'");
  }
});

test("downloads retain build, test and consumer gates when live-provider job is skipped", () => {
  const release = workflow.slice(workflow.indexOf("  release:"));
  for (const job of ["plan", "build", "test", "consumer"]) assert.ok(release.includes(`needs.${job}.result == 'success'`));
  assert.match(release, /needs\.plan\.outputs\.publish_packages == 'false' \|\| needs\.live_gate\.result == 'success'/);
  assert.equal(condition(step("Publish release")), "startsWith(github.ref, 'refs/tags/v')");
  assert.match(step("Publish release"), /body_path: \$\{\{ needs\.plan\.outputs\.notes_file \}\}/);
});

test("future npm publication uses npmjs OIDC without a legacy token or added permissions", () => {
  assert.doesNotMatch(workflow, /npm\.pkg\.github\.com|secrets\.NPM_TOKEN|STOW_NPM_PUBLISH_READY/);
  const publishingJob = workflow.slice(workflow.indexOf("  release:"));
  assert.match(publishingJob, /node-version: 24\n\s+registry-url: https:\/\/registry\.npmjs\.org\n\s+package-manager-cache: false/);
  assert.match(step("Require release account setup"), /node scripts\/check-npm-publish-readiness\.mjs/);
  assert.doesNotMatch(step("Require release account setup"), /warning|REHEARSING|NPM_READY/);
  assert.match(workflow, /permissions:\n  contents: write\n  id-token: write/);
  assert.doesNotMatch(workflow, /packages: write|npm stage|npm trust/);
});

test("packed and anonymous consumers use empty configuration and no GitHub scope binding", () => {
  for (const block of [step("Install packed packages outside the checkout"), step("Verify exact published npm versions as anonymous consumers")]) {
    assert.match(block, /env -u NODE_AUTH_TOKEN -u NPM_TOKEN/);
    assert.match(block, /--registry=https:\/\/registry\.npmjs\.org/);
    assert.match(block, /--userconfig=/); assert.match(block, /--globalconfig=/);
    assert.doesNotMatch(block, /--@chester-hill-solutions:registry|npm\.pkg\.github\.com/);
  }
});

test("packed native consumer exercises installed-carrier MCP resources, editing, and checkpoint", () => {
  const packed = step("Install packed packages outside the checkout");
  assert.match(packed, /cp scripts\/smoke-npm-consumer\.mjs scripts\/smoke-mcp-consumer\.mjs scripts\/assert-consumer-binary\.mjs/);
  assert.match(packed, /@modelcontextprotocol\/sdk@1\.32\.1/);
  assert.match(packed, /node smoke-mcp-consumer\.mjs/);
  assert.match(packed, /env -u STOW_BIN -u NODE_PATH/);
  assert.match(packed, /cd "\$RUNNER_TEMP\/npm-consumer"/);
  assert.match(workflow, /consumer:\n[\s\S]*matrix:[\s\S]*runner: ubuntu-24\.04[\s\S]*runner: ubuntu-24\.04-arm[\s\S]*runner: macos-15-intel[\s\S]*runner: macos-15/);
});

test("the native consumer tests the downloaded server without a local Blood build", () => {
  const check = step("Test the downloaded native archive");
  assert.match(check, /tar -xzf "dist\/native\/stow-\$\{\{ matrix.target \}\}.tar.gz" -C "\$RUNNER_TEMP" stow-s3/);
  for (const variable of ["STOW_BLOOD_APP", "STOW_CONTRACT_BINARY"]) {
    assert.ok(check.includes(`${variable}: \${{ runner.temp }}/stow-s3`));
  }
  assert.ok(check.includes("source scripts/require-tests.sh"));
  assert.match(check, /STOW_CONFORMANCE_EXTERNAL: blood/);
  assert.match(check, /"\$STOW_BLOOD_APP" doctor --json/);
  assert.match(check, /shasum -a 256 "\$STOW_BLOOD_APP"/);
  assert.match(check, /require_tests \.\/conformance TestSharedCorpus TestWorkspaceContractHoldsInTheCLI TestTheRegistryFlagTableMatchesTheBinary\n/);
  assert.match(check, /require_tests \.\/conformance\/bloodapp TestBloodServeGlobalConcurrencyLimitAcrossShards TestBloodServeAdmissionWhileReadingBody TestBloodServeRequestSizeBeforeAuth TestBloodServeAdmissionUntilResponseDrain TestBloodServeSharedDownloadBudget TestBloodServeDownloadSelectionUnderPressure\n/);
});

// Run the checked-in gate with synthetic verbose output, never a real Go binary.
function runGate(command, input, { status = 0, host = "Linux", target = "linux-amd64" } = {}) {
  const script = `
    uname() { echo "$HOST_OS"; }
    go() {
      local IFS=" "
      echo "$*" >&2
      cat
      return "$GO_STATUS"
    }
    source scripts/require-tests.sh
    ${command}
  `;
  return spawnSync("bash", ["-c", script], {
    cwd: new URL("../", import.meta.url), input, encoding: "utf8",
    env: { PATH: process.env.PATH, GO_STATUS: String(status), HOST_OS: host, TARGET: target },
  });
}

test("native archive gate requires exact passes and propagates Go failures", () => {
  const run = (input, status) => runGate("require_tests ./example TestOne TestTwo", input, { status });
  const one = "--- PASS: TestOne (0.01s)\n";
  const both = one + "--- PASS: TestTwo (0.01s)\n";
  assert.equal(run(both).stderr.trim(), "test -count=1 -v ./example -run ^(TestOne|TestTwo)$");
  assert.equal(run(both).status, 0);
  assert.equal(run(one).status, 1);
  assert.equal(run(one + "--- PASS: TestTwoExtra (0.01s)\n").status, 1);
  assert.equal(run(one + "--- SKIP: TestTwo (0.01s)\n").status, 1);
  assert.equal(run(both + "    --- SKIP: TestTwo/tls (0.01s)\n").status, 1);
  assert.equal(run(both, 1).status, 1);
});

test("packed migration uses pinned public readers on the native consumer matrix", () => {
  const check = step("Rehearse migration and rollback with published binaries");
  assert.match(check, /TARGET: \$\{\{ matrix.target \}\}/);
  assert.match(check, /STOW_BLOOD_APP: \$\{\{ runner.temp \}\}\/stow-s3/);
  assert.match(check, /STOW_BLOOD_LEGACY_APP: .*\/v0\.4\.4\/stow-s3/);
  assert.match(check, /STOW_BLOOD_RC4_APP: .*\/0\.5\.0-rc\.4\/stow-s3/);
  assert.match(check, /fetch_release v0\.4\.4 [a-f0-9]{64}/);
  assert.match(check, /fetch_release 0\.5\.0-rc\.4 [a-f0-9]{64}/);
  assert.equal(check.match(/shasum -a 256 -c -/g)?.length, 2);
  assert.match(check, /source scripts\/require-tests\.sh\n +require_tests \.\/conformance\/bloodapp --migration /);
  assert.doesNotMatch(check, /STOW_CONFORMANCE_EXTERNAL|STOW_CONTRACT_BINARY/);
});

test("packed migration requires all 21 cases and selects future reader tests", () => {
  const check = step("Rehearse migration and rollback with published binaries");
  const command = check.match(/require_tests [^\n]+(?:\n +TestBlood\w+ *\\?)*/)[0];
  const names = [
    "ReleasedCompositeETag", "ReleasedDowngradeGuard", "ReleasedStoreMigration", "ReleasedWorkspaceRecovery",
    "MigrationBodyOwnership", "MigrationCommand", "MigrationInterruptedPublication", "MigrationPartTimestampAndChecksum",
    "MigrationRefusesAdditionalStageMembers", "MigrationRefusesAmbiguousState", "MigrationRefusesDuplicateObjectKeys",
    "MigrationRefusesInvalidFilenames", "MigrationRefusesLinksAndLiveSources", "MigrationRejectsMixedMarkers",
    "WorkspaceCheckpointPermissionsAcross044", "WorkspaceCheckpointReadsRC4", "WorkspaceCheckpointPreservesExistingDestination",
    "WorkspaceImportPreservesExistingDestination", "WorkspacePortableCheckpointRoundTrip", "WorkspaceCheckpointDeltaIntegrity",
    "MCPWorkspacePortableCheckpointObjectsAndDiff",
  ].map(name => `TestBlood${name}`);
  const run = (input, options) => runGate(command, input, options);
  const invalid = "TestBloodMigrationRefusesInvalidFilenames";
  const pass = name => `--- PASS: ${name} (0.01s)\n`;
  const all = names.map(pass).join("");
  const other = all.replace(pass(invalid), "");
  const mac = { host: "Darwin", target: "darwin-arm64" };
  const skip = `=== RUN   ${invalid}\n    blood_migration_records_test.go:66: filesystem rejects non-UTF-8 names\n--- SKIP: ${invalid} (0.05s)\n`;
  const green = run(all);
  assert.equal(green.status, 0);
  const selector = green.stderr.trim().split(" -run ")[1];
  assert.ok(green.stderr.startsWith("test -count=1 -v ./conformance/bloodapp -run ^("));
  const selected = new RegExp(selector);
  for (const name of [...names, "TestBloodReleasedFuture", "TestBloodMigrationFuture"]) assert.ok(selected.test(name), name);
  assert.ok(!selected.test("TestBloodWorkspaceCheckpointReadsRC4Extra"));
  assert.equal(run(all + pass("TestBloodReleasedFuture")).status, 0);
  assert.equal(run(all + "--- SKIP: TestBloodMigrationFuture (0.01s)\n").status, 1);
  assert.equal(run(all, { status: 7 }).status, 7);
  for (const name of names) {
    assert.equal(run(all.replace(pass(name), pass(`${name}Extra`)), mac).status, 1, name);
  }
  assert.equal(run(all, mac).status, 0);
  const allowed = run(other + skip, mac);
  assert.equal(allowed.status, 0);
  assert.match(allowed.stdout, /::notice::.*TestBloodMigrationRefusesInvalidFilenames/);
  assert.equal(run(other + skip, { ...mac, target: "darwin-amd64" }).status, 0);
  assert.equal(run(other + skip, { ...mac, status: 7 }).status, 7);
  assert.equal(run(other + skip + skip, mac).status, 1);
  assert.equal(run(other + skip.replace("records_test.go", "faults_test.go"), mac).status, 1);
  assert.equal(run(other + skip).status, 1);
  assert.equal(run(other + skip, { target: "darwin-arm64" }).status, 1);
  assert.equal(run(other + skip, { host: "Darwin" }).status, 1);
  assert.equal(run(other + skip.replace("filesystem rejects non-UTF-8 names", "STOW_BLOOD_APP not set"), mac).status, 1);
  assert.equal(run(other + skip.replace("RUN   Test", "RUN   OtherTest"), mac).status, 1);
  assert.equal(run(all + skip.replaceAll(invalid, `${invalid}/child`), mac).status, 1);
  assert.equal(run(all + skip.replaceAll(invalid, names[0]), mac).status, 1);
});

test("Linux archives and wheels target glibc 2.34 without packed relocations", () => {
  const build = workflow.slice(workflow.indexOf("\n  build:"), workflow.indexOf("\n  consumer:"));
  assert.match(build, /BLOOD_CPU: .*'generic'/);
  assert.match(build, /BLOOD_NO_RELR: .*'1'/);
  for (const arch of ["aarch64", "x86_64"]) {
    const tag = `manylinux_2_34_${arch}`;
    assert.ok(build.includes(`platform_tag: ${tag}`));
    assert.ok(step("Verify wheel set").includes(tag));
  }
});

test("Intel macOS uses the fixed stat ABI with the same locked packages", () => {
  const build = workflow.slice(workflow.indexOf("\n  build:"), workflow.indexOf("\n  consumer:"));
  assert.match(build, /blood_target: x86_64-apple-darwin/);
  assert.doesNotMatch(build, /blood_version/);
  const setup = readFileSync(new URL("../.github/actions/setup-blood/action.yml", import.meta.url), "utf8");
  const workspace = readFileSync(new URL("../blood/workspace.blood", import.meta.url), "utf8");
  assert.ok(setup.includes('default: "0.0.26"'));
  assert.ok(workspace.includes('toolchain: "0.0.26"'));
  const manifest = readFileSync(new URL("../blood/app/package.blood", import.meta.url), "utf8");
  for (const name of ["http", "tar", "tls"]) {
    assert.ok(manifest.includes(`tag: "v0.0.26", path: "pkg/${name}"`));
  }
});

test("cross-built wheels are installed on the matching consumer host", () => {
  const build = workflow.slice(workflow.indexOf("\n  build:"), workflow.indexOf("\n  consumer:"));
  const consumer = workflow.slice(workflow.indexOf("\n  consumer:"), workflow.indexOf("\n  live_gate:"));
  assert.match(build, /arch: amd64\n +runner: macos-15\n +platform_tag: macosx_15_0_x86_64\n +blood_target: x86_64-apple-darwin/);
  assert.match(build, /platform_tag: macosx_15_0_arm64/);
  assert.doesNotMatch(build, /smoke-python-consumer/);
  assert.match(consumer, /target: darwin-amd64\n +runner: macos-15-intel/);
  assert.match(consumer, /name: wheel-\$\{\{ matrix\.target \}\}\n +path: \$\{\{ runner\.temp \}\}\/wheel/);
  assert.match(consumer, /--no-index "\$RUNNER_TEMP"\/wheel\/\*\.whl/);
  assert.match(consumer, /env -u STOW_BIN -u PYTHONPATH .*smoke-python-consumer\.py/);
});

test("release test job checks committed generated output before any regeneration", () => {
  const testJob = workflow.slice(workflow.indexOf("  test:"), workflow.indexOf("  build:"));
  const generatedCheck = testJob.indexOf("- name: Verify generated output");
  assert.ok(generatedCheck >= 0);
  assert.match(testJob.slice(generatedCheck), /run: make check-generated/);
  for (const regeneration of ["make test-all", "make build", "npm pack"]) {
    const regenerationIndex = testJob.indexOf(regeneration);
    assert.ok(regenerationIndex > generatedCheck, `${regeneration} must follow the generated-output check`);
  }
});

test("Verify release provisions the mixed conformance tools before test-all", () => {
  const [, job] = workflow.split(/^  (?:test|build):$/m);
  const ci = readFileSync(new URL("../.github/workflows/ci.yml", import.meta.url), "utf8");
  const beforeTests = job.slice(job.indexOf("run: make check-generated"), job.indexOf("run: make test-all"));
  for (const anchor of ["parity-python", "parity-uv"]) {
    const setup = ci.split(`      - &${anchor}\n`)[1].split("\n      - ")[0];
    assert.match(setup, /uses: [\w/-]+@[a-f0-9]{40}\b/);
    assert.ok(beforeTests.includes(setup), `missing CI ${anchor} pin before test-all`);
  }
  assert.match(beforeTests, /python-version: "3\.12"/);
  assert.match(beforeTests, /version: "0\.13\.4"/);
  assert.doesNotMatch(beforeTests, /^ +(?:if|continue-on-error):/m);
});

test("benchmark verification copies uv from the pinned multi-platform index", () => {
  const dockerfile = readFileSync(new URL("../benchmark/docker/verify.Dockerfile", import.meta.url), "utf8");
  assert.deepEqual(dockerfile.split("\n").filter(line => line.includes("ghcr.io/astral-sh/uv:")), [
    "COPY --from=ghcr.io/astral-sh/uv:0.13.4@sha256:9f130421e930bfbdc563c00740466603f8723158e90297d07957c2294640262b /uv /usr/local/bin/uv",
  ]);
});
