#!/usr/bin/env python3
"""Validate a finished .deb without installing or executing any package code."""
import codecs
import hashlib
import io
import json
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[1]
ID = "archive-manager"
BASE = "./usr/local/" + ID + "/"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def members(data):
    tar = tarfile.open(fileobj=io.BytesIO(data))
    seen = set()
    for m in tar.getmembers():
        require((m.isfile() or m.isdir()) and m.name not in seen and not m.name.startswith("/")
                and ".." not in Path(m.name).parts and not m.mode & 0o7022,
                f"unsafe or duplicate tar member {m.name}")
        seen.add(m.name)
    return tar


def verify(file):
    name, version, arch = file.stem.split("_")
    require(name == ID and re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version), file.name)
    platform, elf = {"amd64": ("x86_64", 62), "arm64": ("aarch64", 183)}[arch]
    def part(name):
        return subprocess.check_output(["ar", "p", file, name])

    require(part("debian-binary") == b"2.0\n", "not a deb")
    with members(part("control.tar.gz")) as tar:
        c = tar.extractfile("./control").read().decode().splitlines()
        require(f"Package: {ID}" in c and f"Version: {version}" in c and f"Architecture: {arch}" in c, "Deb identity mismatch")
        for script in ["postinst", "prerm", "postrm"]:
            m = tar.getmember("./" + script)
            require(m.mode == 0o755, "unusable " + script)
            content = tar.extractfile(m).read()
            if version == json.loads((ROOT / "package.json").read_text())["version"]:
                require(content == (ROOT / "packaging/debian" / script).read_bytes(), f"Stale hook: {script}")
            subprocess.run(["bash", "-n"], input=content, check=True)
            require(not any(line.lstrip().startswith(b"install ") for line in content.splitlines()),
                    f"{script} must avoid the TOS install wrapper")

    with members(part("data.tar.gz")) as tar:
        def read(rel):
            return tar.extractfile(BASE + rel).read()

        for m in tar.getmembers():
            require(m.name.startswith(BASE) or m.isdir() and (BASE.startswith(m.name + "/")), m.name)
        conf = json.loads(read("config.ini"))
        require(conf["id"] == conf["user"] == ID and conf["platform"] == platform
                and conf["version"] == version and conf["path"] == f"/{ID}/", "TOS identity mismatch")
        if tuple(map(int, version.split("."))) >= (1, 1, 1):
            require(conf.get("beta") is False, f"{version} must be stable")
            require(conf.get("help") == "https://luyifei2011.github.io/tos-archive-manager/", "wrong public help link")
        elif version in ("1.0.0", "1.1.0"):
            require(conf.get("beta") is False, f"{version} must be stable")
            require(conf.get("help") == "https://github.com/LuYifei2011/tos-archive-manager", "wrong help link")
        require(ET.fromstring(read(conf["icon"].lstrip("/"))).tag.endswith("svg"), "icon missing")
        help_text = (ROOT / "docs/index.html").read_text()
        require('id="privacy"' in help_text and 'id="start"' in help_text and "隐私政策" in help_text,
                "Public help must include usage and privacy sections")
        require(b"[zh-cn]" in read(ID + ".lang") and b"[en-us]" in read(ID + ".lang"), "missing translations")
        binary = read("bin/" + ID)
        require(binary[:6] == b"\x7fELF\x02\x01" and int.from_bytes(binary[18:20], "little") == elf, "wrong binary")
        require(hashlib.sha256(binary).hexdigest() in read("build-info.txt").decode(), "binary checksum")
        for file_name in ("LICENSE", "THIRD_PARTY_NOTICES.md", "licenses/Go.txt", "init.d/archive-manager.socket"):
            require(read(file_name), "missing " + file_name)
        if tuple(map(int, version.split("."))) >= (0, 4, 0):
            manifest = json.loads((Path(__file__).resolve().parents[1] / "packaging/7zip.json").read_text())
            seven = read("bin/7zzs")
            require(tar.getmember(BASE + "bin/7zzs").mode == 0o755 and int.from_bytes(seven[18:20], "little") == elf, "7zzs mode or architecture")
            require(hashlib.sha256(seven).hexdigest() == manifest[arch]["binary"] and
                    manifest[arch]["binary"] in read("build-info.txt").decode(), "7zzs checksum")
            require(read("licenses/7-Zip.txt") and read("licenses/LGPL-2.1.txt"), "7-Zip licenses")
        lines = read("init.d/archive-manager.service").decode().splitlines()
        require("User=archive-manager" in lines and "ProtectSystem=strict" in lines and
                "NoNewPrivileges=true" in lines and not any(re.match(r"Exec.*=[+!]", s) for s in lines), "service isolation")
        with members(read("webui.bz2")) as ui:
            privacy = ui.extractfile("privacy.txt").read()
            # TOS serves .txt files as text/plain without a charset.
            if tuple(map(int, version.split("."))) >= (1, 0, 0):
                require(privacy.startswith(codecs.BOM_UTF8), "privacy.txt needs a UTF-8 BOM")
            require(f"版本 {version}，" in privacy.decode("utf-8-sig"), "privacy version mismatch")
            html = ui.extractfile("index.html").read().decode()
            for asset in re.findall(r'(?:href|src)="([^"]+)"', html):
                require(not asset.startswith("/") and ui.getmember(asset.removeprefix("./")).isfile(), "broken asset: " + asset)
    print("OK", file.name, hashlib.sha256(file.read_bytes()).hexdigest())


if __name__ == "__main__":
    if len(sys.argv) < 2:
        raise SystemExit("Usage: python3 scripts/verify-package.py build/*.deb")
    for arg in sys.argv[1:]:
        verify(Path(arg))
