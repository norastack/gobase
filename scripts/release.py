"""Plan a Go module release from local history. Never modify refs or publish."""
import argparse
import re
import subprocess

NUMBER = r"(0|[1-9][0-9]*)"
STABLE = re.compile(rf"v{NUMBER}\.{NUMBER}\.{NUMBER}")
CANDIDATE = re.compile(STABLE.pattern + r"(?:-(alpha|beta|rc)\.([1-9][0-9]*))?")
FEATURE = re.compile(r"^feat(?:\([^)]+\))?!?:")
BREAK = re.compile(r"^\w+(?:\([^)]+\))?!:|^BREAKING[ -]CHANGE:", re.MULTILINE)


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def next_version(base, commits):
    if base is None:
        return "v0.1.0"
    major, minor, patch = map(int, STABLE.fullmatch(base).groups())
    breaking = any(BREAK.search(msg) for msg in commits)
    if major and breaking:
        return f"v{major+1}.0.0"
    if breaking or any(FEATURE.match(msg) for msg in commits):
        return f"v{major}.{minor+1}.0"
    if any(re.match(r"^fix(?:\([^)]+\))?:", msg) for msg in commits):
        return f"v{major}.{minor}.{patch+1}"
    return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version", nargs="?", help="check an unissued vX.Y.Z[-rc.N]")
    args = parser.parse_args()
    tags = git("tag", "--merged", "HEAD", "--sort=-v:refname").splitlines()
    base = next((tag for tag in tags if STABLE.fullmatch(tag)), None)
    rev = f"{base}..HEAD" if base else "HEAD"
    commits = [s.strip() for s in git("log", "--no-merges", "--format=%B%x00", rev).split("\0") if s.strip()]
    target = next_version(base, commits)
    print(f"Base {base or '(none)'} | suggested {target or '(no release)'} | {git('rev-parse','HEAD')}")
    if args.version:
        tag = args.version
        if not CANDIDATE.fullmatch(tag):
            parser.error("expect vX.Y.Z or vX.Y.Z-{alpha,beta,rc}.N")
        if git("tag", "--list", tag):
            parser.error("tag already exists; choose a new immutable version")
        first_stable = tag.split("-")[0] == "v1.0.0" and base and base.startswith("v0.")
        if tag.split("-")[0] != target and not first_stable:
            parser.error("version disagrees with changes since the last release")
        expected_module = "github.com/norastack/gobase"
        major = int(tag.split(".")[0][1:])
        if major >= 2:
            expected_module += f"/v{major}"
        if git("show","HEAD:go.mod").splitlines()[0] != "module "+expected_module:
            parser.error("major version and module path disagree")
        if git("status","--porcelain"):
            parser.error("release rehearsal requires a clean tree")
        print(f"Candidate {tag} (dry run)")
    print(git("log","--no-merges","--format=- %s (%h)",rev))


if __name__ == "__main__":
    main()
