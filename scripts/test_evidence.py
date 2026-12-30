import unittest

from evidence import inventory


class InventoryTest(unittest.TestCase):
    def setUp(self):
        self.bom = {"bomFormat": "CycloneDX", "metadata": {"component": {"name": "demo"}},
                    "components": [{"name": "dep", "version": "v1"}]}

    def test_license_evidence_does_not_assert_terms(self):
        self.assertEqual(inventory(self.bom, "demo", set()), [("dep", "v1", "REVIEW")])
        self.bom["components"][0]["evidence"] = {"licenses": [
            {"license": {"id": "MIT"}}, {"license": {"id": "Apache-2.0"}}]}
        self.assertEqual(inventory(self.bom, "demo", {("dep", "v1")}),
                         [("dep", "v1", "Apache-2.0; MIT")])

    def test_wrong_module_or_missing_version(self):
        with self.assertRaises(ValueError):
            inventory(self.bom, "another", set())
        with self.assertRaises(ValueError):
            inventory(self.bom, "demo", {("dep", "v2")})
