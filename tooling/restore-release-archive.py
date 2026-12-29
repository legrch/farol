#!/usr/bin/env python3
"""Restore the archive that prepare-release-archive.py has just written."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import sys
import zipfile


def restore(archive, stage, size, digest):
    value = hashlib.sha256()
    with open(archive, "rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            value.update(chunk)
    if os.path.getsize(archive) != int(size) or value.hexdigest() != digest:
        raise ValueError("ARCHIVE_MISMATCH")
    directories = []
    with zipfile.ZipFile(archive) as z:
        # The producer writes every directory before what is in it, and nothing
        # beneath a link.
        for member in z.infolist():
            target = Path(stage, *member.filename.rstrip("/").split("/"))
            mode = member.external_attr >> 16
            if stat.S_ISDIR(mode):
                target.mkdir(mode=0o700)
                directories.append((target, mode))
            elif stat.S_ISLNK(mode):
                # macOS applies the umask to a link's own mode, which the tree
                # digest covers.
                before = os.umask(0o777 & ~mode)
                try:
                    os.symlink(z.read(member).decode("utf8"), target)
                finally:
                    os.umask(before)
            else:
                with z.open(member) as source, open(target, "xb") as copy:
                    shutil.copyfileobj(source, copy)
                os.chmod(target, stat.S_IMODE(mode))
    for target, mode in reversed(directories):
        os.chmod(target, stat.S_IMODE(mode))
    return {"appPath": str(Path(stage, "Farol.app")),
            "artifactPath": str(Path(stage, "artifact.json"))}


if __name__ == "__main__":
    try:
        print(json.dumps(restore(*sys.argv[1:])))
    except (OSError, ValueError, zipfile.BadZipFile) as error:
        print(f"RELEASE_RESTORE_REFUSED:{error}", file=sys.stderr)
        sys.exit(1)
