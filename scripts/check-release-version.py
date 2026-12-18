import argparse
import json
from pathlib import Path
import re
import sys


def main():
    parser = argparse.ArgumentParser(description="Check current release examples against the web package version")
    parser.add_argument("--version", help="Expected release version, with or without a v prefix")
    arguments = parser.parse_args()
    root = Path(__file__).resolve().parent.parent
    package = json.loads((root / "internal/api/web/package.json").read_text())
    version = (arguments.version or package["version"]).removeprefix("v")
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?", version):
        parser.error("expected a semantic release version")
    failures = []

    def check(label, values, expected):
        if not values or any(value != expected for value in values):
            failures.append(f"{label}: expected {expected}, found {values}")

    check("package.json", [package["version"]], version)
    lock = json.loads((root / "internal/api/web/package-lock.json").read_text())
    check("package-lock.json", [lock["version"], lock["packages"][""]["version"]], version)
    for name, heading in (("README.md", r"\*\*Release target: (v[^*]+)\*\*"),
                          ("README_zh.md", r"\*\*本次发布版本：(v[^*]+)\*\*")):
        content = (root / name).read_text()
        check(f"{name} release heading", re.findall(heading, content), f"v{version}")
        check(f"{name} source builds", re.findall(r"make build VERSION=(v[0-9A-Za-z.+-]+)", content), f"v{version}")
        check(f"{name} image examples", re.findall(r"ghcr\.io/mycatxl/prism:([0-9A-Za-z.+-]+)", content), version)
    compose = (root / "docker-compose.yml.example").read_text()
    check("compose build version", re.findall(r"^\s+VERSION:\s*(\S+)", compose, re.MULTILINE), f"v{version}")
    check("compose image", re.findall(r"^\s+image:\s*ghcr\.io/mycatxl/prism:(\S+)", compose, re.MULTILINE), version)
    if failures:
        print("Release version mismatch:\n" + "\n".join(failures), file=sys.stderr)
        return 1
    print(f"Release version consistency: PASS (v{version})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
