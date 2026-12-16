"""Exercise release publication with a controlled gh executable, no network."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
import shutil
import hashlib

ROOT = Path(__file__).resolve().parent.parent


APK = "Shioji-1.2.3-android-arm64-v8a.apk"
CERT = "a" * 64


def release_files(base, payload=b"archive"):
    for arch in ("amd64", "arm64"):
        (base / f"shioji-worker-linux-{arch}").write_bytes(b"signed worker")
    (base / APK).write_bytes(b"signed apk")
    checksum = hashlib.sha256(b"signed apk").hexdigest()
    (base / (APK + ".sha256")).write_text(f"{checksum}  {APK}\n")
    for tool, output in (
        ("apksigner", f"Signer #1 certificate SHA-256 digest: {CERT}"),
        ("aapt", "package: name='ai.shioji.mobile' versionCode='10203' versionName='1.2.3'"),
    ):
        (base / tool).write_text(f'#!/bin/sh\necho "{output}"\n')
        (base / tool).chmod(0o755)

    digest = hashlib.sha256(payload).hexdigest()
    name = f"Shioji-1.2.3-darwin-arm64-{digest}.tar.gz"
    (base / name).write_bytes(payload)
    (base / "update-darwin-arm64.json").write_text(json.dumps({"version": "1.2.3", "url": f"https://github.com/test/repo/releases/download/v1.2.3/{name}", "size": len(payload), "signature": "test-signature"}))
    engine = payload + b"-chromium"
    alternate = f"Shioji-Chromium-156.0.8078.149-darwin-arm64-{hashlib.sha256(engine).hexdigest()}.tar.gz"
    (base / alternate).write_bytes(engine)
    (base / "update-chromium-darwin-arm64.json").write_text(json.dumps({
        "api": 1, "version": "156.0.8078.149", "signature2": "sig", "size": len(engine),
        "url": f"https://github.com/test/repo/releases/download/v1.2.3/{alternate}"}))
    return name


class AppUpdatePublicationTests(unittest.TestCase):
    def test_manifest_is_last_and_prereleases_do_not_advertise_updates(self):
        for prerelease in (False, True):
            with self.subTest(prerelease=prerelease), tempfile.TemporaryDirectory() as directory:
                base = Path(directory)
                executable = base / "gh"
                executable.write_text("#!/usr/bin/env python3\nimport os,sys,json\nfrom pathlib import Path\np=Path(os.environ['GH_TRACE'])\nwith p.open('a') as f: f.write(json.dumps(sys.argv[1:])+'\\n')\nif sys.argv[1:3]==['release','view']: print(json.dumps({'tagName':'v1.2.3','isDraft':False,'isPrerelease':os.environ['PRE']=='1'}))\n")
                executable.chmod(0o755)
                for name in ("Shioji-1.2.3-macos-arm64.dmg", "Shioji-1.2.3-macos-arm64.dmg.sha256"):
                    (base / name).write_text("artifact")
                archive = release_files(base)
                trace = base / "trace"
                env = {**os.environ, "SHIOJI_ANDROID_CERT_SHA256": CERT, "PATH": str(base)+os.pathsep+os.environ["PATH"], "GH_TRACE": str(trace), "PRE": str(int(prerelease))}
                result = subprocess.run(["python3", str(ROOT / "scripts/publish-app-update.py"), "--repo", "test/repo", "--tag", "v1.2.3", "--directory", str(base)], env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                calls = [json.loads(line) for line in trace.read_text().splitlines()]
                uploads = [call for call in calls if call[:2] == ["release", "upload"]]
                self.assertEqual(len(uploads), 1 if prerelease else 2)
                for arch in ("amd64", "arm64"):
                    self.assertIn(str(base / f"shioji-worker-linux-{arch}"), uploads[0])
                self.assertIn(str(base / APK), uploads[0])
                self.assertIn(str(base / (APK + ".sha256")), uploads[0])
                if prerelease:
                    self.assertNotIn(str(base / archive), uploads[0])
                    self.assertNotIn(str(base / "update-darwin-arm64.json"), uploads[0])
                else:
                    self.assertIn(str(base / archive), uploads[0])
                    self.assertNotIn(str(base / "update-darwin-arm64.json"), uploads[0])
                    self.assertIn(str(base / "update-darwin-arm64.json"), uploads[-1])
                    self.assertIn(str(base / "update-chromium-darwin-arm64.json"), uploads[-1])

    def test_invalid_android_asset_prevents_all_uploads(self):
        for problem in ("missing", "tampered", "wrong signer"):
            with self.subTest(problem=problem), tempfile.TemporaryDirectory() as directory:
                base = Path(directory)
                release_files(base)
                for name in ("Shioji-1.2.3-macos-arm64.dmg", "Shioji-1.2.3-macos-arm64.dmg.sha256"):
                    (base / name).write_text("artifact")
                gh = base / "gh"
                gh.write_text("""#!/bin/sh
if [ "$2" = view ]; then
    echo '{"tagName":"v1.2.3","isDraft":false,"isPrerelease":false}'
else
    touch "$TRACE"
fi
""")
                gh.chmod(0o755)
                env = dict(os.environ, PATH=directory + os.pathsep + os.environ["PATH"],
                           TRACE=str(base / "upload"), SHIOJI_ANDROID_CERT_SHA256=CERT)
                if problem == "missing":
                    (base / APK).unlink()
                elif problem == "tampered":
                    (base / APK).write_bytes(b"changed")
                else:
                    env["SHIOJI_ANDROID_CERT_SHA256"] = "b" * 64
                result = subprocess.run(["python3", str(ROOT / "scripts/publish-app-update.py"),
                                         "--repo", "test/repo", "--tag", "v1.2.3", "--directory", directory],
                                        env=env, capture_output=True, text=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((base / "upload").exists())

    def test_failed_rerun_keeps_old_manifest_archive_valid(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            remote = base / "remote"
            remote.mkdir()
            for name in ("Shioji-1.2.3-macos-arm64.dmg", "Shioji-1.2.3-macos-arm64.dmg.sha256"):
                (base / name).write_text("artifact")
            old = release_files(base, b"original signed archive")
            shutil.copy(base / old, remote / old)
            shutil.copy(base / "update-darwin-arm64.json", remote / "update-darwin-arm64.json")
            before = (remote / "update-darwin-arm64.json").read_bytes()
            new = release_files(base, b"rebuilt signed archive")
            executable = base / "gh"
            executable.write_text("#!/usr/bin/env python3\nimport sys,json,shutil,os\nfrom pathlib import Path\nif sys.argv[1:3]==['release','view']: print(json.dumps({'tagName':'v1.2.3','isDraft':False,'isPrerelease':False}))\nelse:\n for arg in sys.argv[3:]:\n  p=Path(arg)\n  if p.is_file():\n   if p.name=='update-darwin-arm64.json': sys.exit(1)\n   shutil.copy(p,Path(os.environ['REMOTE'])/p.name)\n")
            executable.chmod(0o755)
            env = {**os.environ, "SHIOJI_ANDROID_CERT_SHA256": CERT, "PATH": str(base)+os.pathsep+os.environ["PATH"], "REMOTE": str(remote)}
            result = subprocess.run(["python3", str(ROOT / "scripts/publish-app-update.py"), "--repo", "test/repo", "--tag", "v1.2.3", "--directory", str(base)], env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(before, (remote / "update-darwin-arm64.json").read_bytes())
            self.assertEqual((remote / old).read_bytes(), b"original signed archive")
            self.assertEqual((remote / new).read_bytes(), b"rebuilt signed archive")

    def test_missing_update_keys_rejected_before_build(self):
        env = dict(os.environ, CODE_SIGN_IDENTITY="test-identity", NOTARY_PROFILE="test-profile")
        for name in ("SHIOJI_UPDATE_PUBLIC_KEY", "SHIOJI_UPDATE_PRIVATE_KEY", "RELEASE_TAG"):
            env.pop(name, None)
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            (base / "packaging/assets").mkdir(parents=True)
            shutil.copy(ROOT / "packaging/build-release.sh", base / "packaging/build-release.sh")
            shutil.copy(ROOT / "VERSION", base / "VERSION")
            (base / "packaging/assets/Shioji.icns").write_text("fixture")
            (base / "packaging/build-dev.sh").write_text("echo 'UNEXPECTED BUILD' >&2\nexit 99\n")
            result = subprocess.run(["bash", str(base / "packaging/build-release.sh")], env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("SHIOJI_UPDATE_PUBLIC_KEY", result.stderr)
            self.assertNotIn("UNEXPECTED BUILD", result.stderr)


if __name__ == "__main__":
    unittest.main()
