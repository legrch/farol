#!/bin/sh
set -eu
PATH=/usr/bin:/bin:/usr/sbin:/sbin
export PATH
umask 077
SIGNING_TEAM_ID='86WTRL7VG2'
# A signed release stands above the last unsigned one in both numbers.
LAST_UNSIGNED_VERSION='0.5.34'
LAST_UNSIGNED_BUILD='89'

usage='Usage: scripts/install.sh [--replace] <version|latest>'
fail() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
valid_version() { printf '%s\n' "$1" | /usr/bin/grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; }

# Stable publication marks GitHub Latest. Independently resolve the highest
# published stable semver from one bounded page and require complete assets.
resolve_latest() {
  /usr/bin/python3 -I - "$1" <<'PY'
import json, re, sys
try:
    with open(sys.argv[1], 'rb') as stream:
        raw = stream.read(2097153)
    if len(raw) > 2097152:
        raise ValueError('release listing exceeds limit')
    releases = json.loads(raw)
    if not isinstance(releases, list) or not releases or len(releases) >= 100:
        raise ValueError('release listing is empty or incomplete')
    stable = []
    for release in releases:
        if not isinstance(release, dict):
            raise ValueError('invalid release entry')
        tag = release.get('tag_name')
        if type(release.get('draft')) is not bool or type(release.get('prerelease')) is not bool or not isinstance(tag, str):
            raise ValueError('invalid release classification')
        if release['draft']:
            continue
        if not isinstance(release.get('published_at'), str) or not release['published_at']:
            raise ValueError('invalid published release')
        if release['prerelease']:
            continue
        if not isinstance(tag, str) or len(tag) > 64 or not re.fullmatch(r'v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)', tag):
            raise ValueError('invalid stable release version')
        stable.append((tuple(map(int, tag[1:].split('.'))), tag[1:], release))
    if not stable:
        raise ValueError('no published stable release')
    _, version, selected = max(stable, key=lambda item: item[0])
    assets = selected.get('assets')
    expected = {f'Farol-{version}-darwin-arm64.zip', 'farol-release.json', 'SHA256SUMS'}
    if not isinstance(assets, list) or any(not isinstance(asset, dict) or not isinstance(asset.get('name'), str) for asset in assets):
        raise ValueError('newest stable release assets are incomplete')
    by_name = {asset['name']: asset for asset in assets}
    if len(by_name) != len(assets) or not expected.issubset(by_name) or any(by_name[name].get('state') != 'uploaded' or type(by_name[name].get('size')) is not int or by_name[name]['size'] <= 0 for name in expected):
        raise ValueError('newest stable release assets are incomplete')
    print(version)
except (OSError, ValueError, TypeError, UnicodeError, json.JSONDecodeError) as error:
    print('Latest release lookup failed:', error, file=sys.stderr)
    sys.exit(1)
PY
}
check_latest_version() {
  /usr/bin/python3 -I - "$1" "$2" <<'PY'
import re, sys
versions = sys.argv[1:]
if any(not re.fullmatch(r'(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)', value) for value in versions):
    sys.exit(1)
installed, selected = (tuple(map(int, value.split('.'))) for value in versions)
sys.exit(0 if installed <= selected else 1)
PY
}

# Explicit, non-installing test interface: validates and extracts only to a new
# caller-specified directory. It does not invoke any production operations.
validate_archive() {
  /usr/bin/python3 -I - "$SIGNING_TEAM_ID" "$LAST_UNSIGNED_VERSION" "$LAST_UNSIGNED_BUILD" "$@" <<'PY'
import hashlib, json, os, pathlib, re, stat, struct, sys, zipfile
team, last_version, last_build, version, archive, manifest_path, sums_path, output = sys.argv[1:]
name = f'Farol-{version}-darwin-arm64.zip'
MAX_ARCHIVE = 2_147_483_648
MAX_EXPANDED = 1_073_741_824
MAX_ENTRIES = 100_000
def reject(message):
    raise ValueError(message)

def verify_build(app, release):
    import datetime, plistlib
    resources = app / 'Contents/Resources/app'
    def document(name):
        path = resources / name
        info = path.lstat()
        if not stat.S_ISREG(info.st_mode) or info.st_size > 16 * 1024 * 1024:
            reject('invalid ' + name)
        with path.open(encoding='utf-8') as stream:
            value = json.load(stream)
        if not isinstance(value, dict):
            reject('invalid ' + name)
        return value

    identity = document('build-identity.json')
    build = document('build-manifest.json')
    with (app / 'Contents/Info.plist').open('rb') as stream:
        plist = plistlib.load(stream)
    if not isinstance(plist, dict) or plist.get('CFBundleVersion') != release['buildVersion']:
        reject('signed release bundle build mismatch')
    # The installer accepts numeric stable versions only. Owner beta builds
    # must carry an -owner.beta.N suffix under the build identity contract.
    if release['channel'] != 'stable':
        reject('signed release channel mismatch')
    built_at = identity.get('builtAt')
    if not isinstance(built_at, str) or not re.fullmatch(r'[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z', built_at):
        reject('invalid build timestamp')
    datetime.datetime.strptime(built_at, '%Y-%m-%dT%H:%M:%S.%fZ')
    # Keep the field order of build-identity-contract.mjs for the build ID.
    payload = dict(schema=1, product=release['product'], version=release['version'],
                   bundleId=release['bundleId'], updateChannel='github-' + release['channel'],
                   buildVersion=release['buildVersion'], builtAt=built_at,
                   sourceCommit=release['sourceCommit'], sourceTreeDigest=release['sourceTreeDigest'],
                   sourceDirty=False)
    if (type(identity.get('schema')) is not int or identity.get('sourceDirty') is not False
            or identity != dict(payload, buildId=release['buildId'])):
        reject('signed release build identity mismatch')
    encoded = json.dumps(payload, separators=(',', ':')).encode()
    if hashlib.sha256(encoded).hexdigest() != release['buildId']:
        reject('invalid signed build ID')
    if (type(build.get('schema')) is not int or build['schema'] != 4 or build.get('sourceMode') != 'head-exact'
            or build.get('inputExact') is not True or build.get('dirty') is not False
            or any(build.get(key) != identity[key] for key in
                   ('product', 'bundleId', 'version', 'buildId', 'builtAt', 'sourceCommit', 'sourceTreeDigest'))):
        reject('signed release build manifest mismatch')
    core = build.get('core')
    if not isinstance(core, dict) or core.get('build') != {
            'buildId': identity['buildId'], 'sourceSHA': identity['sourceCommit'],
            'sourceTreeDigest': identity['sourceTreeDigest'],
            'platform': {'goos': 'darwin', 'goarch': 'arm64'}}:
        reject('signed release core build mismatch')

try:
    if not re.fullmatch(r'(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)', version):
        reject('invalid version')
    with open(manifest_path, encoding='utf-8') as f:
        manifest = json.load(f)
    expected = {'repository': 'legrch/farol',
                'version': version, 'platform': 'darwin', 'arch': 'arm64', 'archiveName': name}
    if not isinstance(manifest, dict) or any(manifest.get(k) != v for k, v in expected.items()):
        reject('release manifest identity mismatch')
    schema = manifest.get('schema')
    if schema == 'farol.github-release/2':
        if not re.fullmatch('[A-Z0-9]{10}', team):
            reject('This installer has no signing team. Download the latest installer and try again.')
        if (manifest.get('signing') != 'developer-id'
                or manifest.get('notarized') is not True or manifest.get('teamId') != team
                or manifest.get('sourceDirty') is not False
                or not isinstance(manifest.get('sourceCommit'), str)
                or not re.fullmatch('[a-f0-9]{40}', manifest['sourceCommit'])
                or manifest.get('product') != 'Farol' or manifest.get('bundleId') != 'io.github.legrch.farol'
                or manifest.get('channel') not in ('stable', 'owner-beta')
                or not isinstance(manifest.get('buildVersion'), str)
                or not re.fullmatch('[1-9][0-9]{0,8}', manifest['buildVersion'])
                or any(not isinstance(manifest.get(key), str) or not re.fullmatch('[a-f0-9]{64}', manifest[key])
                       for key in ('sourceTreeDigest', 'buildId'))):
            reject('signed release manifest mismatch')
        def numbers(text):
            return tuple(int(part) for part in text.split('.'))
        if numbers(version) <= numbers(last_version) or int(manifest['buildVersion']) <= int(last_build):
            reject('signed release is not above the last unsigned release')
        for asset, limit in ((manifest_path, 16384), (sums_path, 1024), (archive, MAX_ARCHIVE)):
            info = os.lstat(asset)
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or not 0 < info.st_size <= limit:
                reject('invalid signed release file')
    elif schema != 'farol.github-release/1':
        reject('unknown release format')
    elif ('teamId' in manifest or manifest.get('signing', 'unsigned') != 'unsigned'
          or manifest.get('notarized', False) is not False):
        reject('unsigned release manifest mismatch')
    size = manifest.get('archiveSize')
    digest = manifest.get('archiveSha256')
    artifact_digest = manifest.get('artifactSha256')
    if not isinstance(artifact_digest, str) or not re.fullmatch('[0-9a-f]{64}', artifact_digest):
        reject('invalid artifact digest')
    if type(size) is not int or size <= 0 or size > MAX_ARCHIVE or not isinstance(digest, str) or not re.fullmatch('[0-9a-f]{64}', digest):
        reject('invalid archive size or digest')
    if os.path.basename(archive) != name or os.path.getsize(archive) != size:
        reject('archive name or size mismatch')
    h = hashlib.sha256()
    with open(archive, 'rb') as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b''):
            h.update(chunk)
    if h.hexdigest() != digest:
        reject('archive digest mismatch')
    with open(sums_path, encoding='utf-8') as f:
        lines = f.read().splitlines()
    if schema == 'farol.github-release/2' and pathlib.Path(sums_path).read_bytes() != f'{digest}  {name}\n'.encode():
        reject('signed release checksum mismatch')
    matches = [line for line in lines if re.fullmatch(r'[0-9a-fA-F]{64} [ *]' + re.escape(name), line)]
    if len(matches) != 1 or matches[0][:64].lower() != digest:
        reject('SHA256SUMS mismatch or duplicate')
    # Require a single app root and forbid duplicate names, special files, and
    # entries beneath symlinks. Extract files first, then create links.
    with zipfile.ZipFile(archive) as z:
        members = z.infolist()
        if len(members) > MAX_ENTRIES or sum(item.file_size for item in members) > MAX_EXPANDED:
            reject('ZIP resource limit exceeded')
        entries, links = {}, {}
        for item in members:
            raw = item.filename
            parts = raw.rstrip('/').split('/')
            if not raw or '\\' in raw or raw.startswith('/') or any(p in ('', '.', '..') for p in parts) or (parts[0] != 'Farol.app' and raw != 'artifact.json'):
                reject('unsafe ZIP path: ' + raw)
            key = '/'.join(parts)
            if key == 'artifact.json' and stat.S_IFMT(item.external_attr >> 16) not in (0, stat.S_IFREG):
                reject('artifact metadata must be a file')
            if key == 'Farol.app' and stat.S_IFMT(item.external_attr >> 16) not in (0, stat.S_IFDIR):
                reject('app root must be a directory')
            if key in entries:
                reject('duplicate ZIP path: ' + key)
            mode = item.external_attr >> 16
            kind = stat.S_IFMT(mode)
            if kind not in (0, stat.S_IFREG, stat.S_IFDIR, stat.S_IFLNK):
                reject('unsupported ZIP entry type')
            entries[key] = (item, mode, kind)
            if kind == stat.S_IFLNK:
                if item.file_size > 4096:
                    reject('oversized ZIP symlink')
                target = z.read(item).decode('utf-8')
                if not target or '\x00' in target or target.startswith('/') or '\\' in target:
                    reject('unsafe symlink target')
                links[key] = target
        if not entries or not any(k.startswith('Farol.app/') for k in entries):
            reject('missing app contents')
        for key in entries:
            ancestors = key.split('/')[:-1]
            if any('/'.join(ancestors[:i]) in links for i in range(1, len(ancestors) + 1)):
                reject('ZIP entry below symlink')
        os.mkdir(output, 0o700)
        root = pathlib.Path(output)
        copied_total = 0
        for key, (item, mode, kind) in entries.items():
            dest = root.joinpath(*key.split('/'))
            if kind == stat.S_IFLNK:
                continue
            if item.is_dir() or kind == stat.S_IFDIR:
                dest.mkdir(parents=True, exist_ok=True)
            else:
                dest.parent.mkdir(parents=True, exist_ok=True)
                with z.open(item) as src, open(dest, 'xb') as dst:
                    copied = 0
                    for chunk in iter(lambda: src.read(1024 * 1024), b''):
                        copied += len(chunk)
                        copied_total += len(chunk)
                        if copied > item.file_size or copied_total > MAX_EXPANDED:
                            reject('ZIP resource limit exceeded')
                        dst.write(chunk)
                    if copied != item.file_size:
                        reject('ZIP entry size mismatch')
                os.chmod(dest, (mode & 0o7777) or 0o644)
        for key, target in links.items():
            dest = root.joinpath(*key.split('/'))
            dest.parent.mkdir(parents=True, exist_ok=True)
            # Darwin applies umask to the link's own mode, which is part of
            # the tree digest. Linux symlinks always have mode 0777.
            mode = entries[key][1] & 0o777
            old_umask = os.umask(0o777 & ~mode)
            try:
                os.symlink(target, dest)
            finally:
                os.umask(old_umask)
        app = (root / 'Farol.app').resolve(strict=True)
        for key in links:
            resolved = root.joinpath(*key.split('/')).resolve(strict=True)
            if not resolved.is_relative_to(app):
                reject('symlink escapes app root')
        # Directory modes must be applied after extraction, including restrictive
        # modes. Release archives contain explicit records for all directories.
        for key, (_, mode, kind) in sorted(entries.items(), key=lambda pair: -pair[0].count('/')):
            if kind == stat.S_IFDIR:
                os.chmod(root.joinpath(*key.split('/')), mode & 0o7777)
        # Identical encoding to tooling/artifact-digest.mjs v2.
        tree = hashlib.sha256(b'farol.tree-digest/v2\0')
        def field(value):
            data = value.encode('utf-8')
            return struct.pack('>I', len(data)) + data
        def walk(directory):
            for child in sorted(directory.iterdir(), key=lambda p: p.name.encode('utf-16-be')):
                info = child.lstat()
                tree.update(field(child.relative_to(app).as_posix()))
                tree.update(b'l' if stat.S_ISLNK(info.st_mode) else b'd' if stat.S_ISDIR(info.st_mode) else b'f' if stat.S_ISREG(info.st_mode) else b'?')
                tree.update(struct.pack('>I', stat.S_IMODE(info.st_mode)))
                if stat.S_ISLNK(info.st_mode):
                    target = os.readlink(child)
                    lexical = pathlib.Path(os.path.abspath(child.parent / target))
                    if os.path.isabs(target) or not lexical.is_relative_to(app) or not child.resolve(strict=True).is_relative_to(app):
                        reject('unsafe artifact symlink')
                    tree.update(field(target))
                elif stat.S_ISDIR(info.st_mode):
                    walk(child)
                elif stat.S_ISREG(info.st_mode):
                    content = hashlib.sha256()
                    with child.open('rb') as f:
                        for chunk in iter(lambda: f.read(1024 * 1024), b''):
                            content.update(chunk)
                    tree.update(content.digest())
                else:
                    reject('unsupported artifact entry')
        walk(app)
        if tree.hexdigest() != artifact_digest:
            reject('artifact tree digest mismatch')
        if schema == 'farol.github-release/2':
            verify_build(app, manifest)
        print(schema)
except (OSError, ValueError, RuntimeError, UnicodeError, zipfile.BadZipFile, json.JSONDecodeError) as error:
    print('Release validation failed:', error, file=sys.stderr)
    sys.exit(1)
PY
}

if [ "${1-}" = '--validate-only' ]; then
  [ "$#" -eq 6 ] || { printf '%s\n' 'Usage: --validate-only <version> <zip> <manifest> <sums> <new-output-directory>' >&2; exit 2; }
  shift
  validate_archive "$@"
  exit $?
fi
if [ "${1-}" = '--resolve-latest' ]; then
  [ "$#" -eq 2 ] || { printf '%s\n' 'Usage: --resolve-latest <release-list-json>' >&2; exit 2; }
  resolve_latest "$2"
  exit $?
fi
if [ "${1-}" = '--check-latest-version' ]; then
  [ "$#" -eq 3 ] || { printf '%s\n' 'Usage: --check-latest-version <installed> <selected>' >&2; exit 2; }
  check_latest_version "$2" "$3"
  exit $?
fi
replace=no
if [ "${1-}" = --replace ]; then
  [ "$#" -eq 2 ] && [ "$2" != --help ] || { printf '%s\n' "$usage" >&2; exit 2; }
  replace=yes
  shift
fi
[ "$#" -eq 1 ] || { printf '%s\n' "$usage" >&2; exit 2; }
[ "$1" != '--help' ] || { printf '%s\n' "$usage"; exit 0; }
{ [ "$1" = latest ] || valid_version "$1"; } || { printf '%s\n' "$usage" >&2; exit 2; }
version=$1
[ "$(/usr/bin/uname -s)" = Darwin ] || fail 'macOS is required'
[ "$(/usr/bin/uname -m)" = arm64 ] || fail 'Apple silicon is required'
# Without the Command Line Tools, /usr/bin/python3 only opens an install dialog.
/usr/bin/xcode-select -p >/dev/null 2>&1 || fail "This command needs Apple's Command Line Tools. Install them with \"xcode-select --install\", or download Farol by hand: https://github.com/legrch/farol/releases/latest"
installed=/Applications/Farol.app
if [ -e "$installed" ] || [ -L "$installed" ]; then
  [ "$replace" = yes ] || fail 'Farol is already installed. To replace it, quit Farol and run this command with --replace before the version; your data stays.'
elif [ "$replace" = yes ]; then
  fail 'Farol is not in Applications. Run this command without --replace.'
fi
tmp=$(/usr/bin/mktemp -d "/tmp/farol-release.XXXXXXXX") || fail 'cannot create private temporary directory'
stage=
keep_stage=no
cleanup() {
  if [ "$keep_stage" = yes ]; then
    printf 'Both copies have been kept. Check Applications and %s\n' "$stage" >&2
    stage=
  fi
  /bin/rm -rf "$tmp"
  [ -z "$stage" ] || /bin/rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
# Old releases ran copies of the app from this folder of the profile.
profile="$HOME/Library/Application Support/io.github.legrch.farol/installed-updates"
running() {
  /bin/ps -ww -axo pid=,ppid=,comm= > "$tmp/processes" || return 2
  /usr/bin/python3 -I - "$tmp/processes" "$installed" "$profile" "${1-stopped}" "$replace" <<'PY'
import ctypes, os, re, subprocess, sys, time
table, installed, profile, mode, replace = sys.argv[1:]
def resolve_executable(pid):
    # macOS can replace the displayed process title with a short name or a
    # project title. Resolve such candidates to the kernel's executable path.
    try:
        proc = ctypes.CDLL('/usr/lib/libproc.dylib', use_errno=True)
        proc.proc_pidpath.argtypes = [ctypes.c_int, ctypes.c_void_p, ctypes.c_uint32]
        proc.proc_pidpath.restype = ctypes.c_int
        buf = ctypes.create_string_buffer(4096)
        if proc.proc_pidpath(pid, buf, len(buf)) <= 0:
            # A process can exit after the ps snapshot. Skip only a confirmed
            # vanished PID; a live but unreadable process remains a refusal.
            try:
                os.kill(pid, 0)
            except ProcessLookupError:
                return None
            raise ValueError('cannot resolve live Farol process executable')
        return os.fsdecode(buf.value)
    except OSError as error:
        raise ValueError('cannot resolve Farol process executable') from error
def process_rows(lines):
    if not lines:
        raise ValueError('empty process table')
    for line in lines:
        match = re.fullmatch(r'\s*([0-9]+)\s+([0-9]+)\s+(.+?)\s*', line)
        if not match:
            raise ValueError('unparseable process table')
        yield int(match.group(1)), match.group(3)

def process_path(pid, executable):
    # A first installation has no app whose runtime could still be running.
    electron = executable.lower() == 'electron' and (mode == 'started' or replace == 'yes')
    if not executable.startswith('/') and ('farol' in executable.lower() or electron):
        return resolve_executable(pid)
    return executable

def confirm_launch(rows):
    runtime = installed + '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron'
    deadline = time.monotonic() + 30
    first = None
    while True:
        for pid, executable in rows:
            if first is not None and pid != first:
                continue
            executable = process_path(pid, executable)
            if executable == runtime:
                if first is not None:
                    return True
                first = pid
                break
        else:
            if first is not None or time.monotonic() >= deadline:
                return False
        if first is not None:
            time.sleep(3)
        else:
            time.sleep(min(1, max(0, deadline - time.monotonic())))
        snapshot = subprocess.check_output(['/bin/ps', '-ww', '-axo', 'pid=,ppid=,comm='], text=True)
        rows = list(process_rows(snapshot.splitlines()))

found = False
try:
    with open(table, encoding='utf-8') as stream:
        rows = list(process_rows(stream.read().splitlines()))
    if mode == 'started':
        sys.exit(0 if confirm_launch(rows) else 1)
    for pid, executable in rows:
        executable = process_path(pid, executable)
        if executable is None:
            continue
        owned = executable.startswith(installed + '/') or executable.startswith(profile + '/')
        # Explicitly identified Dev and Owner Preview bundles are distinct.
        other = any('/' + name + '.app/' in executable for name in ('Farol Dev', 'Farol Owner Preview'))
        if owned:
            found = True
        elif not other and (
            os.path.basename(executable).lower() in ('farol', 'farol-backend')
            or '/farol.app/' in executable.lower()
            or '/launch-farol.app/' in executable.lower()
        ):
            raise ValueError('unclassified Farol process')
    sys.exit(0 if found else 1)
except Exception as error:
    print('Process inspection failed:', error, file=sys.stderr)
    sys.exit(2)
PY
}
check_stopped() {
  if running; then return 1; else status=$?; fi
  [ "$status" -eq 1 ] || fail 'cannot inspect process table'
  return 0
}

observe_installed() {
  /usr/bin/python3 -I - "$installed" "$1" <<'PY'
import json, os, plistlib, re, stat, subprocess, sys
app, record = sys.argv[1:]
try:
    flags = os.O_DIRECTORY | os.O_NOFOLLOW
    directory = os.open(app, flags)
    info = os.fstat(directory)
    contents = os.open('Contents', flags, dir_fd=directory)
    fd = os.open('Info.plist', os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=contents)
    if not stat.S_ISREG(os.fstat(fd).st_mode):
        sys.exit(1)
    with os.fdopen(fd, 'rb') as stream:
        plist = plistlib.load(stream)
    version = plist['CFBundleShortVersionString']
    build = plist['CFBundleVersion']
    if (plist['CFBundleIdentifier'] != 'io.github.legrch.farol'
            or not re.fullmatch(r'(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)', version)
            or not re.fullmatch('[0-9]+', build)):
        sys.exit(1)
    signature = 'unknown'
    try:
        result = subprocess.run(['/usr/bin/codesign', '-d', '--verbose=2', app],
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        lines = result.stdout.splitlines()
        teams = [line for line in lines if line.startswith(b'TeamIdentifier=')]
        authority = any(line.startswith(b'Authority=') for line in lines)
        if result.returncode > 0:
            if b'code object is not signed at all' in result.stdout and not teams and not authority:
                signature = 'unsigned'
        elif result.returncode == 0 and len(teams) == 1:
            # The linker's own signature names nobody and seals nothing.
            linker = (any(re.match(rb'CodeDirectory .*\bflags=0x20002\(adhoc,linker-signed\)', line) for line in lines)
                      and {b'Signature=adhoc', b'TeamIdentifier=not set', b'Sealed Resources=none'} <= set(lines))
            if linker and not authority:
                signature = 'unsigned'
            elif re.fullmatch(b'TeamIdentifier=[A-Za-z0-9]+', teams[0]):
                signature = 'signed'
    except OSError:
        pass
    with open(record, 'x') as stream:
        json.dump([info.st_dev, info.st_ino, info.st_ctime_ns, version, build, signature], stream)
    print(signature)
except Exception:
    sys.exit(1)
PY
}
if [ "$replace" = yes ]; then
  signature=$(observe_installed "$tmp/original") || fail 'The Farol in Applications could not be recognized. No app files were changed.'
  check_stopped || fail 'Quit Farol with Command+Q, then run this installer again. No app files were changed.'
fi
if [ "$version" = latest ]; then
  printf '%s\n' 'Finding the newest published stable release...'
  /usr/bin/curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 30 --max-filesize 2097152 --output "$tmp/releases.json" 'https://api.github.com/repos/legrch/farol/releases?per_page=100' || fail 'latest release lookup failed; specify a version explicitly'
  version=$(resolve_latest "$tmp/releases.json") || fail 'latest release lookup failed; specify a version explicitly'
  printf 'Selected Farol %s\n' "$version"
fi
name="Farol-${version}-darwin-arm64.zip"
url="https://github.com/legrch/farol/releases/download/v${version}"
for asset in "$name" farol-release.json SHA256SUMS; do
  printf 'Downloading %s...\n' "$asset"
  case "$asset" in
    "$name") max_size=2147483648 ;;
    *) max_size=2097152 ;;
  esac
  if [ -t 2 ] && [ "$asset" = "$name" ]; then
    /usr/bin/curl --fail --show-error --progress-bar --location --proto '=https' --proto-redir '=https' --max-filesize "$max_size" --output "$tmp/$asset" "$url/$asset" || fail "download failed: $asset"
  else
    /usr/bin/curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-filesize "$max_size" --output "$tmp/$asset" "$url/$asset" || fail "download failed: $asset"
  fi
done
printf '%s\n' 'Verifying the release...'
schema=$(validate_archive "$version" "$tmp/$name" "$tmp/farol-release.json" "$tmp/SHA256SUMS" "$tmp/extracted") || fail 'release validation failed'
app="$tmp/extracted/Farol.app"
plist="$app/Contents/Info.plist"
plist_value() { /usr/libexec/PlistBuddy -c "Print :$2" "$1" 2>/dev/null; }
[ "$(plist_value "$plist" CFBundleIdentifier)" = io.github.legrch.farol ] || fail 'bundle identifier mismatch'
[ "$(plist_value "$plist" CFBundleShortVersionString)" = "$version" ] || fail 'bundle version mismatch'
if [ "$replace" = yes ]; then
  if [ "$schema" = farol.github-release/1 ]; then
    case "$signature" in
      unsigned) ;;
      signed) fail 'The Farol in Applications is signed and this release is not. No app files were changed.' ;;
      *) fail 'The signature of the Farol in Applications could not be read. No app files were changed.' ;;
    esac
  fi
  build=$(plist_value "$plist" CFBundleVersion) || fail 'cannot read the release build number'
  /usr/bin/python3 -I - "$tmp/original" "$version" "$build" <<'PY' || fail 'The Farol in Applications is newer than this release. No app files were changed.'
import json, re, sys
record, version, build = sys.argv[1:]
with open(record) as stream:
    _, _, _, previous, number, _ = json.load(stream)
def numeric(value):
    digits = value.lstrip('0')
    return len(digits), digits
def parts(value):
    return tuple(map(numeric, value.split('.')))
if not re.fullmatch('[0-9]+', build) or parts(version) < parts(previous) or numeric(build) < numeric(number):
    sys.exit(1)
PY
fi
executable=$(plist_value "$plist" CFBundleExecutable) || fail 'missing bundle executable'
[ "$executable" = Farol ] || fail 'unexpected bundle executable'
# The launcher is the exact shell script, or the exact program that the build
# manifest of the verified tree declares. Verify it and the executable signatures.
cat > "$tmp/expected-launcher" <<'LAUNCHER'
#!/bin/sh
set -eu

launcher_path=$0
case "$launcher_path" in
  /*) ;;
  *) launcher_path="$PWD/$launcher_path" ;;
esac
macos_dir=${launcher_path%/*}
contents_dir=${macos_dir%/*}
export ELECTRON_FORCE_IS_PACKAGED=true
exec "$contents_dir/Resources/app/farol-backend" run-desktop-launcher "$@"
LAUNCHER
launcher="$app/Contents/MacOS/Farol"
[ -f "$launcher" ] && [ ! -L "$launcher" ] && [ -x "$launcher" ] || fail 'launcher does not match package contract'
native_launcher=no
if [ "$schema" = farol.github-release/2 ] || ! /usr/bin/cmp -s "$launcher" "$tmp/expected-launcher"; then
  /usr/bin/python3 -I - "$launcher" "$app/Contents/Resources/app/build-manifest.json" "$schema" <<'PY' || fail 'launcher does not match package contract'
import hashlib, json, os, re, sys, unicodedata
# The bounds of tooling/native-launcher.mjs, and of a signed file in
# tooling/signed-derivative-contract.mjs.
MAX_LAUNCHER = 32 * 1024 * 1024
MAX_SIGNED = 2 ** 31 - 1
def absolute(value):
    parts = value.split('/')
    return (value.startswith('/') and all(parts[1:-1]) and not {'.', '..'} & set(parts)
            and not any(unicodedata.category(c) == 'Cc' for c in value))
# As assertNativeToolchain of tooling/native-toolchain.mjs.
def toolchain(value):
    paths = ('developerDir', 'clang', 'ld', 'sdkRoot')
    builds = ('xcodeBuild', 'sdkBuild')
    hashes = ('clangSha256', 'ldSha256')
    return (type(value) is dict and set(value) == {*paths, *builds, *hashes}
            and all(isinstance(item, str) for item in value.values())
            and all(absolute(value[key]) for key in paths)
            and all(re.fullmatch('[0-9]+[A-Z][0-9]+[a-z]?', value[key]) for key in builds)
            and all(re.fullmatch('[a-f0-9]{64}', value[key]) for key in hashes))
# What the build declares of its launcher. Earlier releases name no toolchain.
def declaration(value):
    fields = {'path', 'size', 'sha256'}
    return (type(value) is dict and set(value) in (fields, fields | {'nativeToolchain'})
            and value['path'] == 'Contents/MacOS/Farol'
            and type(value['size']) is int and 64 <= value['size'] <= MAX_LAUNCHER
            and isinstance(value['sha256'], str) and bool(re.fullmatch('[a-f0-9]{64}', value['sha256']))
            and ('nativeToolchain' not in value or toolchain(value['nativeToolchain'])))
signed = sys.argv[3] == 'farol.github-release/2'
with open(sys.argv[1], 'rb') as stream:
    size = os.fstat(stream.fileno()).st_size
    # A signed launcher is sealed by the outer signature, so its header is enough.
    data = stream.read(16 if signed else MAX_LAUNCHER + 1)
if not 64 <= size <= (MAX_SIGNED if signed else MAX_LAUNCHER):
    sys.exit(1)
with open(sys.argv[2], encoding='utf-8') as stream:
    build = json.load(stream)
# A 64-bit arm64 Mach-O executable.
if data[:8] != bytes.fromhex('cffaedfe0c000001') or data[12:16] != bytes.fromhex('02000000'):
    sys.exit(1)
if signed:
    # The outer signature seals the signed launcher and this pre-signing record.
    sys.exit(0 if 'launcher' not in build and declaration(build.get('rawLauncher')) else 1)
declared = build.get('launcher')
# Byte for byte the declared one.
sys.exit(0 if declaration(declared) and declared['size'] == len(data)
         and declared['sha256'] == hashlib.sha256(data).hexdigest() else 1)
PY
  native_launcher=yes
  if [ "$schema" = farol.github-release/1 ]; then
    # codesign answers for the whole bundle, which has no seal to verify.
    /usr/bin/codesign --verify --strict --ignore-resources "$launcher" || fail 'launcher signature verification failed'
  fi
fi
backend="$app/Contents/Resources/app/farol-backend"
electron="$app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron"
for binary in "$backend" "$electron"; do
  [ -f "$binary" ] && [ ! -L "$binary" ] && [ -x "$binary" ] || fail 'packaged executable missing or invalid'
done
verify_component() {
  requirement="identifier \"$2\" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = \"$SIGNING_TEAM_ID\""
  /usr/bin/codesign --verify --deep --strict "-R=$requirement" "$1" || fail 'Farol failed its signature check. Download it again.'
  details=$(/usr/bin/codesign -d --verbose=4 "$1" 2>&1) || fail 'Could not read the signature.'
  printf '%s\n' "$details" | /usr/bin/grep -Eq '^CodeDirectory .*flags=0x[0-9a-f]+\(([^,]+,)*runtime(,|\))' || fail 'Farol requires the hardened runtime.'
}
verify_signed() {
  tunnel="$1/Contents/Resources/app/tunnel-client"
  [ -f "$tunnel" ] && [ ! -L "$tunnel" ] && [ -x "$tunnel" ] || fail 'The tunnel client is missing or damaged.'
  verify_component "$1" io.github.legrch.farol
  verify_component "$1/Contents/Resources/app/farol-backend" io.github.legrch.farol.backend
  verify_component "$tunnel" io.github.legrch.farol.tunnel
  runtime="$1/Contents/Frameworks/Electron Runtime.app"
  frameworks="$runtime/Contents/Frameworks"
  chromium="$frameworks/Electron Framework.framework/Versions/A"
  verify_component "$runtime" com.github.Electron
  verify_component "$chromium/Libraries/libffmpeg.dylib" libffmpeg
  verify_component "$chromium/Libraries/libvk_swiftshader.dylib" libvk_swiftshader
  verify_component "$chromium/Helpers/chrome_crashpad_handler" chrome_crashpad_handler
  verify_component "$frameworks/Squirrel.framework/Versions/A/Resources/ShipIt" ShipIt
  verify_component "$frameworks/Electron Framework.framework" com.github.Electron.framework
  verify_component "$frameworks/Mantle.framework" com.electron.mantle
  verify_component "$frameworks/ReactiveObjC.framework" com.electron.reactive
  verify_component "$frameworks/Squirrel.framework" com.github.Squirrel
  verify_component "$frameworks/Electron Helper.app" com.github.Electron.helper
  verify_component "$frameworks/Electron Helper (Renderer).app" com.github.Electron.helper
  verify_component "$frameworks/Electron Helper (GPU).app" com.github.Electron.helper
  verify_component "$frameworks/Electron Helper (Plugin).app" com.github.Electron.helper
  sparkle="$1/Contents/Frameworks/Sparkle.framework"
  verify_component "$sparkle/Versions/B/Autoupdate" Autoupdate
  verify_component "$sparkle/Versions/B/Updater.app" org.sparkle-project.Sparkle.Updater
  verify_component "$sparkle" org.sparkle-project.Sparkle
  /usr/bin/codesign --verify --check-notarization -R="notarized" "$1" || fail 'Could not confirm Apple notarization. Check your connection and try again.'
}
if [ "$schema" = farol.github-release/2 ]; then
  verify_signed "$app"
else
  /usr/bin/codesign --verify --strict "$backend" || fail 'backend signature verification failed'
  # Electron ships with a linker ad-hoc signature and no resource seal. Verify
  # its executable signature; validate_archive already checked the entire tree.
  /usr/bin/codesign --verify --strict --ignore-resources "$electron" || fail 'Electron signature verification failed'
  if signature=$(/usr/bin/codesign -d --verbose=2 "$app" 2>&1); then
    # The linker gives a Go program an ad hoc signature that names no team and
    # seals nothing. That is not a signed app; any other signature is.
    linker_only=$native_launcher
    for mark in 'flags=0x20002(adhoc,linker-signed)' 'Signature=adhoc' 'TeamIdentifier=not set' 'Sealed Resources=none'; do
      case "$signature" in *"$mark"*) ;; *) linker_only=no ;; esac
    done
    [ "$linker_only" = yes ] || fail 'outer app is signed; release package contract expects an unsigned outer app'
    printf '%s\n' 'Outer app: unsigned, native launcher; executable signatures and release tree verified (Electron has no resource seal)'
  else
    case "$signature" in
      *'code object is not signed at all'*) printf '%s\n' 'Outer app: unsigned; executable signatures and release tree verified (Electron has no resource seal)' ;;
      *) fail 'cannot determine outer app signing status' ;;
    esac
  fi
fi
if [ "$replace" = no ] && { [ -e "$installed" ] || [ -L "$installed" ]; }; then
  fail 'Farol appeared in Applications during download. No app files were changed.'
fi
check_stopped || fail 'Quit Farol with Command+Q, then run this installer again. No app files were changed.'
printf '%s\n' 'Writing Farol to disk and placing it in Applications; a slow disk can take several minutes...'
# Write beside the slot so the whole bundle can move in one rename.
stage=$(/usr/bin/mktemp -d "${installed%/*}/.farol-install.XXXXXXXX") || fail 'cannot write to Applications'
/usr/bin/ditto "$app" "$stage/Farol.app" || fail 'could not write the application; no app files were changed'
# The verified tree and its copy hold the same names, bytes and links.
/usr/bin/python3 -I - "$app" "$stage/Farol.app" <<'PY' || fail 'the written copy differs from the release; no app files were changed'
import os, stat, sys
def entries(root):
    found = {}
    pending = ['']
    while pending:
        folder = pending.pop()
        for name in os.listdir(os.path.join(root, folder)):
            path = os.path.join(folder, name)
            info = os.lstat(os.path.join(root, path))
            link = os.readlink(os.path.join(root, path)) if stat.S_ISLNK(info.st_mode) else None
            # A link has no mode of its own that anything reads.
            mode = info.st_mode if link is None else stat.S_IFLNK
            found[path] = (mode, info.st_size if stat.S_ISREG(info.st_mode) else None, link)
            if stat.S_ISDIR(info.st_mode):
                pending.append(path)
    return found
released, written = entries(sys.argv[1]), entries(sys.argv[2])
if released != written:
    sys.exit(1)
for path, (mode, _, _) in released.items():
    if stat.S_ISREG(mode):
        with open(os.path.join(sys.argv[1], path), 'rb') as a, open(os.path.join(sys.argv[2], path), 'rb') as b:
            while True:
                chunk = a.read(1024 * 1024)
                if chunk != b.read(1024 * 1024):
                    sys.exit(1)
                if not chunk:
                    break
PY
actual=$(plist_value "$stage/Farol.app/Contents/Info.plist" CFBundleShortVersionString) || fail 'cannot read the copied version'
[ "$actual" = "$version" ] || fail 'copied version mismatch'
if [ "$schema" = farol.github-release/2 ]; then
  verify_signed "$stage/Farol.app"
else
  /usr/bin/codesign --verify --strict "$stage/Farol.app/Contents/Resources/app/farol-backend" || fail 'copied backend signature verification failed'
  /usr/bin/codesign --verify --strict --ignore-resources "$stage/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron" || fail 'copied Electron signature verification failed'
fi
# The rename moves the whole copy or nothing, so where the copy lies now tells
# what happened, also when the helper ended without an answer.
not_placed() {
  [ -d "$stage/Farol.app" ] && fail 'could not place Farol in Applications; no app files were changed'
  fail 'Farol was placed in Applications, but the installer lost the answer; open it from Applications'
}
place() {
  /usr/bin/python3 -I - "$stage/Farol.app" "$installed" <<'PY' || not_placed
import ctypes, os, sys
library = ctypes.CDLL(None, use_errno=True)
# RENAME_EXCL: refuse, rather than replace, whatever holds the name by now.
if library.renamex_np(os.fsencode(sys.argv[1]), os.fsencode(sys.argv[2]), 0x4) != 0:
    print(os.strerror(ctypes.get_errno()), file=sys.stderr)
    sys.exit(1)
PY
}
launch_failed() {
  if [ "$replace" = yes ]; then
    if running; then
      fail 'Could not confirm the start of the new Farol. Farol is running.'
    else
      [ "$?" -eq 1 ] || fail 'Could not confirm that Farol is stopped.'
    fi
    exchange restore
  fi
  fail "Farol is installed, but $1. If Farol is not open, open it from Applications. If it still does not open, quit Farol if it is running, delete it from Applications and run the command again."
}
# The helper can lose its answer. Only the two directory identities tell us
# whether the exchange took effect. Protect the stage even across signals.
exchange() {
  keep_stage=yes
  /usr/bin/python3 -I - "$installed" "$stage/Farol.app" "$tmp/original" "$1" <<'PY' || :
import ctypes, json, os, stat, sys
slot, staged, record, direction = sys.argv[1:]
library = ctypes.CDLL(None, use_errno=True)
with open(record) as stream:
    device, inode, changed, _, _, _ = json.load(stream)
current = os.lstat(slot)
copy = os.lstat(staged)
if not stat.S_ISDIR(current.st_mode) or not stat.S_ISDIR(copy.st_mode):
    sys.exit(1)
if direction == 'replace':
    with open(record + '.copy', 'x') as stream:
        json.dump([copy.st_dev, copy.st_ino], stream)
    if (current.st_dev, current.st_ino, current.st_ctime_ns) != (device, inode, changed):
        sys.exit(1)
else:
    with open(record + '.copy') as stream:
        new = json.load(stream)
    if [current.st_dev, current.st_ino] != new or (copy.st_dev, copy.st_ino) != (device, inode):
        sys.exit(1)
# RENAME_SWAP exchanges both names atomically.
if library.renamex_np(os.fsencode(staged), os.fsencode(slot), 0x2) != 0:
    sys.exit(1)
PY
  check_position "$1"
}
check_position() {
  position=$(/usr/bin/python3 -I - "$installed" "$stage/Farol.app" "$tmp/original" <<'PY'
import json, os, stat, sys
slot, staged, record = sys.argv[1:]
def identity(path):
    info = os.lstat(path)
    if not stat.S_ISDIR(info.st_mode):
        sys.exit(1)
    return [info.st_dev, info.st_ino]
with open(record) as stream:
    old = json.load(stream)[:2]
with open(record + '.copy') as stream:
    new = json.load(stream)
pair = identity(slot), identity(staged)
if pair == (old, new):
    print('original')
elif pair == (new, old):
    print('replacement')
else:
    sys.exit(1)
PY
  ) || fail 'Could not confirm the location of both copies of Farol.'
  if [ "$1" = launched ]; then
    [ "$position" = replacement ] || fail 'Could not confirm the location of both copies of Farol.'
  elif [ "$position" = original ]; then
    keep_stage=no
    [ "$1" = restore ] || fail 'Could not replace Farol in Applications. No app files were changed.'
    fail 'The new Farol did not open. The earlier Farol is back in Applications.'
  elif [ "$1" = restore ]; then
    fail 'The earlier Farol could not be restored.'
  fi
}
if [ "$replace" = yes ]; then
  observe_installed "$tmp/current" >/dev/null && /usr/bin/cmp -s "$tmp/original" "$tmp/current" ||
    fail 'The Farol in Applications changed during the installation. No app files were changed.'
fi
check_stopped || fail 'Farol started during the installation; no app files were changed'
if [ "$replace" = yes ]; then
  exchange replace
else
  place
fi
/usr/bin/open "$installed" || launch_failed 'it did not open'
running started || launch_failed 'the start could not be confirmed'
if [ "$replace" = yes ]; then
  check_position launched
  keep_stage=no
  printf 'Replaced and opened: Farol %s\n' "$actual"
else
  printf 'Installed and opened: Farol %s\n' "$actual"
fi
