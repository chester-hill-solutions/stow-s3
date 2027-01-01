"""Run the shared linear contract directly against an extracted native binary."""

import argparse
import json
import subprocess
import sys
from pathlib import Path

from native_process import child_env, running
from receipts import probe_pass
from registry import REGISTRY_DIR_VERBS

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "packages/stow-s3-py/tests"))
try:
    import workspace_contract as contract
finally:
    # The SDK also has a test_workspace.py; do not shadow native discovery.
    sys.path.pop(0)


def argv(run, step):
    verb = step["verb"]
    args = contract._resolve_args(run, step)
    if verb == "prepare":
        args["manifest"] = str(contract.write_manifest(run, step))
    if step.get("tamper"):
        args["delta"] = contract._tamper(run, step)
    if step.get("renameInTransit"):
        args["delta"] = contract._rename_in_transit(run, step["renameInTransit"])
    command = ["workspace", verb]
    for name, value in sorted(args.items()):
        command.extend(["--" + name, value])
    if "registry-dir" not in args and verb in REGISTRY_DIR_VERBS:
        registry = contract._registry_dir_for(run, step)
        if registry:
            command.extend(["--registry-dir", registry])
    if step.get("team"):
        command.extend(["--team", run.substitute(step["team"])])
    if step.get("includeAdopted"):
        command.append("--include-adopted")
    return command


def result(run, step, response):
    if response.returncode < 0:
        raise contract.ContractError(f"child killed by signal {-response.returncode}")
    if response.returncode:
        raise RuntimeError(response.stderr)
    if step.get("fail") is not None:
        raise contract.ContractError(f"{step['id']}: expected refusal, command succeeded")
    raw = response.stdout.strip()
    if step.get("alsoWritten"):
        written = json.loads((run.work / step["alsoWritten"]).read_text())
        if not isinstance(written, dict):
            raise contract.ContractError("expected a JSON document")
        if step.get("returns") == "file":
            if raw:
                raise contract.ContractError("file-only result leaked to stdout")
            return written
        if not raw:
            raise contract.ContractError("missing stdout result")
    document = json.loads(raw or "{}")
    if not isinstance(document, dict):
        raise contract.ContractError("expected a JSON object on stdout")
    if step.get("expect", {}).get("registry_dir", {}).get("underWork"):
        registry = Path(document["registry_dir"])
        if (not registry.is_absolute() or not registry.is_dir()
                or run.work.resolve() not in registry.resolve(strict=True).parents):
            raise contract.ContractError("registry escaped the private workspace")
    return document


def invoke(binary, run, step):
    try:
        command = argv(run, step)
        if step["verb"] == "serve":
            with running(binary, command, workspace=True) as ready:
                return ready
        response = subprocess.run(
            [binary, *command], env=child_env(), capture_output=True, text=True, timeout=20
        )
    except Exception as error:
        raise contract.ContractError(f"{step['id']}: {error}") from error
    return result(run, step, response)


def check_workspace(binary):
    scenario = contract.load_contract()
    steps = scenario["steps"]
    if len({step["id"] for step in steps}) != len(steps) or len(steps) < 31:
        raise contract.ContractError("duplicate or missing workspace steps")
    if sum(step.get("fail") is not None for step in steps) < 5:
        raise contract.ContractError("missing required workspace refusals")
    if any(not step.get("expect") and "fail" not in step and step["verb"] != "noop" for step in steps):
        raise contract.ContractError("workspace step declares no expectations")
    calls = []

    def dispatch(run, step):
        calls.append(step["id"])
        return invoke(binary, run, step)

    problems = contract.run_contract(scenario, invoke=dispatch)
    if problems:
        raise contract.ContractError("\n".join(map(str, problems)))
    if not calls or calls != [step["id"] for step in steps if step["verb"] not in ("noop", "read")]:
        raise contract.ContractError("incomplete workspace CLI execution")
    print(f"workspace CLI passed {len(steps)} steps")
    return len(calls)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    binary = parser.parse_args().binary.resolve(strict=True)
    name = "TestWorkspaceContractHoldsInTheCLI"
    print("RUN", name, flush=True)
    probe_pass(name, check_workspace(binary), binary)
