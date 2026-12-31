"""Negative controls for the additional qualification stage."""

import io
import os
import re
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from types import SimpleNamespace
from threading import get_ident
from unittest.mock import patch

from identity import ROOT
from parity import stage
from qualification import DETAILS, REQUIRED, probes, verify_safety


class QualificationTests(unittest.TestCase):
    def test_retired_selectors_fail_before_running_native_probes(self):
        for name in ("STOW_CONFORMANCE_BACKEND", "STOW_CONFORMANCE_RUNTIME_BACKEND",
                     "STOW_CONFORMANCE_EXTERNAL", "STOW_CONTRACT_BINARY", "STOW_BLOOD_APP"):
            for gate in ("conformance", "restart"):
                with self.subTest(name=name, gate=gate):
                    result = subprocess.run([sys.executable, "-EsB", ROOT / "conformance/native/suite.py", gate],
                                            env={"PATH": os.environ["PATH"], name: "unsupported"},
                                            capture_output=True, text=True, timeout=10)
                    self.assertEqual(result.returncode, 2)
                    self.assertIn(f"unsupported selector: {name}", result.stderr)

    def test_all_safety_selectors_are_wired(self):
        audit = (ROOT / "docs/development/m4-qualification.md").read_text()
        names = re.findall(r"^\| `(Test\w+)`", audit, re.M)
        self.assertEqual(len(names), 15)
        self.assertCountEqual(REQUIRED, names)
        self.assertCountEqual(REQUIRED, probes().keys())
        self.assertTrue(all(callable(fn) for fn in probes().values()))

    def test_requires_individual_starts_completions_and_four_expiries(self):
        lines = [f"{state} {name}" for name in REQUIRED for state in ("RUN", "PASS")]
        self.assertEqual(len(DETAILS), 35)
        lines.extend(DETAILS)
        verify_safety(lines)
        for i, line in enumerate(lines):
            with self.subTest(missing=line), self.assertRaises(ValueError):
                verify_safety(lines[:i] + lines[i + 1:])
        for extra in ("FAIL TestOther", "SKIP TestOther", "WAIVED TestOther",
                      "verified reader http", lines[0], lines[1]):
            with self.subTest(extra=extra), self.assertRaises(ValueError):
                verify_safety([*lines, extra])

    def test_provider_gate_is_unconditional_and_requires_complete_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shim = root / "python3"
            shim.write_text("""#!/bin/sh
[ "$2" = conformance/native/live_provider.py ] || exit 1
echo "$RECEIPT"
exit "$STATUS"
""")
            shim.chmod(0o700)
            proof = "PASS live-provider shell cases: 31"
            for receipt, status in ((proof, 0), ("", 0), (proof, 1), (proof[:-1] + "7", 0), ("SKIP", 0)):
                run = subprocess.run(["make", "-f", str(ROOT / "Makefile"), "-o", "blood-build", "-o", "blood-app",
                                      "-o", "blood-test", "native_checks=true", "test", "test-race"], cwd=root, capture_output=True,
                                     env=dict(PATH=f"{root}:/usr/bin:/bin", RECEIPT=receipt, STATUS=str(status)))
                self.assertEqual(run.returncode == 0, receipt == proof and status == 0, run)
            self.assertIn("\nmake test-live-provider ", (ROOT / "scripts/check-native-ci.sh").read_text())
            for target in ("test", "test-race", "test-blood", "test-conformance", "test-all", "standards"):
                plan = subprocess.check_output(["make", "-n", "-o", "blood-test", "native_checks=true", target], cwd=ROOT, text=True)
                self.assertEqual(plan.count("conformance/native/live_provider.py"), 1, target)

    def test_make_process_overrides_and_exact_proof(self):
        from identity import digest

        with tempfile.TemporaryDirectory(prefix="process proof ") as tmp:
            root = Path(tmp).resolve()
            binary = root / 'dev "$HOME" $(touch injected)'
            binary.write_bytes(b"selected")
            binary.chmod(0o700)
            sha = digest(binary.read_bytes())
            proof = f"Verified parent watches, editor recovery, guarded MCP, readers and server safety: {sha} {binary}"
            shim = root / "python3"
            shim.write_text("""#!/bin/sh
if [ "$2" != conformance/native/lifecycle.py ]; then exec "$PYTHON" "$@"; fi
[ "$3" = --processes ] && [ "$4" = "$SELECTED" ] || exit 22
printf '%s\\n' "$RECEIPT"
exit "$STATUS"
""")
            shim.chmod(0o700)
            uv = root / "uv"
            uv.write_text("""#!/bin/sh
case "$1" in
  venv) for dir do :; done; mkdir "$dir/bin" && ln -s "$PWD/python3" "$dir/bin/python" ;;
  pip) [ "$*" = "pip install --no-config --python $5 --require-hashes --only-binary :all: -r conformance/native/parity-requirements.txt" ] ;;
  *) exit 1 ;;
esac
""")
            uv.chmod(0o700)
            env = dict(PATH=f"{root}:/usr/bin:/bin", PYTHON=sys.executable, SELECTED=str(binary))
            for target in ("test", "test-race"):
                cmd = ["make", "-f", str(ROOT / "Makefile"), "-o", "blood-build", "-o", "blood-app",
                       "-o", "test-live-provider", "-o", "blood-test", "native_checks=true", target]
                for receipt in (proof, proof.replace("safety:", "safety including expiry:")):
                    result = subprocess.run([*cmd, "STOW_TEST_READER_EXPIRY=1"], cwd=root, capture_output=True,
                                            env=dict(env, STOW_BLOOD_APP=str(binary), RECEIPT=receipt, STATUS="0"),
                                            timeout=10)
                    self.assertEqual(result.returncode == 0, receipt != proof, result)
                for source in ("absent", "environment", "command"):
                    args = cmd + ([f"STOW_BLOOD_APP={binary}"] if source == "command" else [])
                    settings = {**env, "STOW_BLOOD_APP": str(binary)} if source == "environment" else env
                    for receipt, status in ((proof, 0), (proof, 23), ("", 0), (proof.replace(sha, "0"*64), 0),
                                            (proof + ".other", 0)):
                        with self.subTest(target=target, source=source, receipt=receipt, status=status):
                            result = subprocess.run(args, cwd=root, capture_output=True, timeout=10,
                                                    env=dict(settings, RECEIPT=receipt, STATUS=str(status)))
                            self.assertEqual(result.returncode == 0, source == "absent" or
                                             (receipt == proof and status == 0), result)
                            self.assertFalse((root / "injected").exists())

    def test_process_gate_requires_every_variant(self):
        import lifecycle
        from qualification import EDITOR_DETAILS, PROCESS_DETAILS, SERVER_DETAILS, EXPIRY, EXPIRY_DETAILS

        binary = Path(__file__)

        def parent(path, workspace):
            print(f"verified parent {'workspace' if workspace else 'memory'} {path}")

        def editor(path):
            print(*EDITOR_DETAILS, f"editor binary {path}", sep="\n")

        self.assertEqual([len(group) for group in SERVER_DETAILS.values()], [4, 2, 3, 2, 2, 1])

        self.assertEqual(len(PROCESS_DETAILS["TestGuardedMCP"]), 4)

        def processes(expiry):
            checks = {name: (lambda _, group=group: print(*group, sep="\n"))
                      for name, group in PROCESS_DETAILS.items()}
            if expiry:
                checks[EXPIRY] = lambda _: print(*EXPIRY_DETAILS, sep="\n")
            return checks

        with (redirect_stdout(io.StringIO()), patch("lifecycle.parent_exit", parent),
              patch("qualification.process_probes", processes), patch.dict(os.environ, STOW_TEST_READER_EXPIRY="0"),
              patch("editor_kill.check", editor)):
            for flag in ("0", "1"):
                with patch.dict(os.environ, STOW_TEST_READER_EXPIRY=flag):
                    lifecycle.check_processes(binary)
                    checks = processes(flag == "1")
                    for name in checks:
                        for wrong in (lambda _: None, lambda _: print("verified reader wrong")):
                            with (patch.dict(checks, {name: wrong}),
                                  patch("qualification.process_probes", return_value=checks),
                                  self.assertRaises(AssertionError)):
                                lifecycle.check_processes(binary)
            guarded = "TestGuardedMCP"
            for line in PROCESS_DETAILS[guarded]:
                with (patch("qualification.process_probes", return_value={
                          **processes(False), guarded: lambda _: print(line, line, sep="\n")}),
                      self.assertRaises(AssertionError)):
                    lifecycle.check_processes(binary)
            for target in ("lifecycle.parent_exit", "editor_kill.check"):
                with patch(target, return_value=None), self.assertRaises(AssertionError):
                    lifecycle.check_processes(binary)
            with (patch("lifecycle.parent_exit", side_effect=lambda path, **_: parent(path, False)),
                  self.assertRaises(AssertionError)):
                lifecycle.check_processes(binary)
            with (patch("editor_kill.check", side_effect=lambda _: editor(Path("wrong"))),
                  self.assertRaises(AssertionError)):
                lifecycle.check_processes(binary)
            self.assertEqual(len(EDITOR_DETAILS), 7)
            for i in range(7):
                for replacement in ([], ["SKIP"], [EDITOR_DETAILS[i]] * 2, ["verified editor SIGKILL: unknown"]):
                    changed = [*EDITOR_DETAILS[:i], *replacement, *EDITOR_DETAILS[i+1:]]
                    with (patch("editor_kill.check", side_effect=lambda b: print(*changed, f"editor binary {b}", sep="\n")),
                          self.assertRaises((AssertionError, ValueError))):
                        lifecycle.check_processes(binary)

    def test_lifecycle_cannot_omit_or_skip_a_case(self):
        import lifecycle

        names = lifecycle.REQUIRED
        self.assertEqual(len(names), 5)
        self.assertCountEqual(names, lifecycle.probes(Path("fixture")))
        lines = [f"{state} {name}" for name in names for state in ("RUN", "PASS")]
        for i, line in enumerate(lines):
            for replacement in ([], ["SKIP " + line.split()[1]], [line, line]):
                with self.subTest(line=line, replacement=replacement), self.assertRaises(ValueError):
                    altered = "\n".join(lines[:i] + replacement + lines[i+1:])
                    with patch("receipts.run_required", side_effect=lambda *_: print(altered)), redirect_stdout(io.StringIO()):
                        lifecycle.check_cases(Path("fixture"))
        for result in ("", "SKIP", "busy OK\n"):
            with patch("lifecycle.subprocess.check_output", return_value=result), self.assertRaises(AssertionError):
                lifecycle.fixture("fixture", "store", "exchange")

    def test_competitor_and_shutdown_variants(self):
        import safety

        binary = Path("candidate")
        with patch("safety.competitors") as compete, patch("safety.stop_upload") as stop:
            safety.competition(binary)
            safety.partial_uploads(binary)
        self.assertCountEqual([c.args[2:] for c in compete.call_args_list],
                              [(False, False), (False, True), (True, False), (True, True)])
        self.assertEqual([c.args[2] for c in stop.call_args_list], ["1", "2"])

    def test_expiry_waits_for_every_transport_and_propagates_failures(self):
        import reader

        binary = Path("candidate")

        parent = get_ident()
        writers = []

        def record(*args, **kwargs):
            writers.append(get_ident())
            print(*args, **kwargs)

        with (patch("reader.check", side_effect=lambda b, p, mode: mode) as check, patch("reader.print", record),
              redirect_stdout(io.StringIO()) as output):
            reader.probe(binary, "integrity")
            reader.expiry(binary)
        self.assertCountEqual([c.args[2] for c in check.call_args_list], ["integrity", "http"] + ["stdio"] * 3)
        self.assertEqual(writers, [parent] * 5)
        self.assertEqual(output.getvalue().splitlines(), [
            "verified reader integrity", "verified reader http", *(["verified reader stdio"] * 3)])

        for wrong in (None, "stdio", "http"):
            with patch("reader.probe", return_value=wrong), self.assertRaises(AssertionError), redirect_stdout(io.StringIO()):
                reader.expiry(binary)

        def fail_http(_, mode):
            if mode == "http":
                raise TimeoutError

        with patch("reader.probe", fail_http), redirect_stdout(io.StringIO()) as output:
            with self.assertRaises(TimeoutError):
                reader.expiry(binary)
            self.assertEqual(output.getvalue(), "")

    def test_archive_identity_and_shipment_receipts_are_mandatory(self):
        from parity import run
        from identity import PINS

        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            archive = root / "stow-linux-amd64.tar.gz"
            archive.write_bytes(b"archive")
            for path in [root, *(root / tag for tag in PINS)]:
                path.mkdir(exist_ok=True)
                (path / "stow-s3").write_bytes(b"original")
                (path / "stow-s3").chmod(0o700)

            def replace_reader(command, env, timeout, **kwargs):
                self.assertEqual(command[0].name, "check-native-archive.sh")
                command[-1].write_bytes(b"changed")

            with (patch("parity.executable", return_value=b"original"),
                  patch("parity.reader", return_value=b"original"),
                  patch("parity.subprocess.check_output", return_value=b"{}"),
                  patch("parity.doctor"), patch("parity.stage", return_value=[]) as invoke,
                  redirect_stdout(io.StringIO())):
                batch = [f"PASS signed batch deletion stow-s3 {backend}"
                         for backend in ("memory", "filesystem", "workspace", "mirror")]
                for lines in ([], batch[:-1], batch + batch[:1], batch[::-1],
                              batch[:-1] + [batch[0]], batch + ["SKIP mirror"],
                              [line.replace("stow-s3", "other") for line in batch]):
                    with self.subTest(lines=lines):
                        invoke.reset_mock()
                        invoke.side_effect = [[], lines]
                        with self.assertRaisesRegex(ValueError, "signed batch receipts"):
                            run("linux-amd64", "1", archive, root, shipment=True)
                        self.assertEqual(invoke.call_count, 2)
                invoke.reset_mock()
                invoke.side_effect = [[], subprocess.CalledProcessError(23, "delete_batch.py")]
                with self.assertRaises(subprocess.CalledProcessError) as failure:
                    run("linux-amd64", "1", archive, root, shipment=True)
                self.assertEqual(failure.exception.returncode, 23)
                self.assertEqual(invoke.call_count, 2)
                invoke.reset_mock()
                invoke.side_effect = [[], batch, []]
                with self.assertRaisesRegex(ValueError, "shipment receipts"):
                    run("linux-amd64", "1", archive, root, shipment=True)
                archive_call, batch_call, empty_call = invoke.call_args_list
                self.assertEqual(batch_call.args, ([sys.executable, "-B", ROOT / "conformance/native/delete_batch.py",
                                                    root / "stow-s3"], archive_call.args[1], 120))
                self.assertEqual(empty_call.args[1], batch_call.args[1])
                self.assertEqual(empty_call.args[0][-2:], [ROOT / "conformance/native/empty_put.py", root / "stow-s3"])

                def replace_candidate(command, env, timeout, **kwargs):
                    if command[-2] == ROOT / "conformance/native/delete_batch.py":
                        command[-1].write_bytes(b"changed")
                        return batch

                invoke.reset_mock()
                invoke.side_effect = replace_candidate
                with self.assertRaisesRegex(ValueError, "SHA-256 mismatch"):
                    run("linux-amd64", "1", archive, root, shipment=True)
                self.assertEqual(invoke.call_count, 2)
                (root / "stow-s3").write_bytes(b"original")
                invoke.reset_mock()
                invoke.side_effect = replace_reader
                with self.assertRaisesRegex(ValueError, "SHA-256 mismatch"):
                    run("linux-amd64", "1", archive, root, qualify=True)
            invoke.assert_called_once()
            env = invoke.call_args.args[1]
            self.assertEqual(env["TMPDIR"], env["HOME"])
            self.assertFalse(Path(env["HOME"]).exists())

    def test_failure_after_output_is_fatal(self):
        with redirect_stdout(io.StringIO()) as log, self.assertRaises(subprocess.CalledProcessError) as raised:
            stage([sys.executable, "-c", "print('RUN TestProbe');raise SystemExit(23)"], os.environ, 5)
        self.assertEqual(raised.exception.returncode, 23)
        self.assertEqual(log.getvalue(), "RUN TestProbe\n")

    def test_timeout_reaps_the_stage_group(self):
        with patch("parity.os.killpg", wraps=os.killpg) as kill, redirect_stdout(io.StringIO()):
            with self.assertRaises(subprocess.TimeoutExpired):
                stage([sys.executable, "-c", "import signal;signal.pause()"], os.environ, 0.2)
        kill.assert_called_once()
        with self.assertRaises(ProcessLookupError):
            os.kill(kill.call_args.args[0], 0)

    def test_invalid_qualification_arguments_never_fall_back_to_archive_only(self):
        script = ROOT / "scripts/check-native-parity.sh"
        with tempfile.TemporaryDirectory() as folder:
            env = dict(PATH="/usr/bin:/bin", RUNNER_TEMP=folder, TARGET="linux-amd64", RELEASE_VERSION="1")
            for args in (("--qualify",), ("--qualify", "relative"), ("--skip", "/archive")):
                result = subprocess.run([script, *args], env=env, capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 2, result)
                self.assertIn(b"usage:", result.stderr)
                self.assertEqual(list(Path(folder).iterdir()), [])


class ProbeTests(unittest.TestCase):
    def test_empty_put_keeps_zero_length_and_requires_quota_refusal(self):
        from botocore.exceptions import ClientError
        from multipart import _empty_put, refused

        headers = {"Expect": "100-continue", "Content-Length": "0"}
        _empty_put(request=SimpleNamespace(headers=headers))
        self.assertEqual(headers, {"Content-Length": "0"})
        with self.assertRaises(AssertionError):
            _empty_put(request=SimpleNamespace(headers={"Content-Length": "1"}))

        def response(status, code):
            return ClientError({"Error": {"Code": code},
                                "ResponseMetadata": {"HTTPStatusCode": status}}, "PutObject")

        with refused():
            raise response(507, "InsufficientStorage")
        for error in (None, response(503, "InsufficientStorage"), response(507, "SlowDown")):
            with self.assertRaises(AssertionError), refused():
                if error:
                    raise error

    def test_reader_refusal_requires_matching_error_without_result(self):
        from reader import message, resource

        request = message("stow://fixture")
        valid = {"jsonrpc": "2.0", "id": 1, "error": {"code": -1}}
        resource(valid, request, refuse=True)
        for change in ({"id": 2}, {"error": None}, {"result": {}}, {"jsonrpc": "1.0"}):
            with self.assertRaises(AssertionError):
                resource({**valid, **change}, request, refuse=True)
        with self.assertRaises(AssertionError):
            resource(valid, request)

    def test_expired_probe_does_not_swallow_a_lease_failure(self):
        from reader import leases

        with tempfile.TemporaryDirectory() as registry:
            with self.assertRaises(FileNotFoundError):
                leases(Path(registry), "workspace", "checkpoint", False)
