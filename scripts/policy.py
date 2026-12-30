"""Check tracked policy files. This script never changes repository settings."""
from collections import Counter
import json
from pathlib import Path
import re
import subprocess

REQUIRED = {
    "test (1.26.x)", "test (1.27.x)", "portability (windows-latest)",
    "portability (macos-latest)", "compatibility", "quality", "integration",
}


def check_packages(text, packages):
    names = Counter()
    for line in text.splitlines():
        cells = [cell.strip() for cell in line.strip("|").split("|")]
        if len(cells) == 3 and cells[0] in {"稳定", "预览", "实验"}:
            names.update(re.findall(r"`([a-z0-9_/.-]+)`", cells[1]))
    repeated = sorted(name for name, count in names.items() if count > 1)
    if repeated or packages != set(names):
        raise ValueError(f"stability list mismatch: duplicates {repeated}, "
                         f"missing {sorted(packages - names.keys())}, stale {sorted(names.keys() - packages)}")


def check_template(template):
    if (template["target"] != "branch" or template["enforcement"] != "active"
            or template["conditions"]["ref_name"] != {"include": ["refs/heads/main"], "exclude": []}
            or template["bypass_actors"]):
        raise ValueError("unexpected scope for main ruleset")
    rules = {rule["type"]: rule.get("parameters", {}) for rule in template["rules"]}
    review = rules["pull_request"]
    checks = rules["required_status_checks"]
    if not {"non_fast_forward", "deletion"} <= rules.keys() or not (
        review["required_approving_review_count"] >= 1 and review["require_code_owner_review"]
        and review["dismiss_stale_reviews_on_push"] and review["require_last_push_approval"]
        and review["required_review_thread_resolution"]
    ):
        raise ValueError("incomplete review protection")
    contexts = {entry["context"] for entry in checks["required_status_checks"]}
    if not checks["strict_required_status_checks_policy"] or contexts != REQUIRED:
        raise ValueError(f"unexpected required checks: {sorted(contexts ^ REQUIRED)}")


def main():
    packages = subprocess.check_output([
        "go", "list", "-mod=readonly", "-f", "{{if .GoFiles}}{{.ImportPath}}{{end}}", "./..."
    ], text=True).split()
    public = {path.removeprefix("github.com/norastack/gobase/") for path in packages
              if "internal" not in path.split("/")}
    check_packages(Path("docs/stability.md").read_text(encoding="utf-8"), public)
    check_template(json.loads(Path(".github/rulesets/main.json").read_text()))
    print(f"Checked {len(public)} public packages and the local ruleset template")


if __name__ == "__main__":
    main()
