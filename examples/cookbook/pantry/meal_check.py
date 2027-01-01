"""Exercise Pantry's meal-plan CLI in disposable process-level stores."""

import base64
import hashlib
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

SEED = Path(__file__).resolve().parents[1] / "seed"
OLD = SEED / "weeknight-tomato-pasta.v1.md"
PASTA = SEED / "weeknight-tomato-pasta.md"
COOKIES = SEED / "chocolate-chip-cookies.md"

OLD_LIST = (
    "- [ ] 200 g spaghetti\n"
    "- [ ] 2 tablespoons olive oil\n"
    "- [ ] 2 cloves garlic, sliced\n"
    "- [ ] 1 can (400 g) crushed tomatoes\n"
    "- [ ] Salt and pepper\n"
    "- [ ] Parmesan, to serve\n"
)
PASTA_LIST = (
    "- [ ] 200 g spaghetti\n"
    "- [ ] 2 tablespoons extra-virgin olive oil\n"
    "- [ ] 3 cloves garlic, thinly sliced\n"
    "- [ ] 1 small onion, finely chopped\n"
    "- [ ] 1/2 teaspoon chilli flakes\n"
    "- [ ] 1 can (400 g) crushed tomatoes\n"
    "- [ ] 1 teaspoon sugar\n"
    "- [ ] A handful of fresh basil, plus extra to finish\n"
    "- [ ] 40 g Parmesan, finely grated, plus extra to serve\n"
    "- [ ] Sea salt and freshly cracked black pepper\n"
)
COOKIE_LIST = (
    "- [ ] 225 g unsalted butter, softened\n"
    "- [ ] 200 g light brown soft sugar\n"
    "- [ ] 100 g caster sugar\n"
    "- [ ] 2 large eggs, room temperature\n"
    "- [ ] 1 teaspoon vanilla extract\n"
    "- [ ] 300 g plain flour\n"
    "- [ ] 1 teaspoon bicarbonate of soda\n"
    "- [ ] 3/4 teaspoon fine sea salt\n"
    "- [ ] 250 g dark chocolate chips\n"
)


def run(exe, store, *args, ok=True):
    result = subprocess.run([exe, str(store), *map(str, args)], capture_output=True, timeout=15)
    if ok:
        assert result.returncode == 0 and not result.stderr, result
    else:
        assert result.returncode != 0 and not result.stdout, result
    return result.stdout


def main(exe):
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp)
        store = root / "pantry"
        run(exe, store, "init")

        old_copy, pasta_copy, cookie_copy = (root / p.name for p in (OLD, PASTA, COOKIES))
        old_copy.write_bytes(OLD.read_bytes())
        pasta_copy.write_bytes(PASTA.read_bytes())
        cookie_copy.write_bytes(COOKIES.read_bytes())

        def version(receipt):
            prefix, value = receipt.decode().split()
            assert prefix == "committed"
            return value

        cookies = version(run(exe, store, "save", "cookies", cookie_copy, "absent", "meal-cookies"))

        def select(name, pasta, source):
            entries = [("pasta", pasta, source), ("cookies", cookies, cookie_copy)]
            text = run(exe, store, "plan", *[part for row in entries for part in row])
            expected = []
            for key, generation, path in entries:
                data = path.read_bytes()
                digest = base64.b64encode(hashlib.sha256(data).digest()).decode()
                expected.append(dict(key=key, version=generation, size=len(data), sha256=digest))
            assert json.loads(text) == expected
            target = root / name
            target.write_bytes(text)
            return target

        old = version(run(exe, store, "save", "pasta", old_copy, "absent", "meal-old"))
        first = select("first.json", old, old_copy).read_text().strip()
        assert run(exe, store, "ready", first) == b"ready\n"
        assert run(exe, store, "shop-plan", first) == (OLD_LIST + COOKIE_LIST).encode()
        current, guard, _ = run(exe, store, "status", "pasta").decode().split()
        assert current == old and run(exe, store, "show", "pasta", guard) == old_copy.read_bytes()

        # Fail the guarded edit's output, then reopen with the saved request.
        request = root / "request.json"
        request.write_text(json.dumps(["pasta", str(pasta_copy), guard, "meal-edit"]))
        # Open read-only: fd 1 rejects writes, unlike shell redirection to /dev/null.
        with open(os.devnull, "rb") as sink:
            failed = subprocess.run([exe, store, "save", *json.loads(request.read_text())],
                                    stdout=sink, stderr=subprocess.PIPE, timeout=15)
        assert failed.returncode == 1 and not failed.stderr, failed
        edited = version(run(exe, store, "resolve", *json.loads(request.read_text())))
        assert edited != old
        run(exe, store, "save", "pasta", old_copy, guard, "stale-guard", ok=False)
        for command in ("ready", "shop-plan"):
            run(exe, store, command, first, ok=False)

        dinner = select("dinner.json", edited, pasta_copy)
        for path in (old_copy, pasta_copy, cookie_copy):
            path.unlink()
        meal = dinner.read_text().strip()
        assert run(exe, store, "ready", meal) == b"ready\n"
        assert run(exe, store, "shop-plan", meal) == (PASTA_LIST + COOKIE_LIST).encode()
        reverse = json.dumps(json.loads(meal)[::-1], separators=(",", ":"))
        assert run(exe, store, "shop-plan", reverse) == (COOKIE_LIST + PASTA_LIST).encode()
        print("PASS ordered Cookbook dinner, lost guarded edit resolved, stale guards/plans refused,"
              " 19 items without source files", old, edited, cookies)


if __name__ == "__main__":
    if len(sys.argv) != 2 or not __debug__:
        raise SystemExit("Usage: python3 -B meal_check.py /absolute/path/to/pantry")
    main(sys.argv[1])
