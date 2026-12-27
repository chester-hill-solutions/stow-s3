import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const home = readFileSync(new URL("../index.html", import.meta.url), "utf8");

export function agentBlock(id) {
  const match = home.match(new RegExp(`<code id="fixture-agent-${id}"[^>]*>([\\s\\S]*?)</code>`));
  assert.ok(match, `missing agent example: ${id}`);
  return match[1].replaceAll("&gt;", ">").replaceAll("&lt;", "<").replaceAll("&amp;", "&");
}

// Use the website's actual copy targets with a local origin and the binary under test.
export function prepareAgent(cwd, binary, team) {
  const run = (cmd, ...args) => execFileSync(cmd, args, {
    cwd, encoding: "utf8", stdio: "pipe", env: { ...process.env, STOW_BIN: binary, GIT_ALLOW_PROTOCOL: "file" },
  });
  const script = (id) => run("bash", "-c", 'stow-s3() { "$STOW_BIN" "$@"; }\n' +
    agentBlock(id).replace("https://github.com/your-org/your-repo.git", "./origin"));
  mkdirSync(join(cwd, "origin"));
  writeFileSync(join(cwd, "origin", "README.md"), "Tracked result");
  run("git", "init", "-q", "-b", "main", "origin");
  run("git", "-C", "origin", "add", "README.md");
  run("git", "-C", "origin", "-c", "user.name=Test", "-c", "user.email=test@example.org",
    "-c", "commit.gpgsign=false", "commit", "-qm", "Seed agent example");
  const manifest = { ...JSON.parse(agentBlock("manifest")), team };
  writeFileSync(join(cwd, "task.json"), JSON.stringify(manifest));
  script("prepare");
  const ready = JSON.parse(readFileSync(join(cwd, "task-ready.json"), "utf8"));
  assert.equal(run("bash", "-c", 'cd "$1" && cat README.md', "agent", ready.working_directory), "Tracked result");
  return { ready, script };
}
