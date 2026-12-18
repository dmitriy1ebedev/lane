#!/usr/bin/env python3
"""Create a clean public export tree (no git history) using .mcpshka/opencore.json.

This copies only non-excluded, non-forbidden files and runs public_audit.py.
"""
from __future__ import annotations
import argparse, json, os, shutil, subprocess, sys
from pathlib import Path

SKIP_DIR = {'.git', '.build', 'out', 'bin', '__pycache__', '.pytest_cache', '.ruff_cache', '.superpowers'}

def load_cfg(root: Path, config: str) -> dict:
    p = root / config
    return json.loads(p.read_text()) if p.exists() else {}

def excluded(rel: str, patterns: list[str]) -> bool:
    from fnmatch import fnmatch
    parts = rel.split('/')
    for pat in patterns:
        pat = pat.rstrip('/')
        if fnmatch(rel, pat):
            return True
        for i in range(1, len(parts)+1):
            prefix = '/'.join(parts[:i])
            if fnmatch(prefix, pat):
                return True
    return False

def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument('--src', default='.')
    ap.add_argument('--dst', required=True)
    ap.add_argument('--config', default='.mcpshka/opencore.json')
    ap.add_argument('--force', action='store_true')
    args = ap.parse_args()
    src = Path(args.src).resolve()
    dst = Path(args.dst).resolve()
    if dst.exists():
        if not args.force:
            print(f'dst exists: {dst}', file=sys.stderr)
            return 2
        shutil.rmtree(dst)
    cfg = load_cfg(src, args.config)
    excludes = cfg.get('exclude', [])
    copied = 0
    for p in sorted(src.rglob('*')):
        if not p.is_file() and not p.is_symlink():
            continue
        rel = p.relative_to(src).as_posix()
        parts = Path(rel).parts
        if any(part in SKIP_DIR for part in parts):
            continue
        if excluded(rel, excludes):
            continue
        # never export forbidden/sensitive names
        base = p.name
        if base in {'access.yaml','inventory.yaml','.env','id_rsa','id_ed25519'} or p.suffix in {'.pem','.key','.secret','.p12'}:
            continue
        if parts[:1] in (('secrets',),('certs',),('clients.d',),('logs',),('snapshots',),('private',)):
            continue
        if p.is_symlink():
            continue
        target = dst / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(p, target)
        copied += 1
    # minimal publish metadata
    (dst / '.export-source').write_text(f'source={src}\n')
    print(f'copied={copied} dst={dst}')
    audit = src / 'scripts/public_audit.py'
    r = subprocess.run([sys.executable, str(audit), str(dst), '--config', args.config], text=True)
    return r.returncode

if __name__ == '__main__':
    raise SystemExit(main())
