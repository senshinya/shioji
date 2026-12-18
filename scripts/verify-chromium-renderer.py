#!/usr/bin/env python3
"""Exercise a packaged Shioji engine with its real helper signatures and sandbox."""
import http.server
import json
import pathlib
import select
import socket
import subprocess
import sys
import tempfile
import threading
import time


class Page(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.end_headers()
        self.wfile.write(b'<script>document.documentElement.style.background="#00ff00"</script>')

    def log_message(self, *args):
        pass


def renderer_pids(proc):
    children = subprocess.check_output(["ps", "-axo", "pid=,ppid=,comm="], text=True)
    return {int(pid) for pid, parent, exe in (line.split(None, 2) for line in children.splitlines())
            if parent == str(proc.pid) and exe.endswith("/Shioji Helper (Renderer)")}


def check_frame(proc, host, pixels, url):
    host.sendall(b'["prepare"]\n')
    deadline = time.monotonic() + 15
    while not (warm := renderer_pids(proc)):
        if proc.poll() is not None or time.monotonic() >= deadline:
            raise RuntimeError("no standby renderer before first navigation")
        time.sleep(0.1)
    if select.select([host], [], [], 0.5)[0]:
        raise RuntimeError("standby exposed a frame or exited before navigation")
    with host.makefile("rb") as frames:
        host.sendall(b'["theme",false]\n["size",480,320,1]\n')
        start = time.monotonic()
        host.sendall((json.dumps(["load", url]) + "\n").encode())
        while True:
            remaining = start + 15 - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("no JavaScript-painted frame")
            host.settimeout(remaining)
            try:
                line = frames.readline()
            except socket.timeout as exc:
                raise TimeoutError("no JavaScript-painted frame") from exc
            if not line:
                raise RuntimeError("engine exited before painting")
            width, height = json.loads(line)
            pixels.seek(4 * ((height // 2) * width + width // 2))
            color = pixels.read(4)
            host.sendall(b'["frame"]\n')
            if color == b"\x00\xff\x00\xff":
                if not warm.intersection(renderer_pids(proc)):
                    raise RuntimeError("no prewarmed renderer survived navigation")
                print(f"JavaScript frame {width}x{height} in {time.monotonic() - start:.3f}s")
                break


def verify(bundle):
    engine = bundle / "Contents/MacOS/shioji-chromium"
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Page) as server, tempfile.TemporaryDirectory() as root:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        url = f"http://127.0.0.1:{server.server_port}/"
        host, child = socket.socketpair()
        with host, child, tempfile.TemporaryFile() as pixels:
            pixels.truncate(128 << 20)
            proc = subprocess.Popen([engine, root], stdin=child, stdout=pixels)
            child.close()
            try:
                check_frame(proc, host, pixels, url)
            finally:
                host.close()
                server.shutdown()
                try:
                    proc.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


if __name__ == "__main__":
    verify(pathlib.Path(sys.argv[1]).resolve())
