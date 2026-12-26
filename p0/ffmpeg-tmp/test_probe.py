# SPDX-License-Identifier: AGPL-3.0-only
"""Synthetic strace records only. No ptrace capability required."""

from pathlib import Path
import tempfile
import unittest

import probe


class TraceChecks(unittest.TestCase):
    def setUp(self):
        tree = tempfile.TemporaryDirectory(prefix=".probe.", dir=probe.HERE)
        self.addCleanup(tree.cleanup)
        root = Path(tree.name)
        self.prefix = root / "trace"
        self.log = root / "trace.100"
        self.allowed = probe.hls_paths(root, False)
        self.out = root / "bulk/derivatives/hls"
        self.out.mkdir(parents=True)
        self.tmp = self.out / "index.m3u8.tmp"
        self.dst = self.out / "index.m3u8"
        self.other = root / "bulk/blobs/seed.mkv"
        self.other.parent.mkdir()
        self.other.write_bytes(b"synthetic")
        self.seen = [(self.tmp, probe.CREATE, 0), (self.tmp, probe.CHANGE, 0),
                     (self.tmp, probe.CLOSE, 0), (self.tmp, probe.FROM, 8),
                     (self.dst, probe.TO, 8), (self.dst, probe.DELETE, 0)]
        self.lines = [
            'execve("/synthetic", [...], 0x123 /* 1 var */) = 0',
            f'openat(AT_FDCWD<{root}>, "{self.tmp}", O_WRONLY|O_CREAT|O_TRUNC, 0666) = 3<{self.tmp}>',
            f'write(3<{self.tmp}>, ""..., 4) = 4',
            f'rename("{self.tmp}", "{self.dst}") = 0',
            f'unlinkat(AT_FDCWD, "{self.dst}", 0) = 0',
            "+++ exited with 0 +++",
        ]

    def audit(self, lines):
        self.log.write_text("\n".join(lines) + "\n")
        return probe.audit(self.prefix, "/synthetic", self.allowed, self.seen)

    def test_complete_and_standard_streams(self):
        extra = ['write(2<pipe:[99]>, ""..., 7) = 7',
                 'writev(1<pipe:[90]>, [{iov_base=""..., iov_len=4}], 1) = 4',
                 f'openat(AT_FDCWD, "{self.other}", O_RDONLY|O_CLOEXEC) = 4<{self.other}>',
                 f'mmap(NULL, 4096, PROT_READ, MAP_SHARED, 4<{self.other}>, 0) = 0x10',
                 "clone(child_stack=NULL, flags=CLONE_THREAD) = 101"]
        (self.prefix.parent / "trace.101").write_text("+++ exited with 0 +++\n")
        result = self.audit(self.lines[:-1] + extra + self.lines[-1:])
        self.assertEqual(result["write", self.tmp], 1)
        self.assertEqual(result["move", (self.tmp, self.dst)], 1)
        self.assertEqual(result["delete", self.dst], 1)

    def test_phase_and_destination(self):
        other, tmp = self.other, self.tmp
        for line in [
            f'openat(AT_FDCWD, "{tmp}", O_WRONLY) = 3<{other}>',
            f'openat(AT_FDCWD, "{other}", O_CREAT|O_WRONLY, 0600) = 3<{other}>',
            f'write(1<{other}>, ""..., 1) = 1',
            f'pwrite64(3<{other}>, ""..., 1, 0) = 1',
            f'copy_file_range(3<{tmp}>, NULL, 4<{other}>, NULL, 1, 0) = 1',
            f'rename("{other}", "{tmp}") = 0',
            f'renameat2(AT_FDCWD, "{tmp}", AT_FDCWD, "{other}", RENAME_NOREPLACE) = 0',
            f'unlink("{other}") = 0',
            f'ftruncate(3<{other}>, 0) = 0',
            f'write(3<{self.out}/part-00.ts.tmp>, ""..., 1) = 1',
        ]:
            with self.subTest(line=line), self.assertRaises(probe.Outside):
                self.audit(self.lines[:-1] + [line, self.lines[-1]])
        with self.assertRaises(probe.Outside):
            probe.audit(self.prefix, "/synthetic", {other}, self.seen)

    def test_unresolved(self):
        for line in ['write(3, ""..., 4) = 4', 'write(2, ""..., 4) = 4',
                     'write(3 <unfinished ...>',
                     'openat(AT_FDCWD, "relative", O_WRONLY) = 4',
                     'openat(AT_FDCWD, "/unknown", O_RDWR|O_TMPFILE, 0600) = 4',
                     'mmap(NULL, 4096, PROT_WRITE, MAP_SHARED, 3, 0) = 0x10',
                     'io_submit(0, 1, []) = 1', 'strace: Process 100 detached']:
            with self.subTest(line=line), self.assertRaises(RuntimeError):
                self.audit(self.lines[:-1] + [line, self.lines[-1]])

    def test_missing_and_partial(self):
        with self.assertRaises(RuntimeError):
            probe.audit(self.prefix, "/synthetic", self.allowed, self.seen)
        for i, line in enumerate(self.lines):
            with self.subTest(missing=line), self.assertRaises(RuntimeError):
                self.audit(self.lines[:i] + self.lines[i+1:])
        with self.assertRaises(RuntimeError):
            self.audit(self.lines[:-1] + ["clone3({}, 88) = 101", self.lines[-1]])

    def test_exact_sentinel_rejection(self):
        root = self.prefix.parent
        src = root / "bulk/tmp/a/sentinel"

        def events(path):
            probe.check_events([(path, probe.CREATE, 0)], self.allowed)

        def trace(path):
            self.audit([line.replace(str(self.tmp), str(path)) for line in self.lines])

        for check in (events, trace):
            with self.subTest(check=check.__name__):
                hit = probe.expect_sentinel(root, src, lambda: check(src))
                self.assertEqual(hit, Path("bulk/tmp/a/sentinel"))
                for wrong in (src.with_name("sentinel.moved"), root / "bulk/tmp/b/sentinel"):
                    with self.assertRaisesRegex(RuntimeError, "wrong rejection"):
                        probe.expect_sentinel(root, src, lambda: check(wrong))

        def wrong_reason():
            raise probe.Outside(src, "different reason")

        with self.assertRaisesRegex(RuntimeError, "wrong rejection"):
            probe.expect_sentinel(root, src, wrong_reason)
        with self.assertRaisesRegex(RuntimeError, "missing trace"):
            probe.expect_sentinel(root, src, lambda: probe.require(False, "missing trace"))
        with self.assertRaisesRegex(RuntimeError, "accepted"):
            probe.expect_sentinel(root, src, lambda: events(self.tmp))

    def test_paired_omission_is_invisible(self):
        # Model a thread with no events in the watched directories. The
        # surviving parent trace alone cannot reveal whether it ever existed.
        thread = self.prefix.parent / "trace.101"
        thread.write_text('write(1<pipe:[99]>, ""..., 1) = 1\n+++ exited with 0 +++\n')
        parent = self.lines[:-1] + ["clone3({}, 88) = 101", self.lines[-1]]
        complete = self.audit(parent)
        thread.unlink()
        with self.assertRaisesRegex(RuntimeError, "incomplete trace process tree"):
            self.audit(parent)
        self.assertEqual(self.audit(self.lines), complete)
