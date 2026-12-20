"""Validate the proposed release tag and print its reviewed changelog entry."""
import re
import sys
from pathlib import Path

version = Path("VERSION").read_text().strip()
if not re.fullmatch(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)", version):
    sys.exit("VERSION must contain a numeric major.minor.patch version")

tag = f"v{version}"
if sys.argv[1:] != [tag]:
    sys.exit(f"Expected release tag {tag} to match VERSION")

changelog = Path("CHANGELOG.md").read_text()
heading = f"## {tag}\n"
if changelog.count(heading) != 1:
    sys.exit(f"Expected one changelog entry for {tag}")
notes = changelog.split(heading)[1].split("\n## ")[0].strip()
if not notes:
    sys.exit(f"Missing release notes for {tag}")
print(notes)
