#!/usr/bin/env python3
"""Generate disposable TOS acceptance data. No network or third-party tools."""
import argparse
import gzip
import hashlib
import io
from pathlib import Path
import struct
import tarfile
import zipfile
import zlib

ROOT = Path(__file__).resolve().parents[1]


def coast():
    # A sunset, a sail and two ridges make rotation, clipping and image
    # corruption visible. Only integer arithmetic is used.
    def pixel(x, y):
        if y < 275:
            if (x-464)**2 + (y-164)**2 < 58**2:
                return 255, 236, 163
            if y > 180 + abs(x-98)*2//5 + abs(x % 46 - 23)//6:
                return 65, 102, 125
            if y > 212 + abs(x-260)//3 or y > 195 + abs(x-729)//3:
                return 148, 130, 142
            return 111 + y//2, 144 + y//5, 189 - y//10
        if y >= 415 - max(0, (x-630)//3) + abs(x-725)//3:
            return 22, 54, 67
        if 337 < y <= 349 and 171+y-337 < x < 241-y+337:
            return 24, 49, 69
        if 280 < y < 335 and 0 < 210-x < (y-280)*2//3:
            return 255, 245, 218
        if 297 < y < 335 and 0 < x-213 < (y-297)*2//3:
            return 232, 148, 84
        if y % 11 < 4 and abs(x-460 + (y//11 % 3)*10) < 30+(y-275)//2:
            return 252, 185, 125
        if y % 19 < 2 and (x+y*3) % 171 < 34:
            return 118, 186, 201
        dy = y-275
        return 91-dy//3, 176-dy//3, 192-dy//4

    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag+data))

    rows = bytearray()
    for y in range(448):
        rows.append(0)
        for x in range(768):
            rows.extend(pixel(x, y))
    header = struct.pack(">IIBBBBB", 768, 448, 8, 2, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header) + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b"")


def zipped(files):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as archive:
        for path, data in files.items():
            info = zipfile.ZipInfo(path, (2026, 1, 1, 0, 0, 0))
            info.create_system = 3
            if path == "多块.bin":
                info.compress_type = zipfile.ZIP_DEFLATED
            info.external_attr = (0o40755 << 16 | 16) if path.endswith("/") else 0o100644 << 16
            archive.writestr(info, data)
    return out.getvalue()


def reports():
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w") as archive:
        for path, text in [("交付/清单.txt", "季度报告 · 预算与支出\n"), ("预算.csv", "项目,预算\n印刷,200\n")]:
            data = text.encode()
            item = tarfile.TarInfo("季度报告/" + path)
            item.size = len(data)
            archive.addfile(item, io.BytesIO(data))
    return gzip.compress(out.getvalue(), mtime=0)


def kit():
    art = zipped({
        "设计素材/交付/清单.txt": "设计素材 · 海岸系列\n",
        "设计素材/交付/规格.json": '{"width":768,"height":448}\n',
        "设计素材/配色/色板.csv": "名称,RGB\n晚霞,#FCB97D\n深海,#163643\n",
        "设计素材/参考/": "",
        "设计素材/海岸.png": coast(),
        "设计素材/说明.md": "# 海岸系列\n\n海面上的一艘帆船。\n\n请参照交付目录中的清单和规格。\n",
    })
    # Both ZIP name fields use Big5 without the UTF-8 flag.
    old_name = "年度資料/名單.txt".encode("big5")
    placeholder = "x" * len(old_name)
    old = zipped({placeholder: "名單核對成功\n"}).replace(placeholder.encode(), old_name)
    bad = zipped({"前页.txt": "此文件也不应发布", "尾页.txt": "damaged-page"})
    return {
        "压缩包/设计素材.zip": art,
        "压缩包/季度报告.tar.gz": reports(),
        "压缩包/旧档.zip": old,
        "压缩包/笔记.rar": (ROOT / "codec/testdata/notes.rar").read_bytes(),
        "异常/正常.zip": zipped({"通过.txt": "正常包提取成功\n"}),
        "异常/损坏.zip": bad.replace(b"damaged-page", b"changed-page"),
        "异常/缺卷.zip.001": art[:100],
        "异常/缺卷.zip.003": art[200:],
        "项目/草稿.txt": "第一版\n".encode(),
        "项目/发票/编号.csv": "序号,金额\n1,256\n".encode(),
        **{"附件/说明.txt." + ext: (ROOT / ("codec/testdata/notes.txt." + ext)).read_bytes()
           for ext in ("gz", "bz2", "xz", "zst")},
        "附件/样本.bin": hashlib.shake_256(b"archive-manager-fixture").digest(1536 * 1024),
        "附件/多块.zip": zipped({"多块.bin": bytes(range(256)) * 20481}),
        "附件/新增.txt": "监控变更样本\n".encode(),
        "输出/": b"",
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--expand-to", type=Path, help="also write files to a new directory")
    args = parser.parse_args()
    files = kit()
    dest = ROOT / "build/acceptance-kit.zip"
    dest.parent.mkdir(exist_ok=True)
    payload = zipped({"归档验收包/" + name: data for name, data in files.items()})
    dest.write_bytes(payload)
    print(hashlib.sha256(payload).hexdigest(), dest)
    if args.expand_to:
        args.expand_to.mkdir(parents=True)
        for path, data in files.items():
            p = args.expand_to / path
            if path.endswith("/"):
                p.mkdir(parents=True)
            else:
                p.parent.mkdir(exist_ok=True, parents=True)
                p.write_bytes(data)
