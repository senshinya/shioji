"""Exercise worker release selection against a real Go dependency graph and Git history."""
import io
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path

import worker_release
from worker_release import matching_tags


class WorkerReleaseTests(unittest.TestCase):
    def git(self, *args):
        subprocess.run(["git", "-C", str(self.root), *args], check=True, capture_output=True)

    def commit(self, tag=None):
        self.git("add", ".")
        self.git("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture")
        if tag:
            self.git("tag", tag)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.git("init")
        (self.root / "go.mod").write_text("module fixture\n\ngo 1.24\n")
        worker = self.root / "cmd/shioji-worker"
        worker.mkdir(parents=True)
        (worker / "main.go").write_text('package main\nimport "fixture/shared"\nfunc main() { println(shared.Version) }\n')
        (self.root / "shared").mkdir()
        self.shared = self.root / "shared/version.go"
        self.shared.write_text("package shared\nconst Version = 1\n")
        self.commit("v0.7.7")
        self.shared.write_text("package shared\nconst Version = 2\n")
        self.commit("v0.7.8")
        (self.root / "README.md").write_text("App changed")
        self.commit("v0.7.9")

    def test_prefers_original_published_worker_across_app_releases(self):
        (self.root / "shared/version_test.go").write_text("package shared\n")
        self.commit()
        self.assertEqual(matching_tags(self.root, "0.7.10"), ["v0.7.8", "v0.7.9"])

    def test_transitive_worker_change_requires_a_new_build(self):
        self.shared.unlink()
        (self.root / "shared/replacement.go").write_text("package shared\nconst Version = 3\n")
        self.commit()
        self.assertEqual(matching_tags(self.root, "0.7.10"), [])

    def test_mobile_can_reuse_the_desktop_worker_across_app_only_changes(self):
        revision = subprocess.check_output(
            ["git", "-C", str(self.root), "rev-parse", "v0.7.8"], text=True,
        ).strip()
        (self.root / "shared/version_test.go").write_text("package shared\n")
        self.assertTrue(worker_release.worker_inputs_match(self.root, revision))
        self.shared.write_text("package shared\nconst Version = 3\n")
        self.assertFalse(worker_release.worker_inputs_match(self.root, revision))

    def test_extract_runtime_from_archived_tar(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td)
            inner_buf = io.BytesIO()
            with tarfile.open(fileobj=inner_buf, mode="w:") as inner:
                info = tarfile.TarInfo("Contents/MacOS/shioji-worker")
                payload = b"signed-worker"
                info.size = len(payload)
                info.mode = 0o755
                inner.addfile(info, io.BytesIO(payload))
            inner_bytes = inner_buf.getvalue()

            outer_path = base / "release.tar.gz"
            with tarfile.open(outer_path, "w:gz") as outer:
                info = tarfile.TarInfo(worker_release.RUNTIME_ARCHIVE)
                info.size = len(inner_bytes)
                outer.addfile(info, io.BytesIO(inner_bytes))

            dest = base / "Shioji Runtime.app"
            with tarfile.open(outer_path, "r:gz") as bundle:
                worker_release.extract_runtime(bundle, dest)
            self.assertEqual((dest / "Contents/MacOS/shioji-worker").read_bytes(), b"signed-worker")

    def test_extract_runtime_rejects_symlink_in_archive(self):
        with tempfile.TemporaryDirectory() as td:
            base = Path(td)
            inner_buf = io.BytesIO()
            with tarfile.open(fileobj=inner_buf, mode="w:") as inner:
                info = tarfile.TarInfo("Contents/MacOS/evil")
                info.type = tarfile.SYMTYPE
                info.linkname = "/etc/passwd"
                inner.addfile(info)
            inner_bytes = inner_buf.getvalue()

            outer_path = base / "release.tar.gz"
            with tarfile.open(outer_path, "w:gz") as outer:
                info = tarfile.TarInfo(worker_release.RUNTIME_ARCHIVE)
                info.size = len(inner_bytes)
                outer.addfile(info, io.BytesIO(inner_bytes))

            dest = base / "Shioji Runtime.app"
            with tarfile.open(outer_path, "r:gz") as bundle:
                with self.assertRaises(ValueError):
                    worker_release.extract_runtime(bundle, dest)


if __name__ == "__main__":
    unittest.main()
