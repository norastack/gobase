"""Validate the library SBOM and bind it to the source archive and Go toolchain."""

import csv
import hashlib
import json
from pathlib import Path
import subprocess
import sys

from release import git


def go(*args):
    return subprocess.check_output(["go", *args], text=True).strip()


def inventory(bom, module, expected):
    """Keep inferred licenses as evidence. Unknown entries need manual review."""
    if bom.get("bomFormat") != "CycloneDX" or bom["metadata"]["component"]["name"] != module:
        raise ValueError("unexpected SBOM format or project")
    rows = {}
    for component in bom["components"]:
        key = (component["name"], component["version"])
        if key in rows:
            raise ValueError(f"duplicate SBOM component {key}")
        found = set()
        for item in component.get("evidence", {}).get("licenses", []):
            license_info = item.get("license", {})
            name = license_info.get("id") or license_info.get("name") or item.get("expression")
            if name:
                found.add(name)
        rows[key] = "; ".join(sorted(found)) or "REVIEW"
    missing = expected - set(rows)
    if missing:
        raise ValueError(f"SBOM missing compiled dependencies {sorted(missing)}")
    return [(*key, rows[key]) for key in sorted(rows)]


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def main(out):
    module = go("list", "-m")
    commit = git("rev-parse", "HEAD")
    sbom = out / "bom.cdx.json"
    compiled = go("list", "-mod=readonly", "-deps", "-f",
                  "{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}{{end}}{{end}}",
                  "./...")
    expected = {tuple(line.split()) for line in compiled.splitlines() if line.strip()}
    rows = inventory(json.loads(sbom.read_text()), module, expected)
    with (out / "licenses.csv").open("w", newline="", encoding="utf-8") as stream:
        writer = csv.writer(stream)
        writer.writerow(["Module", "Version", "Detected licenses (review required)"])
        writer.writerows(rows)
    (out / "modules.txt").write_text(go("list", "-mod=readonly", "-m", "all") + "\n")
    manifest = {
        "module": module, "commit": commit, "tree": git("rev-parse", "HEAD^{tree}"),
        "toolchain": go("version"), "platform": go("env", "GOOS") + "/" + go("env", "GOARCH"),
        "components": len(rows), "undetected": sum(row[2] == "REVIEW" for row in rows),
    }
    (out / "source.json").write_text(json.dumps(manifest, indent=2) + "\n")
    files = ["source.tar.gz", "bom.cdx.json", "licenses.csv", "modules.txt", "source.json"]
    (out / "SHA256SUMS").write_text("".join(f"{digest(out / name)}  {name}\n" for name in files))
    print(json.dumps(manifest))


if __name__ == "__main__":
    main(Path(sys.argv[1]))
