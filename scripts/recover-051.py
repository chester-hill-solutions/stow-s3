"""Read-only recovery of the verified inputs to the interrupted v0.5.1 publication."""

import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

REPO = "chester-hill-solutions/stow-s3"
PIN = json.loads(Path("scripts/recover-051.json").read_bytes())
RUN = f"actions/runs/{PIN['run']}"


def require(ok, label):
    if not ok:
        raise SystemExit(f"Recovery refused: {label}")


def gh(path, *options):
    return subprocess.check_output(
        ["gh", "api", "--hostname", "github.com", f"repos/{REPO}/{path}", *options], timeout=120)


def api(path):
    return json.loads(gh(path))


def original_run():
    ref = api("git/ref/tags/v0.5.1")
    require(ref["ref"] == "refs/tags/v0.5.1" and ref["object"]["type"] == "tag"
            and ref["object"]["sha"] == PIN["tag_object"], "annotated tag changed")
    tag = api(f"git/tags/{PIN['tag_object']}")
    require(tag["sha"] == PIN["tag_object"] and tag["tag"] == PIN["tag"] == "v0.5.1"
            and tag["object"]["type"] == "commit" and tag["object"]["sha"] == PIN["commit"], "tag target")
    run = api(RUN)
    require(run["repository"]["full_name"] == REPO and run["id"] == PIN["run"] == 53198846595
            and run["run_attempt"] == PIN["attempt"] == 1 and run["head_sha"] == PIN["commit"]
            and run["head_branch"] == tag["tag"] and run["event"] == "push"
            and run["workflow_id"] == PIN["workflow_id"] and run["path"] == ".github/workflows/release.yml"
            and run["status"] == "completed" and run["conclusion"] == "failure", "original release run")
    jobs = api(f"{RUN}/attempts/1/jobs?per_page=100")
    require(jobs["total_count"] == len(jobs["jobs"]) == len(PIN["jobs"]) == 15
            and {j["name"]: j["id"] for j in jobs["jobs"]} == PIN["jobs"], "job inventory")
    for job in jobs["jobs"]:
        release = job["name"] == "Release"
        require(job["status"] == "completed" and job["head_sha"] == run["head_sha"]
                and job["run_id"] == run["id"] and job["run_attempt"] == 1
                and job["conclusion"] == ("failure" if release else "success"), job["name"])
        if release:
            steps = {s["name"]: s["conclusion"] for s in job["steps"]}
            require(len(steps) == len(job["steps"]) and PIN["publication_steps"].items() <= steps.items()
                    and [k for k, v in steps.items() if v == "failure"] == ["Publish platform packages"],
                    "unexpected publication failure")
    return run


def check_inventory(run):
    listing = api(f"{RUN}/artifacts?per_page=100")
    rows = listing["artifacts"]
    require(listing["total_count"] == len(rows) == len(PIN["artifacts"]) == 11
            and {a["name"] for a in rows} == set(PIN["artifacts"]), "artifact inventory")
    for row in rows:
        pin = PIN["artifacts"][row["name"]]
        origin = row["workflow_run"]
        require(row["expired"] is False and row["id"] == pin["id"] and row["digest"] == pin["digest"]
                and origin["id"] == run["id"] and origin["head_sha"] == run["head_sha"]
                and origin["head_branch"] == run["head_branch"], row["name"])


def stage(name, member, output, sha=None):
    pin = PIN["artifacts"][name]
    data = gh(f"actions/artifacts/{pin['id']}/zip")
    require("sha256:" + hashlib.sha256(data).hexdigest() == pin["digest"], f"{name} ZIP")
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        require(archive.namelist() == [member], f"{name} members")
        payload = archive.read(member)
    if not name.startswith("live-receipt-"):
        require(hashlib.sha256(payload).hexdigest() == sha, member)
    output.write_bytes(payload)


def recover():
    require(not os.path.lexists("dist"), "dist already exists")
    require(PIN["version"] == "0.5.1", "version")
    run = original_run()
    check_inventory(run)
    with tempfile.TemporaryDirectory(dir=".") as folder:
        root = Path(folder) / "dist"
        receipts = root / "live-receipts"
        receipts.mkdir(parents=True)
        require(set(PIN["archives"]) == {"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"},
                "archive set")
        for target, sha in PIN["archives"].items():
            filename = f"stow-{target}.tar.gz"
            stage(f"attempt-1-stow-{target}", filename, root / filename, sha)
        core = PIN["expected_tarballs"]["@chester-hill-solutions/stow-s3"]
        stage("npm-package", "chester-hill-solutions-stow-s3-0.5.1.tgz", root / "core.tgz", core["sha256"])
        for provider in ("cloudflare-r2", "custom"):
            stage(f"live-receipt-{provider}", provider + ".json", receipts / (provider + ".json"))
        binary = subprocess.check_output([sys.executable, "-ESB", "conformance/native/live_artifact.py",
                                          root / "stow-linux-amd64.tar.gz"], text=True).strip()
        require(binary == PIN["expected_tarballs"]["@chester-hill-solutions/stow-s3-linux-x64"]["binary_sha256"],
                "Linux executable")
        subprocess.run(["node", "--input-type=module", "-e", """
import {readFileSync} from 'node:fs';
import {verifyReceipts} from './scripts/check-live-receipts.mjs';
const [dir, commit, run, attempt, version, digest] = process.argv.slice(1);
const rows = ['cloudflare-r2', 'custom'].map(profile => {
  const row = JSON.parse(readFileSync(`${dir}/${profile}.json`, 'utf8'));
  if (row.profile !== profile) throw Error('wrong receipt file');
  return row;
});
verifyReceipts(rows, commit, run, attempt, version, digest);
""", receipts, run["head_sha"], str(run["id"]), str(run["run_attempt"]), run["head_branch"][1:], binary], check=True)
        pages = json.loads(gh("releases?per_page=100", "--paginate", "--slurp"))
        require(pages and all(isinstance(page, list) for page in pages)
                and all(r["tag_name"] != PIN["tag"] for page in pages for r in page), "existing release or draft")
        root.rename("dist")
    print(f"Verified {run['id']} attempt 1: 11 artifacts, four archives, SDK and both receipts for {binary}")


if __name__ == "__main__":
    recover()
