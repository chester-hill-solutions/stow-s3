"""Run the live gate's shell decisions with a private PATH and synthetic inputs only."""

import subprocess
import tempfile
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "live-provider.sh"
AWS = "https://s3.us-east-1.amazonaws.com"
R2 = "https://account.r2.cloudflarestorage.com"
CUSTOM = "https://minio.internal:9000"
CONFIG = dict(STOW_ACCESS_KEY_ID="live-access-key", STOW_SECRET_ACCESS_KEY="live-secret-key",
              STOW_LIVE_BUCKET="stow-live", STOW_LIVE_BUCKET_PREFIX="ci/live")
REQUIRED = dict(STOW_CONFORMANCE_REQUIRE_CONFIGURED="true")
NATIVE = dict(STOW_CONFORMANCE_NATIVE_READBACK="true")
MIXED = "cloudflare-r2-custom"
MISMATCH = "endpoint-does-not-match-profile"
MISSING = "missing-configuration"
DISPOSABLE = "STOW_CONFORMANCE_DISPOSABLE=1 is required"
FAILED = "single-object conformance did not pass"


def check():
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        for tool in ("/bin/bash", "/usr/bin/tr", "/usr/bin/awk"):
            (root / Path(tool).name).symlink_to(tool)
        # Nothing on PATH can run Go. Record every invocation, including its scope.
        go = root / "go"
        go.write_text("""#!/bin/sh
printf '%s\\n' "$@" "$STOW_CONFORMANCE_PROVIDER" "$STOW_CONFORMANCE_UPSTREAM" \\
    "$STOW_CONFORMANCE_DRY_RUN" "$STOW_CONFORMANCE_NATIVE_READBACK" >> "$TRACE"
echo "--- $RESULT: TestUpstreamRunThrough (0.00s)"
exit "$STATUS"
""")
        go.chmod(0o700)
        output, trace = root / "output", root / "trace"
        seen = set()

        def run(command, env, lines="", error="", driver=None, result="", status=0):
            case = command, tuple(sorted(env.items())), result, status
            if case in seen:
                raise AssertionError(f"duplicate case {command}")
            output.write_text("")
            trace.write_text("")
            isolated = dict(env, PATH=directory, TRACE=str(trace), RESULT=result, STATUS=str(status))
            # Local derivation runs without a preceding resolve or any CI output file.
            if command == "resolve" or driver:
                isolated["GITHUB_OUTPUT"] = str(output)
            proc = subprocess.run([SCRIPT, command], cwd=SCRIPT.parent, timeout=10,
                                  capture_output=True, text=True, env=isolated)
            args = ["test", "./conformance", "-run", "^TestUpstreamRunThrough$", "-count=1", "-v"]
            expected = args + [driver, "1", "false", env.get("STOW_CONFORMANCE_NATIVE_READBACK", "false")] if driver else []
            if (proc.returncode != int(bool(error)) or proc.stdout != lines or output.read_text() != lines
                    or trace.read_text().splitlines() != expected or error not in proc.stderr
                    or (not error and proc.stderr) or "executed=" in proc.stderr
                    or CONFIG["STOW_ACCESS_KEY_ID"] in proc.stderr or CONFIG["STOW_SECRET_ACCESS_KEY"] in proc.stderr):
                raise AssertionError(f"{command} case {len(seen)+1}: unexpected status, output or invocation")
            seen.add(case)

        def resolve(profile, endpoint=None, provider=None, reason="configured", error="", **options):
            env = dict(STOW_LIVE_PROFILE=profile, **options)
            if endpoint:
                env.update(CONFIG, STOW_ENDPOINT=endpoint)
            lines = ""
            if provider:
                active = "false" if provider == "none" else "true"
                lines = f"active={active}\nprovider={provider}\nreason={reason}\n"
            run("resolve", env, lines, error)

        resolve("aws-s3", error="requires one explicitly selected provider", **NATIVE)
        resolve("custom", error="must be a boolean", STOW_CONFORMANCE_NATIVE_READBACK="maybe")
        resolve("aws-s3", AWS, "aws-s3")
        resolve(MIXED, R2, "cloudflare-r2")
        resolve("cloudflare-r2", R2, "cloudflare-r2")
        resolve("custom", CUSTOM, "custom")
        resolve("cloudflare-r2", CUSTOM, "none", MISMATCH, "does not match", **REQUIRED)
        resolve(MIXED, CUSTOM, "custom")
        resolve("aws-s3", CUSTOM, "none", MISMATCH)
        resolve(MIXED, AWS, "none", MISMATCH)
        resolve("aws-s3", None, "none", MISSING)
        resolve("aws-s3", None, "none", MISSING, "configuration is required", **REQUIRED)
        resolve("aws-s3", AWS, "none", "profile-not-selected", STOW_CONFORMANCE_REQUESTED_PROVIDER=MIXED)
        resolve("aws-s3", CUSTOM, "none", MISMATCH, "does not match", STOW_CONFORMANCE_REQUESTED_PROVIDER="aws-s3")
        resolve("aws-s3", None, "aws-s3", "dry-run", STOW_CONFORMANCE_DRY_RUN="true")
        resolve("aws-s3", "http://s3.amazonaws.com", error="must use https")
        resolve("azure-blob", error="STOW_LIVE_PROFILE must be")
        resolve("custom", CUSTOM, "custom", STOW_CONFORMANCE_REQUESTED_PROVIDER="custom", **NATIVE)

        r2 = dict(CONFIG, STOW_ENDPOINT=R2)
        derived = dict(r2, STOW_LIVE_PROFILE=MIXED)
        mismatch = dict(r2, STOW_LIVE_PROFILE="aws-s3")
        explicit = dict(mismatch, STOW_CONFORMANCE_PROVIDER="cloudflare-r2")
        run("test", derived, error=DISPOSABLE)
        run("test", mismatch, error="does not match the aws-s3 profile")
        run("test", dict(derived, STOW_ENDPOINT=R2.replace("https:", "http:")), error="must use https")
        run("test", r2, error="STOW_LIVE_PROFILE is too")
        run("test", explicit, error=DISPOSABLE)

        consent = dict(STOW_CONFORMANCE_PROVIDER="custom", STOW_CONFORMANCE_DISPOSABLE="1")
        for result, status in (("SKIP", 0), ("", 0), ("PASS", 1)):
            run("test", consent, error=FAILED, driver="custom", result=result, status=status)
        run("test", dict(derived, STOW_CONFORMANCE_DISPOSABLE="1"), "executed=go-mirror\n",
            driver="cloudflare-r2", result="PASS")
        run("test", dict(explicit, STOW_CONFORMANCE_DISPOSABLE="1", **NATIVE),
            "executed=go-mirror-native-readback\n", driver="cloudflare-r2", result="PASS")
        return len(seen)


if __name__ == "__main__":
    print(f"PASS live-provider shell cases: {check()}")
