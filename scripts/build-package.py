#!/usr/bin/env python3
"""Build self-contained TOS 7 Debian packages with deterministic archive metadata."""
import argparse
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
from tempfile import TemporaryDirectory

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / "build"
ID = "archive-manager"
VERSION = json.loads((ROOT / "package.json").read_text())["version"]
PUBLISHER = "Lu Yifei"
HELP = "https://github.com/LuYifei2011/tos-archive-manager"
TITLE = "Archive Studio"
DESC = "Browse and search archives, extract selected files, create encrypted archives, and monitor folders for snapshots or automatic extraction on TOS."
ARCHES = {"amd64": "x86_64", "arm64": "aarch64"}


def config(arch):
    return dict(id=ID, version=VERSION, user=ID, package=ID, system_id=ID,
                publisher=PUBLISHER, icon=f"/images/icons/{ID}.svg", help=HELP,
                exec=True, type="iframe", path=f"/{ID}/", resize=True, maxmin=True,
                width=1160, height=720, recommend=False, beta=False, low_version="TOS7.0",
                category=["Utilities"], relation=[], platform=ARCHES[arch],
                application_type="deb", allow_open_in_mobile=False)


def languages():
    locales = "zh-cn zh-hk en-us ko-kr ja-jp de-de fr-fr it-it es-es pt-pt cs-cz da-dk nl-nl nb-no sv-se el-gr ro-ro hu-hu tr-tr pl-pl ru-ru uk-ua th-th vi-vn id-id ar-sa he-il".split()
    translations = {
        "zh-cn": ("归档工坊", "在 NAS 上浏览、跨包搜索、批量提取和加密打包。监控目录可保存版本快照，或自动解压新到的压缩包。"),
        "zh-hk": ("歸檔工坊", "在 NAS 上瀏覽、跨檔搜尋、批次解壓縮及建立加密壓縮檔。監察資料夾可保存版本快照，或自動解開新加入的壓縮檔。")
    }
    for locale in locales:
        name, description = translations.get(locale, (TITLE, DESC))
        notes = {
            "zh-cn": "新增来源筛选、排序、连续预览、已选清单、解压重名筛选与批量添加。各操作独立记住保存位置。",
            "zh-hk": "新增來源篩選、排序、連續預覽、已選清單、解壓縮同名篩選與批次加入。各操作分別記住儲存位置。",
        }.get(locale, "Filter by archive, sort entries, browse previews, review selections and conflicts, and add files in batches. Each workflow remembers its own destination.")
        yield "[" + locale + "]"
        for k, v in dict(name=name, auth=PUBLISHER, descript=description, release_note=notes, important="").items():
            yield f"{k} = {json.dumps(v, ensure_ascii=False)}"
        yield ""


def notices(app, env):
    out = app / "licenses"
    out.mkdir()
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], env=env, text=True).strip())
    go_license = goroot / "LICENSE"
    if not go_license.exists() and goroot.name == "libexec":
        go_license = goroot.parent / "LICENSE"
    shutil.copyfile(go_license, out / "Go.txt")

    packages = subprocess.check_output(["go", "list", "-deps", "-f",
        "{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Dir}}|{{.Dir}}{{end}}{{end}}",
        "./server"], env=env, text=True)
    dirs = {}
    for line in packages.splitlines():
        if not line:
            continue
        module, base, directory = line.split("|")
        subdir = Path(directory)
        while subdir not in dirs:
            dirs[subdir] = (module, Path(base))
            if subdir == Path(base):
                break
            subdir = subdir.parent
    for directory, (module, base) in dirs.items():
        dest = out / "go" / module / directory.relative_to(base)
        files = [file for file in directory.iterdir() if file.is_file() and file.name.upper().startswith(
            ("LICENSE", "COPYING", "NOTICE", "PATENTS", "COPYRIGHT", "LICENCE"))]
        if not files and directory == base:
            raise RuntimeError(f"No license found for {module}")
        for file in files:
            dest.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(file, dest / file.name)
    for name in ("tos-app-core", "tos-app-ui-kit", "@lucide/vue", "vue", "@vue/shared", "@vue/reactivity", "@vue/runtime-core", "@vue/runtime-dom"):
        shutil.copyfile(ROOT / "node_modules" / name / "LICENSE", out / (name.replace("/", "-").strip("@") + ".txt"))


def bundle_7zip(app, arch):
    manifest = json.loads((ROOT / "packaging/7zip.json").read_text())
    spec = manifest[arch]
    candidates = [ROOT / ".cache" / spec["archive"], ROOT.parents[1] / "cli/.cache" / spec["sha256"]]
    archive = next((p for p in candidates if p.is_file()), None)
    if not archive:
        url = f"https://github.com/ip7z/7zip/releases/download/{manifest['version']}/{spec['archive']}"
        raise FileNotFoundError(f"Place {url} in {ROOT / '.cache'}")
    payload = archive.read_bytes()
    if hashlib.sha256(payload).hexdigest() != spec["sha256"]:
        raise ValueError("7-Zip release archive digest mismatch")
    with tarfile.open(fileobj=io.BytesIO(payload), mode="r:xz") as tar:
        binary = tar.extractfile("7zzs").read()
        if hashlib.sha256(binary).hexdigest() != spec["binary"]:
            raise ValueError("7zzs digest mismatch")
        (app / "bin/7zzs").write_bytes(binary)
        (app / "licenses/7-Zip.txt").write_bytes(tar.extractfile("License.txt").read())
    shutil.copyfile(ROOT / "packaging/LGPL-2.1.txt", app / "licenses/LGPL-2.1.txt")
    with (app / "build-info.txt").open("a") as info:
        info.write(f"7-Zip {manifest['version']} 7zzs sha256 {spec['binary']}\n")


def tar_bytes(directory, web=False):
    data = io.BytesIO()
    with tarfile.open(fileobj=data, mode="w:bz2" if web else "w", format=tarfile.GNU_FORMAT) as tar:
        for item in sorted(directory.rglob("*")):
            if item.is_symlink():
                raise ValueError("Unexpected symlink: " + str(item))
            relative = str(item.relative_to(directory))
            info = tar.gettarinfo(str(item), relative if web else "./" + relative)
            info.uid = info.gid = info.mtime = 0
            info.uname = info.gname = "root"
            info.mode = 0o755 if item.is_dir() or item.name in (ID, "7zzs", "postinst", "prerm", "postrm") else 0o644
            if item.is_file():
                with item.open("rb") as stream:
                    tar.addfile(info, stream)
            else:
                tar.addfile(info)
    return data.getvalue() if web else gzip.compress(data.getvalue(), mtime=0)


def package(arch, stage):
    tree = stage / "data"
    app = tree / "usr/local" / ID
    for sub in ("bin", "images/icons", "init.d"):
        (app / sub).mkdir(parents=True)
    env = dict(os.environ, GOOS="linux", GOARCH=arch, CGO_ENABLED="0")
    binary = app / "bin" / ID
    subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
                    "-ldflags=-s -w", "-o", str(binary), "./server"], env=env, check=True)
    (app / "build-info.txt").write_text(
        f"{ID} {VERSION} linux/{arch}\nsha256 {hashlib.sha256(binary.read_bytes()).hexdigest()}\n" +
        subprocess.check_output(["go", "version", "-m", str(binary)], text=True).replace(str(binary), ID))
    (app / "config.ini").write_text(json.dumps(config(arch), indent=2) + "\n")
    (app / f"{ID}.lang").write_text("\n".join(languages()))
    (app / "webui.bz2").write_bytes(tar_bytes(ROOT / "web", web=True))
    shutil.copyfile(ROOT / "web" / "icon.svg", app / "images/icons" / (ID + ".svg"))
    for kind in ("socket", "service"):
        shutil.copy(ROOT / "packaging" / f"{ID}.{kind}", app / "init.d")
    for file in ("LICENSE", "THIRD_PARTY_NOTICES.md"):
        shutil.copy(ROOT / file, app)
    notices(app, env)
    bundle_7zip(app, arch)

    control = stage / "control"
    shutil.copytree(ROOT / "packaging/debian", control)
    (control / "conffiles").touch()
    (control / "control").write_text(f"""Package: {ID}
Version: {VERSION}
Section: utils
Priority: optional
Architecture: {arch}
Maintainer: {PUBLISHER} <118034848+LuYifei2011@users.noreply.github.com>
Homepage: {HELP}
Depends: systemd
Description: {DESC}
""")
    output = BUILD / f"{ID}_{VERSION}_{arch}.deb"
    with output.open("wb") as f:
        f.write(b"!<arch>\n")
        for name, data in (("debian-binary", b"2.0\n"), ("control.tar.gz", tar_bytes(control)), ("data.tar.gz", tar_bytes(tree))):
            f.write(f"{name:<16}{0:<12}{0:<6}{0:<6}{'100644':<8}{len(data):<10}`\n".encode())
            f.write(data)
            if len(data) % 2:
                f.write(b"\n")
    return output


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arch", choices=ARCHES, nargs="?")
    args = parser.parse_args()
    os.chdir(ROOT)
    BUILD.mkdir(exist_ok=True)
    subprocess.run(["npm", "run", "build"], check=True)
    paths = []
    for arch in ([args.arch] if args.arch else ARCHES):
        with TemporaryDirectory(dir=BUILD) as stage:
            paths.append(package(arch, Path(stage)))
    subprocess.run(["python3", "scripts/verify-package.py", *paths], check=True)
    if not args.arch:
        (BUILD / "SHA256SUMS").write_text("".join(
            f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n" for p in paths))
