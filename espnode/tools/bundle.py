"""Assemble a static Pages tree from one IDF build and one Vite build."""
import argparse
import hashlib
import json
from datetime import datetime, timezone
from pathlib import Path
import re
import shutil
import struct


def digest(data):
    return hashlib.sha256(data).hexdigest()


def bundle(build, web, output, commit):
    if not re.fullmatch("[0-9a-f]{40}", commit):
        raise ValueError("Expected full Git SHA")
    desc = json.loads((build / "project_description.json").read_text())
    args = json.loads((build / "flasher_args.json").read_text())
    if (desc["target"] != "esp32s3" or args["extra_esptool_args"]["chip"] != "esp32s3"
            or args["flash_settings"]["flash_size"] != "16MB"):
        raise ValueError("Expected ESP32-S3 with 16 MB flash")
    files = {}
    for address, path in args["flash_files"].items():
        name = {"slopewatch.bin": "app", "bootloader.bin": "bootloader",
                "partition-table.bin": "partition-table"}[Path(path).name]
        files[name] = (int(address, 0), (build / path).read_bytes())
    table_at, table = files["partition-table"]
    app_at, app = files["app"]
    partitions = []
    for pos in range(0, len(table), 32):
        magic, kind, subtype, offset, size = struct.unpack_from("<HBBII", table, pos)
        if magic != 0x50AA:
            break
        partitions.append((kind, subtype, offset, size))
    apps = [p for p in partitions if p[0] == 0]
    if (len(apps) != 1 or apps[0][1:3] != (0, app_at) or len(app) > apps[0][3]
            or not any(p[:2] == (1, 2) and table_at + len(table) <= p[2]
                       and p[2] + p[3] <= app_at for p in partitions)):
        raise ValueError("Need a single factory app and separate NVS")
    start = files["bootloader"][0]
    merged = bytearray()
    for offset, data in sorted(files.values()):
        if offset < start + len(merged) or offset + len(data) > 16 * 1024**2:
            raise ValueError("Overlapping or oversized image")
        merged.extend(b"\xff" * (offset - start - len(merged)))
        merged.extend(data)
    files["factory"] = (start, merged)
    if output.exists() and any(output.iterdir()):
        raise ValueError("Use an empty destination to avoid publishing stale files")
    shutil.copytree(web, output, dirs_exist_ok=True)
    directory = output / "firmware" / commit
    directory.mkdir(parents=True)
    images = {}
    for name, (offset, data) in files.items():
        path = directory / f"{name}.bin"
        path.write_bytes(data)
        images[name] = dict(path=f"{commit}/{path.name}", offset=offset,
                            size=len(data), sha256=digest(data))
    manifest = dict(target="esp32s3", protocol=1, version=desc["project_version"],
                    commit=commit, built=datetime.now(timezone.utc).isoformat(),
                    flash=16 * 1024**2, capacity=apps[0][3], layout=digest(table), images=images)
    (directory.parent / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    (directory / "SHA256SUMS").write_text("".join(
        f"{meta['sha256']}  {name}.bin\n" for name, meta in images.items()))
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("build", type=Path)
    parser.add_argument("web", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("commit")
    bundle(**vars(parser.parse_args()))
