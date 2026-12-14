"""Provision the persistent Android release identity and sign the production APK."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parent.parent
BACKUP = Path.home() / "Library/Application Support/Shioji/Release Signing/Android"
STORE = "SHIOJI_ANDROID_KEYSTORE_BASE64"
PASSWORD = "SHIOJI_ANDROID_KEYSTORE_PASSWORD"
CERT = "SHIOJI_ANDROID_CERT_SHA256"


def configure_android_signing(directory, repo, gh):
    target = ["--repo", repo, "--env", "release"]
    variables = json.loads(gh("variable", "list", *target, "--json", "name,value"))
    names = json.loads(gh("secret", "list", *target, "--json", "name"))
    pinned = next((v["value"] for v in variables if v["name"] == CERT), None)
    if pinned is None and any(s["name"] in (STORE, PASSWORD) for s in names):
        raise SystemExit("Restore the existing Android certificate fingerprint before changing secrets.")

    store, password = directory / "shioji.p12", directory / "password"
    key = ["-keystore", store, "-alias", "shioji", "-storetype", "PKCS12", "-storepass:file", password]
    if pinned is None and not directory.exists():
        directory.mkdir(mode=0o700, parents=True)
        password.write_text(secrets.token_urlsafe(40))
        password.chmod(0o600)
        subprocess.run(["keytool", "-genkeypair", *key, "-keyalg", "RSA", "-keysize", "3072",
                        "-validity", "36500", "-dname", "CN=Shioji Android, O=Shioji", "-noprompt"], check=True)
        store.chmod(0o600)
    if not store.is_file() or not password.is_file():
        raise SystemExit("Restore the original Android keystore and password. No key was replaced.")
    if any(p.stat().st_mode & 0o077 for p in (directory, store, password)):
        raise SystemExit("Restrict the Android signing directory and files to their owner.")
    der = subprocess.check_output(["keytool", "-exportcert", *key])
    fingerprint = hashlib.sha256(der).hexdigest()
    if pinned is not None and pinned != fingerprint:
        raise SystemExit("The local Android certificate does not match GitHub. No secrets were changed.")
    # Publish the fingerprint first so a retry must reuse this exact key.
    if pinned is None:
        gh("variable", "set", CERT, *target, "--body", fingerprint)
    gh("secret", "set", STORE, *target, value=base64.b64encode(store.read_bytes()))
    gh("secret", "set", PASSWORD, *target, value=password.read_bytes().strip())
    print("Android certificate SHA-256:", fingerprint)


def release_name(version):
    return f"Shioji-{version}-android-arm64-v8a.apk"


def verify_release(apk, version, tools=Path()):
    fingerprint = os.environ.get(CERT, "")
    if not re.fullmatch("[0-9a-f]{64}", fingerprint):
        raise SystemExit(f"Missing or invalid {CERT}.")
    certs = subprocess.check_output([tools / "apksigner", "verify", "--print-certs", apk], text=True)
    # Build Tools 37 labels v3 signers by scheme instead of signer number.
    signers = re.findall(r"^(?:Signer #\d+|V3\.0 Signer:) certificate SHA-256 digest: (\S+)$", certs, re.M)
    if signers != [fingerprint] or "CN=Android Debug" in certs:
        raise SystemExit("Unexpected Android signer. Refusing to publish.")
    info = subprocess.check_output([tools / "aapt", "dump", "badging", apk], text=True)
    major, minor, patch = map(int, version.split("."))
    code = max(1, major * 10000 + minor * 100 + patch)
    expected = f"package: name='ai.shioji.mobile' versionCode='{code}' versionName='{version}'"
    if not info.startswith(expected) or "application-debuggable" in info:
        raise SystemExit("Android package, version or debug flag is unsuitable for this release.")
    return info


def sign(local):
    version = (ROOT / "VERSION").read_text().strip()
    config = json.loads((ROOT / "cmd/shioji-mobile/mygo.json").read_text())
    if not re.fullmatch(r"\d+\.\d+\.\d+", version) or config["version"] != version or os.getenv("RELEASE_TAG") != f"v{version}":
        raise SystemExit("Android version, VERSION and RELEASE_TAG must match.")
    source = ROOT / f"build/mobile/android/shioji-{version}.apk"
    output = ROOT / "build/release"
    output.mkdir(parents=True, exist_ok=True)
    encoded = os.environ.pop(STORE, "")
    password = os.environ.pop(PASSWORD, "")
    if not local and not (encoded and password):
        raise SystemExit("Missing Android signing secrets.")
    with tempfile.TemporaryDirectory() as private, tempfile.TemporaryDirectory(dir=output) as staging:
        if local:
            store = BACKUP / "shioji.p12"
            password = (BACKUP / "password").read_text().strip()
        else:
            store = Path(private) / "shioji.p12"
            store.write_bytes(base64.b64decode(encoded, validate=True))
            store.chmod(0o600)
        apk = Path(staging) / release_name(version)
        # MyGo's intermediate APK uses the SDK debug key. Only apksigner gets the release key.
        subprocess.run(["apksigner", "sign", "--ks", store, "--ks-key-alias", "shioji",
                        "--ks-pass", f"env:{PASSWORD}", "--v4-signing-enabled", "false",
                        "--out", apk, source], env={**os.environ, PASSWORD: password}, check=True)
        subprocess.run([sys.executable, ROOT / "scripts/verify-android-apk.py",
                        "--release", version, apk], check=True)
        with apk.open("rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        checksum = apk.with_suffix(".apk.sha256")
        checksum.write_text(f"{digest}  {apk.name}\n")
        apk.replace(output / apk.name)
        checksum.replace(output / checksum.name)
        print("Verified signed APK:", output / apk.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--local", action="store_true", help="Use the local backup instead of Actions secrets")
    sign(parser.parse_args().local)
