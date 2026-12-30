import json
from pathlib import Path
import unittest

from policy import check_packages, check_template


class PolicyTest(unittest.TestCase):
    def test_package_inventory(self):
        row = "| 预览 | `a` `b/sub` | API |\n"
        check_packages(row, {"a", "b/sub"})
        for text in ["", row + row, row.replace("`a`", "`c`")]:
            with self.assertRaises(ValueError):
                check_packages(text, {"a", "b/sub"})

    def test_review_and_status_gates(self):
        path = Path(__file__).resolve().parents[1] / ".github/rulesets/main.json"
        for key in ("pull_request", "required_status_checks"):
            template = json.loads(path.read_text())
            check_template(template)
            rules = {r["type"]: r.get("parameters") for r in template["rules"]}
            if key == "pull_request":
                rules[key]["required_approving_review_count"] = 0
            else:
                rules[key]["required_status_checks"].pop()
            with self.assertRaises(ValueError):
                check_template(template)
