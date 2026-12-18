#!/usr/bin/env python3
"""Audit a tree before public export (MCPshka-style).

Blocks secret-shaped strings and owner identifiers. Prints redacted findings.
Exit 0 only when clean.
"""
from __future__ import annotations
import argparse, json, re
from pathlib import Path

TEXT_EXT = {'.go','.md','.json','.yml','.yaml','.sh','.py','.txt','.toml','.pem','.key','.env','.conf','.service','.caddy','.xml','.sql','.js','.ts','.tsx','.css','.html',''}
SKIP_DIR = {'.git','vendor','node_modules','testdata','.build','out','bin'}
EMAIL = re.compile(r'[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}')
TAILNET = re.compile(r'\b[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.ts\.net\b')
PRIVATE_IP = re.compile(r'\b(?:192\.168|10\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])|100\.(?:6[4-9]|[7-9]\d|1[01]\d|12[0-7]))\.\d{1,3}\.\d{1,3}\b')
HOME_PATH = re.compile(r'(?<![A-Za-z0-9_])/root/|/home/[a-z_][a-z0-9_-]*/')
TOKEN = re.compile(r'\b(?:gh[pousr]_|github_pat_|glpat-|sk-)[A-Za-z0-9_\-]{20,}')
PEM = re.compile(r'-----BEGIN [A-Z ]*PRIVATE KEY-----')
ASSIGNED = re.compile(r'(?i)\b(token|password|passwd|secret|apikey|api_key|private_key)\s*[:=]\s*["\']?([^\s"\']{12,})')
TG = re.compile(r'tg://[A-Za-z0-9_?=&%.\-]+')
MAC = re.compile(r'\b(?:[0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}\b')
ALLOW_EMAIL = ('noreply@','@example.com','@example.org','@users.noreply.github.com')


def load_cfg(path: Path) -> dict:
    if not path.exists():
        return {}
    return json.loads(path.read_text())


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


def is_fixture(rel: str, patterns: list[str]) -> bool:
    from fnmatch import fnmatch
    return any(fnmatch(rel, p) for p in patterns)


def scan_file(path: Path, rel: str, fixture: bool) -> list[dict]:
    try:
        data = path.read_bytes()
    except Exception:
        return []
    if len(data) > 1024*1024 or b'\x00' in data[:8192]:
        return []
    text = data.decode('utf-8', errors='ignore')
    out = []
    self_audit = rel == "scripts/public_audit.py"
    for n, line in enumerate(text.splitlines(), 1):
        kinds = []
        if PEM.search(line):
            kinds.append('secret_pem')
        if TOKEN.search(line):
            kinds.append('secret_token')
        for m in ASSIGNED.finditer(line):
            v = m.group(2)
            if v.startswith('${') or v.lower() in {'example','changeme','redacted','<redacted>','your-token','xxx'}:
                continue
            kinds.append('secret_assigned')
        if TAILNET.search(line):
            kinds.append('tailnet')
        if PRIVATE_IP.search(line):
            kinds.append('private_ip')
        if HOME_PATH.search(line):
            kinds.append('home_path')
        for m in EMAIL.findall(line):
            ml = m.lower()
            if ml.startswith(ALLOW_EMAIL) or ml.endswith(ALLOW_EMAIL[1:]) or ml.endswith("@users.noreply.github.com"):
                continue
            kinds.append('email')
        if TG.search(line):
            kinds.append('telegram_link')
        if MAC.search(line) and any(x in rel.lower() for x in ('inventory','access','client','.yaml','.yml','device')):
            kinds.append('mac_identifier')
        if fixture:
            kinds = [k for k in kinds if k not in ('secret_token','secret_assigned','secret_pem')]
        if self_audit and ("re.compile(" in line or "sub('-----BEGIN PRIVATE KEY-----'" in line):
            # pattern definitions/redaction in the auditor itself are not leaks
            kinds = [k for k in kinds if k not in ('home_path','secret_assigned','secret_pem','secret_token','private_ip','tailnet','telegram_link')]
        if kinds:
            excerpt = line.strip()
            excerpt = EMAIL.sub('<email>', excerpt)
            excerpt = TAILNET.sub('<tailnet>', excerpt)
            excerpt = PRIVATE_IP.sub('<ip>', excerpt)
            excerpt = TG.sub('tg://<redacted>', excerpt)
            excerpt = TOKEN.sub('<token>', excerpt)
            excerpt = PEM.sub('-----BEGIN PRIVATE KEY-----', excerpt)
            excerpt = ASSIGNED.sub(lambda m: m.group(0).replace(m.group(2), '<redacted>'), excerpt)
            excerpt = MAC.sub('<mac>', excerpt)
            if len(excerpt) > 180:
                excerpt = excerpt[:180] + '...'
            out.append({'file': rel, 'line': n, 'kinds': sorted(set(kinds)), 'excerpt': excerpt})
    return out


FORBIDDEN_NAMES = {"access.yaml","inventory.yaml","id_rsa","id_ed25519",".env"}
FORBIDDEN_GLOBS = ["secrets/*","certs/*","clients.d/*","*.pem","*.key","*.secret","*.p12"]


def is_forbidden(rel: str) -> bool:
    from fnmatch import fnmatch
    base = Path(rel).name
    if base in FORBIDDEN_NAMES:
        return True
    return any(fnmatch(rel, g) or fnmatch(base, g) for g in FORBIDDEN_GLOBS)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("root", nargs="?", default=".")
    ap.add_argument("--config", default=".mcpshka/opencore.json")
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--max-findings", type=int, default=200)
    ap.add_argument("--respect-excludes", action="store_true", help="skip paths excluded by config (use only when auditing source against export policy)")
    args = ap.parse_args()
    root = Path(args.root)
    cfg = load_cfg(root / args.config)
    excludes = cfg.get("exclude", [])
    fixtures = cfg.get("fixtures", [])
    findings = []
    counts = {}
    files = 0
    for p in sorted(root.rglob("*")):
        if not p.is_file():
            continue
        rel = p.relative_to(root).as_posix()
        parts = Path(rel).parts
        if any(part in SKIP_DIR for part in parts):
            continue
        if args.respect_excludes and excluded(rel, excludes):
            continue
        if is_forbidden(rel):
            findings.append({"file": rel, "line": 0, "kinds": ["forbidden_path"], "excerpt": "forbidden file present in public tree"})
            counts["forbidden_path"] = counts.get("forbidden_path", 0) + 1
            continue
        ext = p.suffix
        if ext not in TEXT_EXT and p.name not in {".env","Dockerfile","Makefile"}:
            continue
        files += 1
        fnds = scan_file(p, rel, is_fixture(rel, fixtures))
        for f in fnds:
            for k in f["kinds"]:
                counts[k] = counts.get(k, 0) + 1
            if len(findings) < args.max_findings:
                findings.append(f)
    report = {"ok": len(findings) == 0, "files_scanned": files, "counts": counts, "findings": findings}
    if args.json:
        print(json.dumps(report, ensure_ascii=False, indent=2))
    else:
        print(f"files_scanned={files} ok={report['ok']} counts={json.dumps(counts, ensure_ascii=False)}")
        for f in findings[:80]:
            print(f"{f['file']}:{f['line']}: {','.join(f['kinds'])}: {f['excerpt']}")
        if len(findings) > 80:
            print(f"... {len(findings)-80} more")
    return 0 if report["ok"] else 2


if __name__ == '__main__':
    raise SystemExit(main())
