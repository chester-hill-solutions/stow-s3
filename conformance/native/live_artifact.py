"""Validate the Linux release member and optionally stage it for live checks."""

import argparse
from pathlib import Path

from identity import check, digest, executable, read


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("archive", type=Path)
    parser.add_argument("--stage", type=Path)
    args = parser.parse_args()
    check(args.archive.name == "stow-linux-amd64.tar.gz", "wrong live archive")
    binary = executable(read(args.archive), "linux-amd64")
    if args.stage:
        with args.stage.open("xb") as output:
            output.write(binary)
        args.stage.chmod(0o500)
    print(digest(binary))


if __name__ == "__main__":
    main()
