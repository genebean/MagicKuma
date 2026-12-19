"""Keep current compatibility claims aligned with the executable fixture."""
import re
from pathlib import Path


def version(script, name):
    match = re.search(rf"^{name}=(\d+\.\d+\.\d+)$", Path(script).read_text(), re.M)
    if not match:
        raise SystemExit(f"Missing {name} in {script}")
    return match[1]


kuma = version("ci/live.sh", "kuma_version")
auto = version("ci/live.sh", "autokuma_version")
scanner = version("ci/secrets.sh", "version")
for path in ["README.md", "docs/architecture.md", "docs/testing.md", "AGENTS.md",
             ".github/workflows/ci.yml", "tests/live.cjs"]:
    contents = Path(path).read_text()
    for pin in (kuma, auto):
        if pin not in contents:
            raise SystemExit(f"Update {path} for fixture version {pin}")
if f"Betterleaks v{scanner}" not in Path("docs/testing.md").read_text():
    raise SystemExit("Update the scanner version in docs/testing.md")
