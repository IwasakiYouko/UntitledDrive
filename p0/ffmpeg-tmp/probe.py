#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""X-13: observe one synthetic MKV -> HLS remux in private Linux directories."""

import argparse
from collections import Counter
import ctypes
import os
from pathlib import Path
import re
import resource
import shutil
import struct
import subprocess
import sys
import tempfile


HERE = Path(__file__).resolve().parent
CREATE, CHANGE, CLOSE, DELETE = 0x100, 0x2, 0x8, 0x200
FROM, TO = 0x40, 0x80
WATCH = CREATE | CHANGE | CLOSE | DELETE | FROM | TO | 0x400 | 0x800
INVALID = 0x4000 | 0x8000 | 0x2000 | 0x40000000 | 0x400 | 0x800
EVENT = struct.Struct("iIII")
LIBC = ctypes.CDLL(None, use_errno=True)
PARTS = ["part-00.ts", "part-01.ts"]
PLAYLIST = "index.m3u8"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def checked(value):
    if value < 0:
        code = ctypes.get_errno()
        raise OSError(code, os.strerror(code))
    return value


def events(fd, watches):
    """The child has exited. Drain all queued events, including vanished files."""
    result = []
    while True:
        try:
            buf = os.read(fd, 65536)
        except BlockingIOError:
            return result
        require(buf, "inotify closed")
        i = 0
        while i < len(buf):
            wd, mask, cookie, size = EVENT.unpack_from(buf, i)
            i += EVENT.size
            require(not (mask & INVALID) and wd in watches and i + size <= len(buf),
                    f"incomplete watch, new directory or queue overflow ({mask:#x})")
            name = os.fsdecode(buf[i:i + size].split(b"\0", 1)[0])
            result.append((watches[wd] / name, mask, cookie))
            i += size


def limit_child():
    for kind, value in [(resource.RLIMIT_CPU, 8), (resource.RLIMIT_FSIZE, 4 << 20),
                        (resource.RLIMIT_CORE, 0)]:
        soft, hard = resource.getrlimit(kind)
        resource.setrlimit(kind, (value if soft == resource.RLIM_INFINITY else min(soft, value), hard))


# Separate thread logs avoid interleaved <unfinished ...> lines. Keep exit
# notices (-q, not -qq) and account for every successful fork/clone.
TRACE_CALLS = (
    "%file,clone,clone3,fork,vfork,write,writev,pwrite64,pwritev,pwritev2,"
    "ftruncate,fallocate,copy_file_range,sendfile,splice,vmsplice,mmap,msync,"
    "io_submit,io_uring_setup,io_uring_enter,memfd_create,fchmod,fchown,"
    "fsetxattr,fremovexattr"
)
READ_ONLY = set("access faccessat faccessat2 stat lstat newfstatat statx statfs "
                "readlink readlinkat getcwd getxattr lgetxattr listxattr llistxattr".split())
WRITES = set("write writev pwrite64 pwritev pwritev2 sendfile splice copy_file_range".split())
# This small workload uses absolute, unescaped filenames only. A relative
# path, ellipsis, deleted fd or unexpected syntax is not placement evidence.
QUOTED = r'"(/[^"\\]*)"'
DIRFD = r'(?:AT_FDCWD|-?\d+)(?:<[^<>]+>)?, '
FD = r'(\d+)<([^<>]+)>'


class Outside(RuntimeError):
    """A decoded mutation exceeds the current phase's allowlist."""

    def __init__(self, path, reason):
        self.path = path
        self.reason = reason
        super().__init__(f"{reason}: {path}")


def expect_sentinel(root, src, recheck):
    """Only the original control path, rejected by the HLS policy, is a hit."""
    relative = src.relative_to(root)
    try:
        recheck()
    except Outside as exc:
        if exc.path != src or exc.reason != "outside phase allowlist":
            raise RuntimeError(f"wrong rejection for {relative}") from None
        return relative
    raise RuntimeError(f"HLS allowlist accepted {relative}")


def allowed_path(name, allowed):
    path = Path(name)
    require(path.is_absolute() and str(path) == name and ".." not in path.parts
            and "\\" not in name, f"unresolved mutation path: {name}")
    if path not in allowed:
        raise Outside(path, "outside phase allowlist")
    require(path.resolve() == path, f"aliased mutation path: {name}")
    return path


def match(pattern, value):
    found = re.fullmatch(pattern, value)
    require(found, f"unrecognized trace field: {value[:200]}")
    return found.groups()


def mutation(call, args, result, allowed):
    """Return one observed operation. Unsupported potential writes fail closed."""
    if call in READ_ONLY:
        return None
    if call == "mmap":
        fields = args.split(", ")
        require(len(fields) == 6 and "MAP_" in fields[3], "ambiguous mmap")
        flags = fields[3].split("|")
        if "MAP_PRIVATE" not in flags and "MAP_ANONYMOUS" not in flags:
            # A library may map a read-only cache. No shared writable
            # mapping is needed by this sample, even for an allowed file.
            require(fields[2] == "PROT_READ" and "MAP_SHARED" in flags
                    and re.fullmatch(r"\d+</[^<>]+>", fields[4]),
                    "cannot audit a potentially writable shared file mapping")
        return None
    if call in {"open", "openat", "creat"}:
        if call == "creat":
            name, = match(QUOTED + r", [0-7]+", args)
        else:
            name, flags = match((DIRFD if call == "openat" else "") + r'"([^"\\]*)"'
                                + r", (O_[A-Z0-9_|]+)(?:, [0-7]+)?", args)
            bits = flags.split("|")
            require("O_TMPFILE" not in bits, "unnamed temporary file")
            if "O_RDONLY" in bits and not set(bits).intersection(
                    {"O_WRONLY", "O_RDWR", "O_CREAT", "O_TRUNC", "O_APPEND"}):
                return None
        path = allowed_path(name, allowed)
        _, actual = match(FD, result)
        require(allowed_path(actual, allowed) == path, "open returned a different path")
        return "open", path
    if call in WRITES or call in {"fallocate", "ftruncate"}:
        # sendfile uses out_fd first. splice and copy_file_range use fd_out third.
        index = 2 if call in {"splice", "copy_file_range"} else 0
        fields = args.split(", ", index + 1)
        require(len(fields) == index + 2, f"missing {call} arguments")
        number, name = match(FD, fields[index])
        if number in {"1", "2"} and re.fullmatch(r"pipe:\[\d+\]", name) and call in WRITES:
            return None  # subprocess captures stdout/stderr. Never exempt a file by fd number.
        path = allowed_path(name, allowed)
        require(result.isdecimal(), f"failed or unresolved {call}")
        if call in WRITES and int(result) > 0:
            return "write", path
        return "other", path
    if call in {"rename", "renameat", "renameat2"}:
        prefix = "" if call == "rename" else DIRFD
        suffix = r", (?:0|RENAME_NOREPLACE)" if call == "renameat2" else ""
        src, dst = match(prefix + QUOTED + ", " + prefix + QUOTED + suffix, args)
        paths = allowed_path(src, allowed), allowed_path(dst, allowed)
        require(result == "0", "failed rename")
        return "move", paths
    if call in {"unlink", "unlinkat", "truncate"}:
        prefix = DIRFD if call == "unlinkat" else ""
        suffix = {"unlink": "", "unlinkat": ", 0", "truncate": r", \d+"}[call]
        name, = match(prefix + QUOTED + suffix, args)
        path = allowed_path(name, allowed)
        require(result == "0", f"failed {call}")
        return ("delete" if call != "truncate" else "other"), path
    raise RuntimeError(f"unsupported traced operation: {call}")


def audit(prefix, executable, allowed, seen):
    """Require a complete process tree and corroborate transient inotify events."""
    logs = list(prefix.parent.glob(prefix.name + ".*"))
    require(logs, "missing trace")
    tids, parents, roots = set(), {}, []
    evidence = Counter()
    for log in logs:
        tid = log.name[len(prefix.name) + 1:]
        require(tid.isdecimal() and tid not in tids and log.is_file()
                and not log.is_symlink(), "invalid trace log")
        tids.add(tid)
        raw = log.read_text(encoding="utf-8")
        require(raw.endswith("+++ exited with 0 +++\n"), f"incomplete trace: {log.name}")
        for index, line in enumerate(raw.splitlines()[:-1]):
            call, args, result = match(r"([a-z0-9_]+)\((.*)\)\s+= (.+)", line)
            if call == "execve":
                require(index == 0 and result == "0" and args.startswith(f'"{executable}", '),
                        "unexpected executable")
                roots.append(tid)
            elif call in {"clone", "clone3", "fork", "vfork"}:
                if result.startswith("-1 "):
                    continue
                require(result.isdecimal() and int(result) > 0 and result not in parents,
                        "ambiguous child PID")
                parents[result] = tid
            else:
                op = mutation(call, args, result, allowed)
                if op:
                    evidence[op] += 1
    require(len(roots) == 1 and set(parents) == tids - set(roots),
            "incomplete trace process tree")
    for tid in tids:
        visited = set()
        while tid in parents:
            require(tid not in visited, "disconnected trace process tree")
            visited.add(tid)
            tid = parents[tid]
    opens = Counter(p for p, mask, _ in seen if mask & CLOSE)
    require(opens, "no observed output")
    expected = Counter({("open", p): n for p, n in opens.items()})
    expected.update(("move", pair) for pair in renames(seen))
    expected.update(("delete", p) for p, mask, _ in seen if mask & DELETE)
    actual = Counter({op: n for op, n in evidence.items() if op[0] in {"open", "move", "delete"}})
    require(actual == expected, "trace and inotify disagree on opens, moves or deletions")
    written = Counter({p: n for (kind, p), n in evidence.items() if kind == "write"})
    require(set(written) == set(opens) and not opens - written,
            "missing or unexpected descriptor writes")
    return evidence


def check_events(seen, allowed):
    for path, _, _ in seen:
        allowed_path(str(path), allowed)


def observe(root, label, cmd, tmp, trace, allowed):
    env = dict(PATH="/usr/bin:/bin", LC_ALL="C", HOME=str(root / "home"),
               XDG_CACHE_HOME=str(root / "cache"), TMPDIR=str(tmp),
               OPENBLAS_NUM_THREADS="1", OMP_NUM_THREADS="1")
    tracefile = root / "logs" / (label + ".trace")
    executable = cmd[0]
    if trace:
        cmd = [trace, "-ff", "--kill-on-exit", "-q", "-y", "-s", "0", "-o", str(tracefile),
               "-e", "trace=" + TRACE_CALLS, "--", *cmd]
    fd = checked(LIBC.inotify_init1(os.O_CLOEXEC | os.O_NONBLOCK))
    try:
        watches = {}
        # All paths exist before tracing. Do not monitor system or shared directories.
        for directory in [root, *root.rglob("*")]:
            if directory.is_dir() and not (trace and directory == tracefile.parent):
                wd = checked(LIBC.inotify_add_watch(fd, os.fsencode(directory), WATCH))
                watches[wd] = directory
        result = subprocess.run(cmd, cwd=root / "work", env=env, stdin=subprocess.DEVNULL,
                                capture_output=True, timeout=30, preexec_fn=limit_child)
        seen = events(fd, watches)
    finally:
        os.close(fd)
    require(result.returncode == 0,
            f"{label} exited {result.returncode}: {result.stderr.decode(errors='replace')[:800]}")
    if trace:
        # stderr also carries the traced program's own diagnostics.
        require(not re.search(rb"strace(?:\[\d+\])?:", result.stderr),
                f"trace diagnostics: {result.stderr[:300]!r}")
        evidence = audit(tracefile, executable, allowed, seen)
        for (kind, item), count in evidence.items():
            paths = item if isinstance(item, tuple) else (item,)
            print(label, "trace", kind, count, *(p.relative_to(root) for p in paths))
        if label.startswith("control-"):
            # Replay the very same trace as HLS. Its TMPDIR sentinel is outside
            # that allowlist but still inside the private experiment tree.
            hit = expect_sentinel(root, tmp / "sentinel",
                                  lambda: audit(tracefile, executable, hls_paths(root, False), seen))
            print(label, "trace rejected by HLS allowlist", hit)
    print(label, "TMPDIR =", tmp.relative_to(root))
    for path, mask, cookie in seen:
        for flag, action in [(CREATE, "create"), (CHANGE, "modify"), (CLOSE, "close-write"),
                             (DELETE, "delete"), (FROM, "move-from"), (TO, "move-to")]:
            if mask & flag:
                print(" ", path.relative_to(root), action, cookie or "-")
    check_events(seen, allowed)
    return seen


def check_written(seen, path):
    masks = [mask for name, mask, _ in seen if name == path]
    for flag in (CREATE, CHANGE, CLOSE):
        require(any(m & flag for m in masks), f"missing event {flag:#x} on {path}")


def renames(seen):
    sources = {}
    pairs = []
    for path, mask, cookie in seen:
        if mask & FROM:
            require(cookie and cookie not in sources, "invalid move cookie")
            sources[cookie] = path
        elif mask & TO:
            require(cookie in sources, f"unpaired move to {path}")
            pairs.append((sources.pop(cookie), path))
    require(not sources, "unpaired move from observed directories")
    return pairs


def control(root, tmp, trace):
    # Explicitly exercise TMPDIR; this probe is not evidence about FFmpeg.
    script = """import os
p = os.path.join(os.environ['TMPDIR'], 'sentinel')
with open(p, 'xb') as f:
    f.write(b'X13')
os.rename(p, p + '.moved')
os.unlink(p + '.moved')
"""
    src, dst = tmp / "sentinel", tmp / "sentinel.moved"
    seen = observe(root, "control-" + tmp.name, [sys.executable, "-I", "-B", "-S", "-c", script],
                   tmp, trace, {src, dst})
    check_written(seen, src)
    require(renames(seen) == [(src, dst)] and any(p == dst and m & DELETE for p, m, _ in seen)
            and not src.exists() and not dst.exists(), "transient-file control failed")
    hit = expect_sentinel(root, src, lambda: check_events(seen, hls_paths(root, False)))
    print("  inotify rejected by HLS allowlist", hit)


def hls_paths(root, temporary_segments):
    names = {PLAYLIST, PLAYLIST + ".tmp", *PARTS}
    if temporary_segments:
        names.update(name + ".tmp" for name in PARTS)
    return {root / "bulk/derivatives/hls" / name for name in names}


def run(root, ffmpeg, trace):
    bulk = root / "bulk"
    tmp_a, tmp_b = bulk / "tmp/a", bulk / "tmp/b"
    out = bulk / "derivatives/hls"
    seed = bulk / "blobs/seed.mkv"
    for path in [tmp_a, tmp_b, seed.parent, out, root / "cache", root / "home",
                 root / "logs", root / "work"]:
        path.mkdir(parents=True)
    for tmp in (tmp_a, tmp_b):
        control(root, tmp, trace)

    base = [ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-n",
            "-cpucount", "1", "-threads", "1", "-filter_threads", "1",
            "-max_alloc", "16777216"]
    video = ["-map", "0:v:0", "-an", "-sn", "-dn"]
    seen = observe(root, "seed", [*base, "-f", "lavfi", "-i",
                   "testsrc2=size=128x72:rate=2:duration=7", *video,
                   "-c:v", "libx264", "-threads:v", "1", "-preset", "ultrafast",
                   "-g", "12", "-sc_threshold", "0", "-pix_fmt", "yuv420p", str(seed)],
                   tmp_a, trace, {seed})
    check_written(seen, seed)
    require({p for p, _, _ in seen} == {seed}, "unexpected seed writes")
    print("seed bytes", seed.stat().st_size)

    # Reuse the exact same output paths for A/B. Only TMPDIR changes.
    default_moves = None
    for label, tmp, temporary_segments in [
        ("copy-a", tmp_a, False), ("copy-b", tmp_b, False), ("temp-file", tmp_b, True)
    ]:
        flags = ["-hls_flags", "temp_file"] if temporary_segments else []
        cmd = [*base, "-protocol_whitelist", "file", "-i", str(seed), *video,
               "-c:v", "copy", "-f", "hls", "-hls_time", "6", "-hls_list_size", "0",
               *flags, "-hls_segment_filename", str(out / "part-%02d.ts"), str(out / PLAYLIST)]
        seen = observe(root, label, cmd, tmp, trace, hls_paths(root, temporary_segments))
        pairs = renames(seen)
        if label == "copy-a":
            default_moves = pairs
        if label == "copy-b":
            require(pairs == default_moves, "changing TMPDIR changed observed renames")
        names = {p.name for p in out.iterdir()}
        require(names == {PLAYLIST, *PARTS}, f"unexpected HLS files: {names}")
        lines = (out / PLAYLIST).read_text().splitlines()
        require(lines[0] == "#EXTM3U" and lines[-1] == "#EXT-X-ENDLIST"
                and [x for x in lines if not x.startswith("#")] == PARTS, "bad playlist")
        require(all((out / name).stat().st_size > 0 for name in PARTS), "empty HLS segment")
        expected = set()
        for name in [PLAYLIST, *PARTS]:
            target = out / name
            temp = out / (name + ".tmp")
            expected.add(target)
            moves = pairs.count((temp, target))
            if moves:
                expected.add(temp)
                check_written(seen, temp)
            else:
                check_written(seen, target)
            if name == PLAYLIST or temporary_segments:
                require(moves, f"missing sibling temporary file for {name}")
            print(f"  {name}: {target.stat().st_size} bytes, sibling .tmp renames={moves}")
        touched = {p for p, _, _ in seen}
        require(touched == expected, f"changed write pattern: {touched ^ expected}")
        print("  TMPDIR events=0, cache events=0 (observed directories only)")
        for name in names:
            (out / name).unlink()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--strace", action="store_true", help="also trace own children, no fallback")
    args = parser.parse_args()
    ffmpeg = shutil.which("ffmpeg", path="/usr/bin:/bin")
    trace = shutil.which("strace", path="/usr/bin:/bin") if args.strace else None
    require(ffmpeg and (not args.strace or trace), "missing FFmpeg or requested strace")
    with tempfile.TemporaryDirectory(prefix=".probe.", dir=HERE) as tmp:
        run(Path(tmp), ffmpeg, trace)
    if trace:
        print("PASS: traced operations and watched directories match phase allowlists")
    else:
        print("Observed expected events in watched directories only; outside paths not checked")
    print("Automatic TMPDIR use not demonstrated")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as exc:
        sys.exit(f"FAIL: {exc}")
