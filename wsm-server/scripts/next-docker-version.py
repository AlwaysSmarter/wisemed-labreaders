#!/usr/bin/env python3
"""Reserve a monotonically increasing Docker release in the export directory."""
import datetime
import fcntl
import pathlib
import re
import sys

out = pathlib.Path(sys.argv[1])
pattern = re.compile(r"(\d{8}-\d{6})(?:-(\d{6,}))?")
# Reserve before building: failed builds may leave gaps, never reused numbers.
with (out / '.wsm-build-version').open('a+') as state:
    fcntl.flock(state, fcntl.LOCK_EX)
    state.seek(0)
    saved = state.read().strip()
    if saved and not pattern.fullmatch(saved):
        sys.exit('Invalid .wsm-build-version; restore the saved version before building')
    versions = [saved] if saved else []
    versions += [p.name[len('wisemed-wsm-'):-len('.tar.gz')]
                 for p in out.glob('wisemed-wsm-*.tar.gz')]
    stamps = [datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%d-%H%M%S')]
    numbers = [0]
    for version in versions:
        match = pattern.fullmatch(version)
        if match:
            stamps.append(match[1])
            numbers.append(int(match[2] or 0))
    version = f'{max(stamps)}-{max(numbers)+1:06d}'
    state.seek(0)
    state.truncate()
    state.write(version + '\n')
    state.flush()
    import os
    os.fsync(state.fileno())
    print(version)
