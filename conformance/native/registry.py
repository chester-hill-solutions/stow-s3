"""Check workspace registry-flag coverage in a native stow-s3 archive."""

from __future__ import annotations

import argparse
import re
import subprocess
import sys
from pathlib import Path

from receipts import probe_pass


# Keep in sync with conformance/workspace_contract_registry_test.go.
# prepare and preview intentionally do not accept --registry-dir.
REGISTRY_DIR_VERBS = frozenset(
    {
        "adopt",
        "apply",
        "checkpoint",
        "collect",
        "delta",
        "destroy",
        "diff",
        "export",
        "handoff",
        "import",
        "list",
        "prune",
        "restore",
        "resume",
        "serve",
    }
)

_WORKSPACE_VERBS = re.compile(r"workspace <([a-z|]+)>")
_REGISTRY_FLAG = re.compile(r"(?<![\w-])--registry-dir(?=$|[\s=,])")
_TIMEOUT_SECONDS = 10


class RegistryCheckError(RuntimeError):
    """The binary could not provide valid workspace command help."""


def _run_help(binary: Path, args: tuple[str, ...], description: str) -> tuple[str, int]:
    try:
        result = subprocess.run(
            [str(binary), *args],
            capture_output=True,
            text=True,
            timeout=_TIMEOUT_SECONDS,
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired, UnicodeError) as error:
        raise RegistryCheckError(f"could not read {description}: {error}") from error
    return result.stdout + result.stderr, result.returncode


def _compare_registry_flags(takes: set[str], verbs: list[str]) -> list[str]:
    problems: list[str] = []
    for verb in verbs:
        expected = verb in REGISTRY_DIR_VERBS
        actual = verb in takes
        if expected == actual:
            continue
        if actual:
            problems.append(
                f"workspace {verb} takes --registry-dir but is not in "
                "REGISTRY_DIR_VERBS, so a step running it against a named "
                "registry would use the default registry instead"
            )
        else:
            problems.append(
                f"workspace {verb} is in REGISTRY_DIR_VERBS but does not take "
                "--registry-dir, so the driver hands it a flag it will refuse"
            )
    return problems


def check_registry(binary: Path) -> int:
    """Return the count of verified workspace commands.

    The binary path is always explicit. A malformed or empty help response raises
    RegistryCheckError; per-verb help may exit nonzero for ``-h``.
    """
    binary = Path(binary).resolve()
    usage, status = _run_help(binary, ("workspace", "--help"), "workspace verb help")
    if status != 0:
        raise RegistryCheckError(
            f"workspace verb help exited with status {status}: {usage.strip()!r}"
        )
    if not usage.strip():
        raise RegistryCheckError("workspace verb help was empty")
    matches = list(_WORKSPACE_VERBS.finditer(usage))
    if len(matches) != 1:
        raise RegistryCheckError(
            "workspace help must contain exactly one 'workspace <verb|...>' "
            f"verb list; got {len(matches)} in: {usage.strip()!r}"
        )
    verbs = matches[0].group(1).split("|")
    if any(not verb for verb in verbs) or len(set(verbs)) != len(verbs):
        raise RegistryCheckError(f"workspace help contains invalid or duplicate verbs: {verbs!r}")

    takes: set[str] = set()
    for verb in verbs:
        help_text, code = _run_help(
            binary, ("workspace", verb, "-h"), f"help for workspace {verb}"
        )
        if code not in (0, 1):
            raise RegistryCheckError(f"help for workspace {verb} exited with status {code}")
        if not help_text.strip():
            raise RegistryCheckError(f"help for workspace {verb} was empty")
        if re.search(rf"\bworkspace\s+{re.escape(verb)}\b", help_text) is None:
            raise RegistryCheckError(
                f"help for workspace {verb} did not identify that command: "
                f"{help_text.strip()!r}"
            )
        if _REGISTRY_FLAG.search(help_text):
            takes.add(verb)
    problems = _compare_registry_flags(takes, verbs)
    if problems:
        raise RegistryCheckError("\n".join(problems))
    return len(verbs)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to the native stow-s3 binary")
    args = parser.parse_args(argv)
    name = "TestTheRegistryFlagTableMatchesTheBinary"
    print("RUN", name, flush=True)
    try:
        count = check_registry(args.binary)
    except RegistryCheckError as error:
        print(error, file=sys.stderr)
        return 1
    probe_pass(name, count, args.binary)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
