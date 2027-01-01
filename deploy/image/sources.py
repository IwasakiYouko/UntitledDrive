# SPDX-License-Identifier: AGPL-3.0-only
"""Collect notices and verified upstream sources in the Alpine build stage only."""
from hashlib import sha512
from pathlib import Path
import re
import subprocess
import tarfile

# APK selects the release and pins the aports revision. Never execute APKBUILD.
# Rebuild curl for SFTP and FFmpeg for the specific external codec used by drive.
components = {
    "musl": "MIT", "libpq": "PostgreSQL", "libsodium": "ISC",
    "libssl3": "Apache-2.0", "libcrypto3": "Apache-2.0",
    "libssh2": "BSD-3-Clause", "pcre2": "BSD-3-Clause", "zlib": "Zlib",
    "nginx": "BSD-2-Clause", "ca-certificates-bundle": "MPL-2.0 AND MIT",
    "curl": "curl", "ffmpeg": "GPL-2.0-or-later AND LGPL-2.1-or-later",
    "x264": "GPL-2.0-or-later",
}
packages = {}
for block in Path("/lib/apk/db/installed").read_text().split("\n\n"):
    fields = dict(line.split(":", 1) for line in block.splitlines() if ":" in line)
    if "P" in fields:
        packages[fields["P"]] = fields

def fetch(url, target):
    subprocess.run(["curl", "--proto", "=https", "-fsSL", "--retry", "3",
                    "--max-time", "180", "-o", str(target), url], check=True)

notices = Path("/notices")
notices.mkdir()
manifest = []
for name, license_id in components.items():
    pkg = packages[name]
    if pkg["L"] != license_id:
        raise SystemExit(f"Review license change for {name}: {pkg['L']}")
    origin, commit = pkg.get("o", name), pkg["c"]
    if not re.fullmatch("[a-f0-9]{40}", commit) or not re.fullmatch("[a-z0-9-]+", origin):
        raise SystemExit(f"Missing package provenance for {name}")
    repo = "community" if name in ("ffmpeg", "x264") else "main"
    recipe = f"https://raw.githubusercontent.com/alpinelinux/aports/{commit}/{repo}/{origin}/APKBUILD"
    folder = notices / origin
    manifest.append(f"{name}\t{pkg['V']}\t{license_id}\t{recipe}\n")
    if folder.exists():  # Both OpenSSL libraries come from the same package build.
        continue
    folder.mkdir()
    fetch(recipe, "/tmp/recipe")
    match = re.search(r"^([a-f0-9]{128})\s+([A-Za-z0-9._+-]+\.tar\.(?:gz|bz2|xz))$",
                      Path("/tmp/recipe").read_text(), re.M)
    if not match:
        raise SystemExit(f"No package source reference for {name}")
    digest, filename = match.groups()
    url = f"https://distfiles.alpinelinux.org/distfiles/v3.25/{filename}"
    archive = Path("/tmp") / filename
    fetch(url, archive)
    if sha512(archive.read_bytes()).hexdigest() != digest:
        raise SystemExit(f"Source digest mismatch for {name}")
    (folder / "SOURCE").write_text(f"{url}\nSHA512 {digest}\n")
    with tarfile.open(archive) as tar:
        for member in tar:
            path = Path(member.name)
            if len(path.parts) == 2 and member.isfile() and re.fullmatch(
                    r"(COPYING|COPYRIGHT|LICEN[CS]E|NOTICE)([._-].*)?", path.name, re.I):
                (folder / path.name).write_bytes(tar.extractfile(member).read())
    if origin in ("ffmpeg", "x264", "curl"):
        # Source trees are isolated from both the app and the output root.
        src = Path("/build") / origin
        src.mkdir(parents=True)
        subprocess.run(["tar", "-xf", archive, "-C", src, "--strip-components=1"], check=True)
    if origin in ("ffmpeg", "x264", "ca-certificates"):
        archive.rename(folder / filename)
    elif origin == "zlib" and len(list(folder.iterdir())) < 2:
        with tarfile.open(archive) as tar:
            notice = next(m for m in tar if m.name.endswith("/zlib.h") and len(Path(m.name).parts) == 2)
            (folder / "zlib.h").write_bytes(tar.extractfile(notice).read())
    elif len(list(folder.iterdir())) < 2:
        raise SystemExit(f"No notice for {origin}")
(notices / "components.tsv").write_text("".join(manifest))
