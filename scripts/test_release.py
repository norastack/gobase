import unittest

from release import CANDIDATE, next_version


class ReleaseTest(unittest.TestCase):
    def test_versions(self):
        for base, commits, want in [
            (None, ["docs: bootstrap"], "v0.1.0"),
            ("v0.1.0", ["feat(log): add API"], "v0.2.0"),
            ("v1.2.3", ["fix(log): bug"], "v1.2.4"),
            ("v1.2.3", ["feat: API", "fix: bug"], "v1.3.0"),
            ("v1.2.3", ["feat: API", "fix: bug\n\nBREAKING CHANGE: wire format"], "v2.0.0"),
            ("v1.2.3", ["feat(log)!: remove API"], "v2.0.0"),
            ("v1.2.3", ["docs: guide"], None),
        ]:
            self.assertEqual(next_version(base, commits), want)

    def test_tag(self):
        for s in ["v1.0.0", "v0.1.0-rc.1","v0.2.0-beta.2"]:
            self.assertIsNotNone(CANDIDATE.fullmatch(s))
        for s in ["v01.2.3","v1.2","v1.0.0-rc.01","latest","v1.0.0+build"]:
            self.assertIsNone(CANDIDATE.fullmatch(s))
