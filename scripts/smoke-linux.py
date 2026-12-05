"""Run inside a throwaway, network-isolated Linux container. See docs/PLATFORM.md."""
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, HTTPServer
from io import BytesIO
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
from tempfile import TemporaryDirectory
import threading
import time
from urllib.parse import parse_qs, urlsplit
from zipfile import ZipFile


class Platform(BaseHTTPRequestHandler):
    archive = BytesIO()
    with ZipFile(archive, "w") as f:
        f.writestr("清单.txt", b"012345")
    root = dict(name="test", path="/Volume3/test", f_type="folder")
    source = dict(name="文件.zip", path="/Volume3/test/文件.zip", f_type="file",
                  size=len(archive.getvalue()))

    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.headers.get("X-Csrf-Token") != "mock":
            self.send_error(403)
            return
        u = urlsplit(self.path)
        query = parse_qs(u.query)
        if u.path.endswith("/fileDownload") and query["paths"] == [self.source["path"]]:
            data = self.archive.getvalue()
        else:
            resources = {
                "/v2/fileManage/homeList": [self.root],
                "/v2/fileManage/list": dict(total=1, data=[self.source]),
                "/v2/fileManage/folderInfoAll": self.root if query.get("path") == [self.root["path"]] else self.source
            }
            data = json.dumps(dict(is_login=True, code=True, data=resources[u.path])).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def smoke(address):
    def request(action, data=None, auth=True):
        conn = HTTPConnection("localhost", timeout=15)
        conn.sock = socket.socket(socket.AF_UNIX)
        conn.sock.settimeout(15)
        conn.sock.connect(address)
        headers = {"Cookie": "TMSESSNAME=demo; X-Csrf-Token=mock", "X-Csrf-Token": "mock"} if auth else {}
        conn.request("POST", "/v2/proxy/archive-manager/api/" + action, json.dumps(data or {}), headers)
        response = conn.getresponse()
        result = json.loads(response.read())
        conn.close()
        assert response.status == (200 if auth else 401), result
        return result

    request("list", auth=False)
    job = request("run", {"action": "inspect", "input": {"sources": [{"path": Platform.source["path"]}]}})
    for _ in range(100):
        if request("status", {"id": job})["done"]:
            result = request("result", {"id": job})
            assert result[0]["entries"] == [dict(path="清单.txt", size=6, dir=False)], result
            print("non-root packaged worker and socket passed")
            return
        time.sleep(0.1)
    raise TimeoutError("packaged worker timed out")


def smoke_encoder(app, folder):
    src = Path(folder, "src")
    src.mkdir()
    (src / "中文.txt").write_bytes("归档工坊".encode())
    for fmt in ("7z", "zip"):
        out = Path(folder, f"encrypted.{fmt}")
        req = dict(Source=str(src), Destination=str(out), Password="example",
                   compression="9", threads=2, verify=True)
        if fmt == "7z":
            req.update(dictionary=4, nonsolid=True)
        result = json.loads(subprocess.check_output(
            [app / "bin/archive-manager", "--archive-codec"], input=json.dumps(req).encode(),
            env={"GOMAXPROCS": "1", "GOMEMLIMIT": "256MiB"}, timeout=30))
        assert not result["Error"] and out.is_file(), result
    print("packaged 7zzs encryption and verification passed")


if __name__ == "__main__":
    if os.geteuid() == 0 or not Path("/.dockerenv").exists():
        raise SystemExit("Requires disposable non-root Docker container")
    app = Path("/usr/local/archive-manager")
    (app / "data").mkdir()
    with TemporaryDirectory() as folder, socket.socket(socket.AF_UNIX) as listener:
        smoke_encoder(app, folder)
        address = folder + "/service.sock"
        listener.bind(address)
        listener.listen()
        pid = os.fork()
        if pid == 0:
            os.dup2(listener.fileno(), 3)
            os.set_inheritable(3, True)
            binary = str(app / "bin/archive-manager")
            os.execve(binary, [binary], {"LISTEN_PID": str(os.getpid()), "LISTEN_FDS": "1"})
        listener.close()
        try:
            service = HTTPServer(("127.0.0.1", 8181), Platform)
            threading.Thread(target=service.serve_forever, daemon=True).start()
            smoke(address)
        finally:
            os.kill(pid, signal.SIGTERM)
            _, status = os.waitpid(pid, 0)
            if status:
                raise RuntimeError(f"Unexpected exit status {status}")
