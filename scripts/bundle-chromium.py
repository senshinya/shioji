#!/usr/bin/env python3
"""Build a standalone signed macOS Artideck engine, without a Shioji.app input."""
import hashlib
import pathlib
import plistlib
import shutil
import subprocess
import sys
import tarfile
import tempfile
from urllib.parse import quote

ROOT = pathlib.Path(__file__).resolve().parents[1]
VERSION = "158.0.7+g8900448+chromium-158.0.8127.108"
SHA256 = "45a375d112040bd5b1aa38df1dedb6152b5bc44fd5cf5ee5fca85a3050aa7647"
SDK_DIR = f"cef_binary_{VERSION}_macosarm64_minimal"
NAME = SDK_DIR + ".tar.bz2"
FRAMEWORK = "Chromium Embedded Framework.framework"


def sdk():
    cache = ROOT / "build" / "cef" / SHA256
    cache.mkdir(parents=True, exist_ok=True)
    archive = cache / NAME
    if not archive.exists():
        with tempfile.NamedTemporaryFile(dir=cache) as f:
            subprocess.run(["curl", "--fail", "--location", "--retry", "3", "--proto", "=https",
                            "--output", f.name, "https://cef-builds.spotifycdn.com/" + quote(NAME)], check=True)
            shutil.copyfile(f.name, archive)
    with archive.open("rb") as f:
        if hashlib.file_digest(f, "sha256").hexdigest() != SHA256:
            archive.unlink()
            raise ValueError("CEF archive digest mismatch")
    return archive


def bundle(app, identity):
    contents = app / "Contents"
    frameworks = contents / "Frameworks"
    resources = contents / "Resources"
    if app.name != "Shioji Engine.app":
        raise ValueError("expected a new Shioji Engine.app")
    frameworks.mkdir(parents=True)
    resources.mkdir()
    (contents / "MacOS").mkdir()
    info = dict(CFBundleIdentifier="dev.shioji.chromium", CFBundleName="Shioji Engine",
                CFBundleExecutable="shioji-chromium", CFBundlePackageType="APPL",
                CFBundleShortVersionString=VERSION.split("+")[0], CFBundleVersion=VERSION.split("+")[0],
                LSUIElement=True, NSHighResolutionCapable=True, LSMinimumSystemVersion="13.0")
    (contents / "Info.plist").write_bytes(plistlib.dumps(info))
    sign = ["codesign", "--force", "--sign", identity]
    if identity != "-":
        sign += ["--options", "runtime", "--timestamp"]

    def signed(path, jit=False):
        args = sign.copy()
        if jit:
            args += ["--entitlements", ROOT / "native/chromium/renderer.plist"]
        subprocess.run([*args, path], check=True)

    with tempfile.TemporaryDirectory() as work:
        with tarfile.open(sdk()) as src:
            src.extractall(work, filter="data")
        tree = pathlib.Path(work) / SDK_DIR
        fw = frameworks / FRAMEWORK
        version = fw / "Versions" / "A"
        shutil.copytree(tree / "Release" / FRAMEWORK, version)
        (fw / "Versions" / "Current").symlink_to("A")
        for item in version.iterdir():
            (fw / item.name).symlink_to("Versions/Current/" + item.name)
        for lib in (version / "Libraries").glob("*.dylib"):
            signed(lib)
        signed(fw)
        for name in ["LICENSE.txt", "CREDITS.html"]:
            shutil.copyfile(tree / name, resources / ("CEF-" + name))
        clang = ["xcrun", "clang", "-arch", "arm64", "-mmacosx-version-min=13.0",
                 "-O2", "-fobjc-arc", "-I", tree, "-framework", "Cocoa"]
        engine = ROOT / "native/chromium/engine.m"
        subprocess.run([*clang, engine, "-o", contents / "MacOS/shioji-chromium"], check=True)
        bridge = frameworks / "libShiojiChromium.dylib"
        subprocess.run([*clang, ROOT / "native/chromium/bridge.m", "-framework", "QuartzCore", "-dynamiclib", "-install_name", "@rpath/" + bridge.name, "-o", bridge], check=True)
        signed(bridge)
        helper = pathlib.Path(work) / "helper"
        subprocess.run([*clang, engine, "-DSHIOJI_CEF_HELPER", "-o", helper], check=True)
        for kind in ["", "Alerts", "GPU", "Plugin", "Renderer"]:
            name = "Shioji Helper" + (f" ({kind})" if kind else "")
            child = frameworks / (name + ".app")
            target = child / "Contents"
            (target / "MacOS").mkdir(parents=True)
            (target / "Resources").mkdir()
            shutil.copy2(helper, target / "MacOS" / name)
            info = dict(CFBundleIdentifier="dev.shioji.chromium.helper" + ("." + kind.lower() if kind else ""),
                        CFBundleName=name, CFBundleExecutable=name, CFBundlePackageType="APPL",
                        CFBundleVersion=VERSION.split("+")[0], LSUIElement=True, NSHighResolutionCapable=True)
            (target / "Info.plist").write_bytes(plistlib.dumps(info))
            signed(child, jit=kind == "Renderer")
        (resources / "chromium.version").write_text(VERSION.split("chromium-")[1] + "\n")
    signed(app)
    subprocess.run(["codesign", "--verify", "--deep", "--strict", app], check=True)


if __name__ == "__main__":
    bundle(pathlib.Path(sys.argv[1]).resolve(), sys.argv[2])
