"""Release identity and APK admission tests without a JDK or real signing material."""
import base64
import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import android_signing as android


class AndroidSigningTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name) / "Android"
        self.fingerprint = hashlib.sha256(b"certificate").hexdigest()
        self.variables = {}
        self.secrets = {}
        self.writes = []

    def gh(self, kind, action, *args, value=None):
        target = self.variables if kind == "variable" else self.secrets
        self.assertIn("release", args)
        if action == "list":
            return json.dumps([{"name": name, "value": data if kind == "variable" else None}
                               for name, data in target.items()])
        self.assertEqual(action, "set")
        self.writes.append(args[0])
        if kind == "secret":
            self.assertIsInstance(value, bytes)
            self.assertNotIn(value.decode(), args)
        target[args[0]] = value if kind == "secret" else args[-1]

    def configure(self):
        android.configure_android_signing(self.directory, "test/repo", self.gh)

    @patch("android_signing.subprocess.check_output", return_value=b"certificate")
    @patch("android_signing.subprocess.run")
    def test_initial_setup_and_retry_use_same_key(self, generate, export):
        generate.side_effect = lambda *a, **kw: (self.directory / "shioji.p12").write_bytes(b"store")
        self.configure()
        self.assertEqual(self.writes, [android.CERT, android.STORE, android.PASSWORD])
        self.assertEqual(self.variables[android.CERT], self.fingerprint)
        self.assertEqual(self.secrets[android.STORE], base64.b64encode(b"store"))
        initial = self.secrets.copy()
        self.configure()
        generate.assert_called_once()
        self.assertEqual(initial, self.secrets)
        export.return_value = b"another certificate"
        self.writes.clear()
        with self.assertRaises(SystemExit):
            self.configure()
        self.assertFalse(self.writes)

    @patch("android_signing.subprocess.run")
    def test_incomplete_or_remote_only_identity_is_not_replaced(self, generate):
        self.secrets[android.STORE] = b"present"
        with self.assertRaises(SystemExit):
            self.configure()
        self.variables[android.CERT] = self.fingerprint
        with self.assertRaises(SystemExit):
            self.configure()
        self.assertFalse(self.writes)
        generate.assert_not_called()

    def test_build_tools_37_requires_exactly_one_matching_certificate(self):
        signer = f"V3.0 Signer: certificate SHA-256 digest: {self.fingerprint}\n"
        package = "package: name='ai.shioji.mobile' versionCode='10203' versionName='1.2.3'"
        with patch.dict(os.environ, {android.CERT: self.fingerprint}):
            with patch("android_signing.subprocess.check_output", side_effect=[signer, package]):
                self.assertEqual(android.verify_release(Path("test.apk"), "1.2.3"), package)
            for certs in (signer * 2, signer.replace(self.fingerprint, "a" * 64)):
                with patch("android_signing.subprocess.check_output", return_value=certs):
                    with self.assertRaises(SystemExit):
                        android.verify_release(Path("test.apk"), "1.2.3")

    def test_mismatched_version_and_debug_packages_fail(self):
        signer = f"Signer #1 certificate SHA-256 digest: {self.fingerprint}\n"
        package = "package: name='ai.shioji.mobile' versionCode='10203' versionName='1.2.3'"
        for certs, info in [(signer + "CN=Android Debug", package), (signer * 2, package),
                            (signer, package + "\napplication-debuggable"),
                            (signer, package.replace("10203", "10204")),
                            (signer, package.replace("1.2.3", "1.2.4"))]:
            with self.subTest(info=info, certs=certs), patch.dict(os.environ, {android.CERT: self.fingerprint}):
                with patch("android_signing.subprocess.check_output", side_effect=[certs, info]):
                    with self.assertRaises(SystemExit):
                        android.verify_release(Path("test.apk"), "1.2.3")
