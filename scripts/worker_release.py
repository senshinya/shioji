"""Select the original signed worker for an App-only release."""
import argparse
from contextlib import contextmanager
import filecmp
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import tarfile
import tempfile


ROOT = Path(__file__).resolve().parent.parent
WORKER = "Shioji.app/Contents/MacOS/shioji-worker"
RUNTIME_ARCHIVE = "Shioji.app/Contents/Resources/shioji-runtime.tar"
RUNTIME = "Shioji.app/Contents/Resources/Shioji Runtime.app"
BUILD_ENV = {key: value for key, value in os.environ.items() if key != "GOROOT"}
BUILD_ENV.update(CGO_ENABLED="0", GOOS="darwin", GOARCH="arm64")


def output(*args, **kwargs):
    return subprocess.check_output(args, text=True, **kwargs).strip()


def worker_input_paths(root):
    # Include transitive packages (including local module replacements), along
    # with module resolution inputs. Compare directories so deleted sources
    # and removed embed files are covered too.
    local = output(
        "go", "list", "-deps", "-f",
        "{{with .Module}}{{if or .Main .Replace}}{{$.Dir}}{{end}}{{end}}",
        "./cmd/shioji-worker", cwd=root, env=BUILD_ENV,
    )
    paths = {"go.mod", "go.sum"}
    for directory in filter(None, local.splitlines()):
        path = Path(directory).resolve()
        if not path.is_relative_to(root.resolve()):
            return None
        paths.add(str(path.relative_to(root.resolve())))
    paths = [*sorted(paths), ":(glob,exclude)**/*_test.go"]
    if output("git", "ls-files", "--others", "--", *paths, cwd=root):
        return None
    return paths


def worker_inputs_match(root, revision):
    """Only reuse an older signed artifact if its worker inputs are unchanged."""
    ancestor = subprocess.run(["git", "merge-base", "--is-ancestor", revision, "HEAD"], cwd=root)
    if ancestor.returncode == 1:
        return False
    ancestor.check_returncode()
    paths = worker_input_paths(root)
    if paths is None:
        return False
    diff = subprocess.run(["git", "diff", "--quiet", revision, "--", *paths], cwd=root)
    if diff.returncode == 1:
        return False
    diff.check_returncode()
    return True


def matching_tags(root, version):
    """Return releases with the same worker inputs, oldest equivalent first."""
    tags = output("git", "tag", "--merged", "HEAD", "--sort=-version:refname", cwd=root).splitlines()
    current_version = tuple(map(int, version.split(".")))
    previous = [
        tag for tag in tags
        if re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag)
        and tuple(map(int, tag[1:].split("."))) <= current_version
    ]
    if not previous:
        return []
    paths = worker_input_paths(root)
    if paths is None:
        return []

    matching = []
    for tag in previous:
        result = subprocess.run(["git", "diff", "--quiet", tag, "--", *paths], cwd=root)
        if result.returncode == 1:
            break
        result.check_returncode()
        matching.append(tag)
    return matching[::-1]


@contextmanager
def release_archive(repo, tag):
    manifest = json.loads(output(
        "gh", "release", "download", tag, "--repo", repo,
        "--pattern", "update-darwin-arm64.json", "--output", "-",
    ))
    prefix = f"https://github.com/{repo}/releases/download/{tag}/Shioji-{tag[1:]}-darwin-arm64-"
    archive_name = re.fullmatch(re.escape(prefix) + r"([a-f0-9]{64})\.tar\.gz", manifest["url"])
    if manifest["version"] != tag[1:] or archive_name is None:
        raise ValueError(f"Invalid update manifest for {tag}")
    with tempfile.TemporaryDirectory() as directory:
        archive = Path(directory) / "update.tar.gz"
        subprocess.run([
            "gh", "release", "download", tag, "--repo", repo,
            "--pattern", manifest["url"].rsplit("/", 1)[-1], "--output", str(archive),
        ], check=True)
        with archive.open("rb") as incoming:
            if hashlib.file_digest(incoming, "sha256").hexdigest() != archive_name[1]:
                raise ValueError(f"Worker source archive digest mismatch for {tag}")
        with tarfile.open(archive, "r:gz") as bundle:
            yield bundle


def extract_worker(bundle, destination):
    member = bundle.getmember(WORKER)
    if not member.isfile():
        raise ValueError("Desktop worker is not a regular file")
    with bundle.extractfile(member) as incoming, destination.open("wb") as binary:
        shutil.copyfileobj(incoming, binary)
    destination.chmod(0o755)


def verify_release_signature(path, identifier, team, *, deep=False):
    requirement = (
        f'=identifier "{identifier}" and anchor apple generic and '
        'certificate 1[field.1.2.840.113635.100.6.2.6] exists and '
        f'certificate leaf[subject.OU] = "{team}" and '
        'certificate leaf[field.1.2.840.113635.100.6.1.13] exists'
    )
    flags = ["--deep"] if deep else []
    subprocess.run(["codesign", "--verify", "--strict", *flags, "-R", requirement, str(path)], check=True)


def worker_build_info(path):
    build = output("go", "version", "-m", str(path), env=BUILD_ENV).splitlines()
    settings = dict(line.strip().split("\t", 1)[1].split("=", 1)
                    for line in build[1:] if line.strip().startswith("build\t"))
    expected = {"GOOS": "darwin", "GOARCH": "arm64", "CGO_ENABLED": "0", "vcs.modified": "false"}
    if any(settings.get(key) != value for key, value in expected.items()):
        raise ValueError("Published worker is not a clean Apple Silicon build")
    revision = settings.get("vcs.revision", "")
    if not re.fullmatch(r"[a-f0-9]{40}", revision):
        raise ValueError("Published worker did not report a Git revision")
    return build[0].rsplit(": ", 1)[-1], revision


def _extract_tar_members(archive, destination, members):
    try:
        archive.extractall(destination, members, filter="data")
    except TypeError:
        archive.extractall(destination, members)


def extract_runtime(bundle, runtime):
    try:
        archive_member = bundle.getmember(RUNTIME_ARCHIVE)
    except KeyError:
        archive_member = None
    if archive_member is not None:
        if not archive_member.isfile():
            raise ValueError("Desktop runtime archive is not a regular file")
        runtime.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory() as directory:
            archive_path = Path(directory) / "shioji-runtime.tar"
            with bundle.extractfile(archive_member) as incoming, archive_path.open("wb") as out:
                shutil.copyfileobj(incoming, out)
            with tarfile.open(archive_path, "r:") as inner:
                members = []
                for member in inner:
                    parts = PurePosixPath(member.name).parts
                    if ".." in parts or PurePosixPath(member.name).is_absolute() or not (member.isdir() or member.isfile()):
                        raise ValueError("Desktop runtime archive contains an unexpected entry")
                    members.append(member)
                _extract_tar_members(inner, runtime, members)
        return
    members = []
    for member in bundle:
        if member.name == RUNTIME or member.name.startswith(RUNTIME + "/"):
            if ".." in PurePosixPath(member.name).parts or not (member.isdir() or member.isfile()):
                raise ValueError("Desktop runtime contains an unexpected archive entry")
            members.append(member.replace(name=runtime.name + member.name[len(RUNTIME):]))
    if not members:
        raise ValueError("Desktop release archive is missing Shioji Runtime")
    _extract_tar_members(bundle, runtime.parent, members)


def mobile_worker_from_release(repo, version, team, worker, runtime):
    tag = f"v{version}"
    with release_archive(repo, tag) as bundle:
        extract_worker(bundle, worker)
        verify_release_signature(worker, "shioji-worker", team)
        _, revision = worker_build_info(worker)
        if not worker_inputs_match(ROOT, revision):
            raise ValueError("Published desktop worker does not match this checkout's worker sources")
        extract_runtime(bundle, runtime)
    verify_release_signature(runtime, "dev.shioji.runtime", team, deep=True)
    if not filecmp.cmp(worker, runtime / "Contents/MacOS/shioji-worker", shallow=False):
        raise ValueError("Desktop runtime and app contain different workers")
    print(f"Embedding the signed worker and runtime from macOS {tag}")


def reuse_worker(repo, version, team, destination):
    matching = matching_tags(ROOT, version)
    if not matching:
        print("Building a new worker")
        return
    published = json.loads(output(
        "gh", "release", "list", "--repo", repo, "--exclude-drafts",
        "--exclude-pre-releases", "--limit", "100", "--json", "tagName",
    ))
    published = {release["tagName"] for release in published}
    revisions = {output("git", "rev-parse", f"{tag}^{{commit}}", cwd=ROOT) for tag in matching}
    go_version = output("go", "env", "GOVERSION", cwd=ROOT, env=BUILD_ENV)
    for tag in matching:
        if tag not in published:
            continue
        assets = json.loads(output("gh", "release", "view", tag, "--repo", repo, "--json", "assets"))["assets"]
        if not any(asset["name"] == "update-darwin-arm64.json" for asset in assets):
            continue
        with tempfile.TemporaryDirectory() as directory:
            candidate = Path(directory) / "shioji-worker"
            with release_archive(repo, tag) as bundle:
                extract_worker(bundle, candidate)
            verify_release_signature(candidate, "shioji-worker", team)
            candidate_go, revision = worker_build_info(candidate)
            if candidate_go != go_version:
                continue
            if revision not in revisions:
                raise ValueError(f"Published worker metadata does not match {tag}")
            shutil.copyfile(candidate, destination)
            destination.chmod(0o755)
            print(f"Reusing signed worker from {tag}")
            return
    print("Building a new worker")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("repo")
    parser.add_argument("version")
    parser.add_argument("team")
    parser.add_argument("destination", type=Path)
    parser.add_argument("--mobile-runtime", type=Path)
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Z0-9]{10}", args.team):
        parser.error("Invalid Developer ID team")
    if args.mobile_runtime:
        mobile_worker_from_release(args.repo, args.version, args.team, args.destination, args.mobile_runtime)
    else:
        reuse_worker(args.repo, args.version, args.team, args.destination)
