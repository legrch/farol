#!/usr/bin/python3 -IBS
"""Test-only Linux interpreter for the frozen Computer workspace helper.

The client starts its interpreter with the helper's bytes on stdin and the
request on fd 3. This stand-in runs those same bytes after giving them the one
macOS call they need on Linux: `renameatx_np`, answered by `renameat2` with
the same meaning. It runs no other bytes, and it is no evidence about the call
or the interpreter that the application uses on macOS.
"""

import ctypes
import errno
import hashlib
import sys
import warnings

if sys.platform != "linux":
    raise ImportError("LINUX_HELPER_STAND_IN_REFUSED")

# The digest SAFE_OPEN_HELPER pins; tests/integration/linux-helper.test.ts
# keeps the two equal.
HELPER_SHA256 = "b4b5adc34fea7ee7caa9f5e0400a5f862e61a5d2db8f7b86f381fd1f850e580a"

# macOS flag -> the Linux flag with the same meaning. A flag with no equivalent
# is refused rather than dropped.
FLAGS = {
    0x00000002: 0x00000002,  # RENAME_SWAP -> RENAME_EXCHANGE
    0x00000004: 0x00000001,  # RENAME_EXCL -> RENAME_NOREPLACE
}


def renameatx_np(renameat2):
    """`renameatx_np` over a `renameat2`; errno stays where ctypes reads it."""

    def call(from_dir_fd, from_name, to_dir_fd, to_name, flags):
        if flags not in FLAGS:
            ctypes.set_errno(errno.EINVAL)
            return -1
        return renameat2(from_dir_fd, from_name, to_dir_fd, to_name, FLAGS[flags])

    return call


def libc_renameat2():
    function = ctypes.CDLL(None, use_errno=True).renameat2
    function.argtypes = (
        ctypes.c_int,
        ctypes.c_char_p,
        ctypes.c_int,
        ctypes.c_char_p,
        ctypes.c_uint,
    )
    function.restype = ctypes.c_int
    return function


def run(source, renameat2):
    """Execute the pinned helper bytes as `__main__`, as stdin would."""

    if hashlib.sha256(source).hexdigest() != HELPER_SHA256:
        sys.exit("LINUX_HELPER_DIGEST_MISMATCH")
    ctypes.CDLL.renameatx_np = staticmethod(renameatx_np(renameat2))
    # Python 3.11 deprecates a module the helper imports, and the client reads
    # any byte on stderr as a failed helper; Apple's 3.9 prints none. Importing
    # it here silences that one import and nothing the helper does later.
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", DeprecationWarning)
        import sre_parse  # noqa: F401
    exec(compile(source, "<stdin>", "exec"), {"__name__": "__main__"})


if __name__ == "__main__":
    run(sys.stdin.buffer.read(), libc_renameat2())
