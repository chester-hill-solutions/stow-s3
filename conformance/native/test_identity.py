import io
import json
import tarfile
import unittest
import zipfile
from pathlib import Path

from identity import EXCEPTION, PINS, VERSION, WORKFLOW, checked, compare, compare_log, executable, paths, read, required, zip_member
from historical import PREVIOUS_VERSION, RC4_VERSION, candidate_version


class IdentityTests(unittest.TestCase):
    def test_candidate_version_is_manifest_driven_and_historical_probes_remain(self):
        self.assertEqual(candidate_version(), "0.5.1")
        self.assertEqual(VERSION, "0.5.0-rc.6")
        self.assertEqual((PREVIOUS_VERSION, RC4_VERSION), ("0.4.4", "0.5.0-rc.4"))
        self.assertIn("0.5.0-rc.4", PINS)

    def test_wrong_digest_and_symlink(self):
        import tempfile
        with self.assertRaises(ValueError):
            checked(b"tampered", "0" * 64, "candidate")
        with tempfile.TemporaryDirectory() as directory:
            link = Path(directory) / "candidate"
            link.symlink_to(WORKFLOW)
            with self.assertRaises(ValueError):
                read(link)

    def test_noncanonical_members(self):
        for bad in ("../stow-s3", "nested/./file", "a//b", "/file", "a\\b"):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                paths([bad])
        with self.assertRaises(ValueError):
            paths(["stow-s3", "stow-s3"])
        stream = io.BytesIO()
        with zipfile.ZipFile(stream, "w") as archive:
            archive.writestr("expected", b"data")
            archive.writestr("other", b"data")
        with self.assertRaises(ValueError):
            zip_member(stream.getvalue(), "expected")

    def test_tar_mode_link_and_architecture(self):
        for mode, kind, message in ((0o644, tarfile.REGTYPE, "executable"),
                                    (0o755, tarfile.SYMTYPE, "link"),
                                    (0o755, tarfile.REGTYPE, "ELF")):
            stream = io.BytesIO()
            with tarfile.open(fileobj=stream, mode="w:gz") as archive:
                for name in ("stow-s3", "LICENSE", "README.md"):
                    info = tarfile.TarInfo(name)
                    info.mode, info.type = mode, kind
                    archive.addfile(info)
            with self.assertRaisesRegex(ValueError, message):
                executable(stream.getvalue(), "linux-arm64")

    def test_every_substitution_and_unexpected_skip_fails(self):
        names = required(WORKFLOW.read_text())
        native = [n for n in names if n.startswith("TestBloodServe") or not n.startswith("TestBlood")]
        migration = sorted(names.difference(native))
        row = dict(executable="/home/runner/work/_temp/stow-s3", sha256="abc",
                   native=native, migration=migration, skipped=[], subtests=184, python=True, npm=True, mcp=True)
        compare(row, "linux-amd64", "abc", names)
        for section in ("native", "migration"):
            for name in row[section]:
                for extra in ([], ["TestOther"], [name, name]):
                    changed = [n for n in row[section] if n != name] + extra
                    with self.subTest(name=name, extra=extra), self.assertRaises(ValueError):
                        compare({**row, section: changed}, "linux-amd64", "abc", names)
        for change in ({"executable": "/tmp/stow-s3"}, {"sha256": "other"}, {"skipped": [EXCEPTION]},
                       {"subtests": 183}, {"mcp": False}):
            with self.assertRaises(ValueError):
                compare({**row, **change}, "linux-amd64", "abc", names)
        mac = {**row, "executable": "/Users/runner/work/_temp/stow-s3", "skipped": [EXCEPTION],
               "migration": [n for n in migration if n != EXCEPTION]}
        compare(mac, "darwin-arm64", "abc", names)
        with self.assertRaises(ValueError):
            compare({**mac, "skipped": []}, "darwin-arm64", "abc", names)

    def test_result_logs_reject_every_missing_failure_and_skip(self):
        names = required(WORKFLOW.read_text())
        native = sorted(n for n in names if n.startswith("TestBloodServe") or not n.startswith("TestBlood"))
        row = dict(job=1, executable="/home/runner/work/_temp/stow-s3", sha256="abc", native=native,
                   migration=sorted(names.difference(native)), skipped=[], subtests=184,
                   python=True, npm=True, mcp=True)
        values = {"binary.path": "/fixture/stow-s3", "binary.version": VERSION,
                  "platform": "linux/amd64 (supported)"}
        report = {"protocolVersion": 1, "binaryVersion": VERSION, "ok": True,
                  "checks": [dict(name=k, detail=v, ok=True, required=True) for k, v in values.items()]}
        lines = [json.dumps(report)]
        for name, count in (("TestTheRegistryFlagTableMatchesTheBinary", 17),
                            ("TestWorkspaceContractHoldsInTheCLI", 26), ("TestSharedCorpus", 55)):
            lines.append("RUN " + name)
            if name == "TestWorkspaceContractHoldsInTheCLI":
                lines.append("workspace CLI passed 31 steps")
            lines.extend([f"PROBE {name} {count} abc", "PASS " + name])
        for name in sorted(names):
            if name.startswith("TestBlood"):
                lines.extend(["RUN " + name, "PASS " + name])

        def validate(output, status=0):
            return compare_log("linux-amd64", row, output, status, values["binary.path"], "abc")

        self.assertEqual(validate(lines)["passed"], sorted(names))
        with self.assertRaises(ValueError):
            validate(lines, 1)
        for index, line in enumerate(lines):
            if not line.startswith(("RUN ", "PROBE ", "PASS ")):
                continue
            changes = [[], [line, line], ["summary: all passed"]]
            changes.extend([state + line.split()[1]] for state in ("FAIL ", "SKIP "))
            if line.startswith("PROBE "):
                changes += [[line.replace(" abc", " wrong")], [line.replace(line.split()[2], "0")]]
            for change in changes:
                with self.subTest(index=index, change=change), self.assertRaises(ValueError):
                    validate(lines[:index] + change + lines[index+1:])
            if not line.startswith("PASS "):
                with self.subTest(late=line), self.assertRaises(ValueError):
                    validate(lines[:index] + lines[index+1:] + [line])
