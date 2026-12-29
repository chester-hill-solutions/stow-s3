import json
import os
import tempfile
from pathlib import Path
from unittest.mock import patch

import stow_s3
from stow_s3 import __version__, with_session, prepare_workspace, serve_workspace

wheel_binary = Path(stow_s3.__file__).resolve().parent / "_bin" / "stow-s3"
with patch.dict(os.environ, {"STOW_BIN": str(wheel_binary.with_name("unused-override"))}):
    resolved = stow_s3.resolve_stow_binary_detailed()
    assert resolved.source == stow_s3.BinarySource.PLATFORM_WHEEL
    assert Path(resolved.path).samefile(wheel_binary)
    assert stow_s3.SESSION_GOGC == "50"

with with_session() as session:
    assert session.endpoint.startswith("http://127.0.0.1:")
    assert session.binary_version == __version__
with tempfile.TemporaryDirectory(prefix="stow-consumer-") as directory:
    root = Path(directory)
    (root / "input.txt").write_text("portable")
    manifest = {"version": 1, "root": str(root / "workspace"), "registry_dir": str(root / "registry"),
                "inputs": [{"source": str(root / "input.txt"), "destination": "input.txt"}]}
    (root / "task.json").write_text(json.dumps(manifest))
    prepared = prepare_workspace(str(root / "task.json"))
    with serve_workspace(prepared["workspace_id"], registry_dir=prepared["registry_dir"]):
        pass
    assert (root / "workspace" / "input.txt").read_text() == "portable"
print("Clean Python consumer session and persistent workspace passed")
