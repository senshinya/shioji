#!/usr/bin/env python3
"""Inspect the packaged client with the same SDK and NDK as the build."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile


def latest(path):
    return max((p for p in path.iterdir() if re.fullmatch(r'\d+(?:\.\d+)+', p.name)),
               key=lambda p: tuple(map(int, p.name.split('.'))))


def verify(apk):
    sdk = Path(os.environ.get('ANDROID_HOME') or os.environ.get('ANDROID_SDK_ROOT') or Path.home()/'Library/Android/sdk')
    tools = latest(sdk/'build-tools')
    ndk = Path(os.environ.get('ANDROID_NDK_HOME') or latest(sdk/'ndk'))
    readelf = next(ndk.glob('toolchains/llvm/prebuilt/*/bin/llvm-readelf'))
    subprocess.run([tools/'apksigner', 'verify', apk], check=True)
    subprocess.run([tools/'zipalign', '-c', '-P', '16', '4', apk], check=True)
    info = subprocess.check_output([tools/'aapt', 'dump', 'badging', apk], text=True)
    for expected in ["package: name='ai.shioji.mobile'", "sdkVersion:'30'", "targetSdkVersion:'36'"]:
        if expected not in info:
            raise SystemExit(f'Missing Android package property {expected}')
    with zipfile.ZipFile(apk) as z, tempfile.TemporaryDirectory() as tmp:
        names = [n for n in z.namelist() if n.startswith('lib/') and n.endswith('.so')]
        if 'lib/arm64-v8a/libmygoapp.so' not in names:
            raise SystemExit('Missing arm64 Shioji library')
        for name in names:
            if not name.startswith('lib/arm64-v8a/') or z.getinfo(name).compress_type != zipfile.ZIP_STORED:
                raise SystemExit(f'Unexpected ABI or compressed library {name}')
            path = Path(tmp)/Path(name).name
            with z.open(name) as src, path.open('wb') as dst:
                shutil.copyfileobj(src, dst)
            headers = subprocess.check_output([readelf, '-lW', path], text=True)
            alignments = [int(line.split()[-1], 16) for line in headers.splitlines() if line.strip().startswith('LOAD ')]
            if not alignments or min(alignments) < 16384:
                raise SystemExit(f'Invalid LOAD alignment for {name}')
            print(f'PASS {name}  {len(alignments)} LOAD segments  min alignment {min(alignments):#x}')
    print(f'PASS {apk}  signature, SDK 30–36, uncompressed arm64-v8a, 16 KB ZIP offsets')


if __name__ == '__main__':
    verify(Path(sys.argv[1]))
