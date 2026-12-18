#!/usr/bin/env python3
"""Export an audited allowlist from the standalone public Lane tree."""
import argparse
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


POLICY = Path(".mcpshka/opencore.json")


def export(src: Path, dst: Path) -> int:
    if dst.exists() or dst.is_symlink() or dst.is_relative_to(src) or dst.parent.resolve().is_relative_to(src):
        raise ValueError("destination must be new and outside the source tree")

    policy = json.loads((src / POLICY).read_text())
    allowlist = policy.get("export_files")
    if not isinstance(allowlist, list) or not allowlist:
        raise ValueError("a nonempty export_files allowlist is required")
    if POLICY.as_posix() not in allowlist:
        raise ValueError("export must include its audit policy")

    with tempfile.TemporaryDirectory(prefix=".lane-export-", dir=dst.parent) as tmp:
        stage = Path(tmp) / "tree"
        stage.mkdir()
        for entry in allowlist:
            rel = Path(entry)
            if rel.is_absolute() or ".." in rel.parts or ".git" in rel.parts:
                raise ValueError("invalid export path")
            source = src / rel
            if source.resolve() != source or not source.is_file():
                raise ValueError(f"export path must be a regular file without symlinks: {rel}")
            target = stage / rel
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)

        audit = src / "scripts/public_audit.py"
        result = subprocess.run(
            [sys.executable, str(audit), str(stage), "--config", str(POLICY), "--max-findings", "0"],
            check=False,
        )
        if result.returncode:
            return result.returncode
        stage.rename(dst)
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--src", default=".")
    parser.add_argument("--dst", required=True)
    args = parser.parse_args()
    try:
        dst = Path(args.dst)
        return export(Path(args.src).resolve(), dst.parent.resolve() / dst.name)
    except (OSError, ValueError, TypeError) as error:
        print(f"export refused: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
