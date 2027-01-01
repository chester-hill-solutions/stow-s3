import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

test("native CI diagnoses missing LLD and preserves tool names in a clean environment", {
  skip: process.platform !== "linux",
}, t => {
  const root = mkdtempSync(join(tmpdir(), "native-tools-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bin = join(root, "bin");
  mkdirSync(bin);
  mkdirSync(join(root, ".cache/blood/v1/pkgs"), { recursive: true });
  const tool = (name, body) => writeFileSync(join(bin, name), `#!/bin/bash\nset -eu\n${body}\n`, { mode: 0o755 });
  for (const name of ["dirname", "mkdir", "ln", "mktemp", "realpath", "rm", "env", "sed"]) {
    symlinkSync(`/usr/bin/${name}`, join(bin, name));
  }
  for (const name of ["node", "bun", "clang"]) tool(name, "exit 0");
  tool("blood", "echo 'blood 0.0.26'");
  // Simulate Ubuntu shipping Go in the same directory as ordinary system tools.
  const system = join(root, "usr/bin");
  mkdirSync(system, { recursive: true });
  for (const name of ["go", "gofmt", "gccgo", "git"]) symlinkSync("/usr/bin/git", join(system, name));
  tool("python3", "exit 42");
  tool("python3.12", "echo '3.12 fixture'");
  tool("uv", `
    [[ $1 == venv && -z \${STOW_POISON:-} && $LD_LIBRARY_PATH == "$HOME/lib" ]]
    [[ $(realpath "$(command -v python3)") == "$HOME/bin/python3.12" ]]
    [[ $(realpath "$(command -v python3.12)") == "$HOME/bin/python3.12" ]]
    [[ $PATH == "$RUNNER_TEMP/tools" ]]
    for name in go gofmt gccgo; do
      if command -v "$name"; then exit 1; fi
    done
    for name in bash sh env git make cc as ld ar objdump openssl patch tar find sha256sum node bun clang ld.lld; do
      [[ -x "$PATH/$name" ]] || { echo "missing $name"; exit 1; }
    done
    /usr/bin/python3 -IB -c 'import os, sys; sys.path.insert(0, "conformance/native")
from native_process import child_env
assert child_env()["PATH"] == os.environ["RUNNER_TEMP"] + "/tools"'
    ld.lld --version
    exit 37`);
  const run = (PATH = `${bin}:${system}:/usr/bin:/bin`) => spawnSync("/bin/bash", ["scripts/check-native-ci.sh"], {
    env: { HOME: root, RUNNER_TEMP: root, PATH, pythonLocation: root, BLOOD: join(bin, "blood"), STOW_POISON: "1" },
    encoding: "utf8",
  });
  const absent = run(bin);
  assert.notEqual(absent.status, 0);
  assert.match(absent.stderr, /ld\.lld/);
  tool("lld", `[[ \${0##*/} == ld.lld && $1 == --version ]] && echo "LLD 18"`);
  symlinkSync("lld", join(bin, "ld.lld"));
  const probe = run();
  assert.equal(probe.status, 37, probe.stdout + probe.stderr);
  assert.match(probe.stdout, /LLD 18/);
  tool("blood", "echo 'blood 0.0.260'");
  const wrong = run();
  assert.equal(wrong.status, 1);
  assert.match(wrong.stderr, /expected Blood 0\.0\.26/);
});
