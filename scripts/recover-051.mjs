import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { assertClientVersions, assertReadiness, PACKAGE_NAMES, readReadiness, REGISTRY, REPOSITORY } from "./npm-publication.mjs";
import { isPublished, main, publishPlan, publishTarball } from "./publish-if-absent.mjs";
import { publicationChoice } from "./release-plan.mjs";

const [mode, ...files] = process.argv.slice(2);
const read = name => JSON.parse(readFileSync(new URL(name, import.meta.url)));
const expected = read("./recover-051.json").expected_tarballs;
const [core, existing, ...missing] = PACKAGE_NAMES;
const version = "0.5.1";
const order = [existing, ...missing, core];

function authorize() {
  const env = process.env;
  const ref = "refs/heads/post-rc6/zero-go";
  const sha = execFileSync("git", ["rev-parse", "HEAD"], {encoding: "utf8"}).trim();
  assert.equal(env.GITHUB_SHA, sha);
  assert.equal(env.APPROVAL, `0.5.1:53198846595:${sha}`);
  assert.equal(env.GITHUB_REPOSITORY, REPOSITORY);
  assert.equal(env.GITHUB_ACTOR, "wra-sol");
  assert.equal(env.GITHUB_EVENT_NAME, "workflow_dispatch");
  assert.equal(env.GITHUB_REF, ref);
  assert.equal(env.GITHUB_RUN_ATTEMPT, "1");
  assert.equal(env.GITHUB_WORKFLOW_REF, `${REPOSITORY}/.github/workflows/release.yml@${ref}`);
  assert.equal(env.GITHUB_ACTIONS, "true");
  assert.equal(env.RUNNER_ENVIRONMENT, "github-hosted");
  assert.ok(env.ACTIONS_ID_TOKEN_REQUEST_URL && env.ACTIONS_ID_TOKEN_REQUEST_TOKEN);
  assertClientVersions(process.versions.node, execFileSync("npm", ["--version"], {encoding: "utf8"}).trim());
  assertReadiness(readReadiness());
  assert.equal(publicationChoice(read("./release-policy.json"), version), true);
}

// A positive version lookup alone is insufficient for an anonymous install.
async function readable(name, tarball) {
  const found = await isPublished(name, version);
  if (!found) return null;
  assert.equal(found.integrity, expected[name].integrity);
  const request = url => fetch(url, {
    credentials: "omit", redirect: "error", cache: "no-store", signal: AbortSignal.timeout(15_000),
  });
  const response = await request(`${REGISTRY}/${encodeURIComponent(name)}`);
  assert.equal(response.status, 200);
  const doc = await response.json();
  assert.equal(doc.name, name);
  if (!doc.versions[version]) return null;
  const dist = doc.versions[version].dist;
  assert.equal(dist.integrity, found.integrity);
  assert.equal(dist.tarball, `${REGISTRY}/${name}/-/${name.split("/")[1]}-${version}.tgz`);
  if (doc["dist-tags"].latest === "0.4.4") return null;
  assert.equal(doc["dist-tags"].latest, version);
  const body = await request(dist.tarball);
  if (body.status === 404) return null;
  assert.equal(body.status, 200);
  assert.ok(Buffer.from(await body.arrayBuffer()).equals(readFileSync(tarball)), `public byte mismatch: ${name}`);
  console.log("Verified anonymous download", name, found.integrity);
  return found;
}

assert.ok(mode === "--check" || mode === "--publish");
if (mode === "--publish") authorize();
const plan = await publishPlan(files, isPublished);
assert.deepEqual(plan.map(step => step.name), order);
for (const step of plan) {
  assert.equal(step.version, version);
  assert.equal(step.integrity, expected[step.name].integrity);
  assert.equal(step.action, step.name === existing ? "skip" : "publish");
  console.log("Pinned", step.action, step.name, step.integrity);
}
assert.ok(await readable(existing, plan[0].tarball));
if (mode === "--publish") {
  const submitted = new Set();
  const result = await main(["node", "recover", ...files], {
    authorize,
    async lookup(name, v, file) {
      assert.equal(v, version);
      if (submitted.has(name)) return readable(name, file);
      const found = await isPublished(name, v);
      assert.equal(found !== null, name === existing, `registry changed: ${name}`);
      return found;
    },
    publish(step) {
      assert.equal(step.name, order[submitted.size + 1]);
      assert.equal(step.version, version);
      assert.equal(step.integrity, expected[step.name].integrity);
      submitted.add(step.name);
      publishTarball(step);
    },
  });
  assert.equal(result, 0);
  assert.deepEqual([...submitted], [...missing, core]);
}
