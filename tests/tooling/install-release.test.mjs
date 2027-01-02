import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  lstatSync,
  symlinkSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { afterAll, beforeAll, describe, test, vi } from "vitest";

import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  INNER_COMPONENTS,
  LAST_UNSIGNED_RELEASE,
  OUTER_COMPONENT,
  SIGNING_TEAM_ID,
  designatedRequirement,
} from "../../tooling/signing-policy.mjs";
import { assertLauncherDeclaration } from "../../tooling/native-launcher.mjs";
import { verifyReleaseAssets } from "../../tooling/verify-release-assets.mjs";
import {
  VERSION,
  producedRelease,
  signedPackage,
} from "../support/produced-release.mjs";

// The package producer reads one value of the vendor's plist with PlistBuddy.
vi.mock("../../tooling/runtime-contract.mjs", async (importOriginal) => ({
  ...(await importOriginal()),
  plistValue: () => "12.0",
}));

const testTeam = "ABCDE12345";
const script = fileURLToPath(
  new URL("../../scripts/install.sh", import.meta.url),
);
test("the old install-release URL and short install URL serve identical installers", () => {
  const oldScript = fileURLToPath(
    new URL("../../scripts/install-release.sh", import.meta.url),
  );
  assert.equal(readFileSync(script, "utf8"), readFileSync(oldScript, "utf8"));
});
test("installer never removes the active app", () => {
  const source = readFileSync(script, "utf8");
  assert.doesNotMatch(source, /\/bin\/rm\s+-rf\s+"\$installed"/);
  assert.doesNotMatch(source, /\/usr\/bin\/ditto\s+"\$app"\s+"\$installed"/);
  // A first installation still refuses a taken name.
  assert.match(source, /renamex_np\([^\n]*0x4\)/);
});
// Writing the tree out can take minutes on a slow disk, with nothing to show.
test("installer says what it does before the placement", () => {
  assert.match(
    readFileSync(script, "utf8"),
    /printf '%s\\n' 'Writing Farol to disk[^\n]*'\n(?:#[^\n]*\n)*stage=/,
  );
});
const python = "/usr/bin/python3";
const fixtureCode = String.raw`
import hashlib, json, os, pathlib, plistlib, stat, struct, sys, zipfile
root, scenario, identity_json = sys.argv[1:]
app = pathlib.Path(root) / 'reference/Farol.app'
launcher = """#!/bin/sh
set -eu

launcher_path=$0
case "$launcher_path" in
  /*) ;;
  *) launcher_path="$PWD/$launcher_path" ;;
esac
macos_dir=${"$"}{launcher_path%/*}
contents_dir=${"$"}{macos_dir%/*}
export ELECTRON_FORCE_IS_PACKAGED=true
exec "$contents_dir/Resources/app/farol-backend" run-desktop-launcher "$@"
"""
for name, content, mode in [
    ('Contents/MacOS/Farol', launcher, 0o755),
    ('Contents/Resources/app/farol-backend', 'backend', 0o700),
    ('Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron', 'runtime', 0o755),
    ('Contents/Frameworks/Versions/A/library', 'library', 0o644),
]:
    target = app / name
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text(content)
    target.chmod(mode)
if scenario.startswith('signed'):
    (app / 'Contents/Resources/app/tunnel-client').write_text('tunnel')
    (app / 'Contents/Resources/app/tunnel-client').chmod(0o755)
    identity = json.loads(identity_json)
    (app / 'Contents/Info.plist').write_bytes(plistlib.dumps({
        'CFBundleVersion': '124' if scenario == 'signed-plist' else identity['buildVersion'],
    }))
    build = {key: identity[key] for key in ('product', 'bundleId', 'version', 'builtAt', 'buildId', 'sourceCommit', 'sourceTreeDigest')}
    build.update(schema=4, sourceMode='head-exact', dirty=False, inputExact=True)
    if scenario == 'signed-embedded': build['sourceCommit'] = 'c' * 40
    if scenario == 'signed-invalid-id':
        identity['buildId'] = build['buildId'] = 'd' * 64
    build['core'] = {'build': {
        'buildId': identity['buildId'], 'sourceSHA': identity['sourceCommit'],
        'sourceTreeDigest': identity['sourceTreeDigest'],
        'platform': {'goos': 'darwin', 'goarch': 'arm64'},
    }}
    if scenario == 'signed-core': build['core']['build']['sourceSHA'] = 'c' * 40
    (app / 'Contents/Resources/app/build-identity.json').write_text(json.dumps(identity))
if scenario.startswith(('native', 'signed')) and scenario != 'signed-script':
    program = bytes.fromhex('cffaedfe0c00000100000000') + b'\x02' + bytes(115)
    (app / 'Contents/MacOS/Farol').write_bytes(program)
    declared = {'path': 'Contents/MacOS/Farol', 'size': len(program),
                'sha256': hashlib.sha256(program).hexdigest()}
    if scenario == 'native-oversized':
        # The declaration covers the first bytes, which is all a bounded read sees.
        prefix = program + bytes(32 * 1024 * 1024 + 1 - len(program))
        (app / 'Contents/MacOS/Farol').write_bytes(prefix + b'more')
        declared.update(size=len(prefix), sha256=hashlib.sha256(prefix).hexdigest())
    if scenario == 'native-undeclared': declared['sha256'] = '0' * 64
    if scenario.startswith('signed'):
        declared['sha256'] = 'b' * 64
        build['rawLauncher'] = declared
    else:
        build = {'launcher': declared}
if scenario.startswith(('native', 'signed')):
    (app / 'Contents/Resources/app/build-manifest.json').write_text(json.dumps(build))
os.symlink('A', app / 'Contents/Frameworks/Versions/Current')
version = '1.2.3'
name = 'Farol-' + version + '-darwin-arm64.zip'
archive = os.path.join(root, name)
with zipfile.ZipFile(archive, 'w') as z:
    def file(name, content, mode=0o100644):
        i = zipfile.ZipInfo(name)
        i.create_system = 3
        i.external_attr = mode << 16
        z.writestr(i, content)
    file('Farol.app/', '', stat.S_IFDIR | 0o755)
    file('artifact.json', '{}')
    for path in sorted(app.rglob('*')):
        name_in_zip = 'Farol.app/' + path.relative_to(app).as_posix()
        info = path.lstat()
        if path.is_symlink(): file(name_in_zip, os.readlink(path), info.st_mode)
        elif path.is_dir(): file(name_in_zip + '/', '', info.st_mode)
        else: file(name_in_zip, path.read_bytes(), info.st_mode)
    if scenario == 'traversal': file('Farol.app/../../escape', 'bad')
    if scenario == 'absolute': file('/Farol.app/evil', 'bad')
    if scenario == 'escape-link': file('Farol.app/Contents/escape', '../../outside', stat.S_IFLNK | 0o777)
    if scenario == 'chain-escape':
        file('Farol.app/Contents/link1', 'link2', stat.S_IFLNK | 0o777)
        file('Farol.app/Contents/link2', '../../outside', stat.S_IFLNK | 0o777)
    if scenario == 'under-link': file('Farol.app/Contents/Frameworks/Versions/Current/evil', 'bad')
    if scenario == 'duplicate': file('Farol.app/Contents/MacOS/Farol', 'duplicate')
    if scenario == 'extra-file': file('Farol.app/extra', 'tampered')
data = bytearray(open(archive, 'rb').read())
if scenario == 'expanded-limit':
    central = data.find(b'PK\x01\x02')
    assert central >= 0
    struct.pack_into('<I', data, central + 24, 1_073_741_825)
    open(archive, 'wb').write(data)
hash = hashlib.sha256(data).hexdigest()
manifest = dict(schema='farol.github-release/1', repository='legrch/farol', version=version,
                platform='darwin', arch='arm64', archiveName=name, archiveSha256=hash, archiveSize=len(data),
                buildId='a' * 64)
if scenario == 'wrong-version': manifest['version'] = '1.2.4'
if scenario == 'wrong-repository': manifest['repository'] = 'other/farol'
if scenario == 'wrong-name': manifest['archiveName'] = 'other.zip'
if scenario == 'wrong-size': manifest['archiveSize'] += 1
if scenario == 'oversized-archive': manifest['archiveSize'] = 2_147_483_649
if scenario == 'wrong-hash': manifest['archiveSha256'] = '0' * 64
open(os.path.join(root, 'farol-release.json'), 'w').write(json.dumps(manifest))
open(os.path.join(root, 'SHA256SUMS'), 'w').write(('0' * 64 if scenario == 'wrong-sums' else hash) + '  ' + name + '\n')
`;
const mismatches = {
  buildId: "c".repeat(64),
  sourceCommit: "c".repeat(40),
  sourceTreeDigest: "c".repeat(64),
  buildVersion: "124",
  channel: "owner-beta",
};
// The fixture is version 1.2.3 with build 123. Each floor leaves one number of it
// at or below the last unsigned release.
const floors = {
  "signed-same-version": { LAST_UNSIGNED_VERSION: "1.2.3" },
  "signed-lower-version": { LAST_UNSIGNED_VERSION: "1.2.10" },
  "signed-same-build": { LAST_UNSIGNED_BUILD: "123" },
  "signed-lower-build": { LAST_UNSIGNED_BUILD: "1000" },
};
function prepare(root, scenario) {
  const identity = createBuildIdentity({
    version: "1.2.3",
    updateChannel: "github-stable",
    buildVersion: "123",
    builtAt: "2026-12-01T00:00:00.000Z",
    sourceCommit: "a".repeat(40),
    sourceTreeDigest: "b".repeat(64),
    sourceDirty: false,
  });
  const setup = spawnSync(
    python,
    ["-c", fixtureCode, root, scenario, JSON.stringify(identity)],
    {
      encoding: "utf8",
    },
  );
  assert.equal(setup.status, 0, setup.stderr);
  const digestModule = pathToFileURL(
    fileURLToPath(
      new URL("../../tooling/artifact-digest.mjs", import.meta.url),
    ),
  ).href;
  const digest = spawnSync(
    process.execPath,
    [
      "--input-type=module",
      "-e",
      `import { treeDigest } from ${JSON.stringify(digestModule)}; console.log(await treeDigest(process.argv[1]));`,
      path.join(root, "reference/Farol.app"),
    ],
    { encoding: "utf8" },
  );
  assert.equal(digest.status, 0, digest.stderr);
  const manifestPath = path.join(root, "farol-release.json");
  const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
  if (scenario !== "missing-artifact")
    manifest.artifactSha256 =
      scenario === "wrong-artifact" ? "0".repeat(64) : digest.stdout.trim();
  if (scenario === "claims-signed")
    Object.assign(manifest, {
      signing: "developer-id",
      notarized: true,
      teamId: testTeam,
    });
  if (scenario.startsWith("signed")) {
    Object.assign(manifest, {
      schema: "farol.github-release/2",
      signing: "developer-id",
      notarized: true,
      teamId: testTeam,
      buildId:
        scenario === "signed-invalid-id" ? "d".repeat(64) : identity.buildId,
      sourceCommit: identity.sourceCommit,
      sourceDirty: identity.sourceDirty,
      product: identity.product,
      bundleId: identity.bundleId,
      channel: "stable",
      buildVersion: identity.buildVersion,
      sourceTreeDigest: identity.sourceTreeDigest,
    });
    if (scenario === "signed-team") manifest.teamId = "OTHER12345";
    if (scenario === "signed-commit") delete manifest.sourceCommit;
    if (scenario === "signed-dirty") manifest.sourceDirty = true;
    if (scenario === "signed-unsigned") manifest.signing = "unsigned";
    if (scenario === "signed-false") manifest.notarized = false;
    if (scenario.startsWith("signed-mismatch-")) {
      const field = scenario.slice("signed-mismatch-".length);
      manifest[field] = mismatches[field];
    }
  }
  writeFileSync(manifestPath, JSON.stringify(manifest));
}
function run(args, options = {}) {
  return spawnSync("/bin/sh", [script, ...args], {
    encoding: "utf8",
    ...options,
  });
}
function fixture(scenario, callback) {
  const root = mkdtempSync(path.join(os.tmpdir(), "farol-install-test-"));
  try {
    prepare(root, scenario);
    const output = path.join(root, "output");
    const result = run([
      "--validate-only",
      "1.2.3",
      path.join(root, "Farol-1.2.3-darwin-arm64.zip"),
      path.join(root, "farol-release.json"),
      path.join(root, "SHA256SUMS"),
      output,
    ]);
    callback(result, output, root);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

test("strictly rejects non-numeric versions and extra arguments before operations", () => {
  for (const args of [
    [],
    ["--replace"],
    ["--replace", "--help"],
    ["--replace", "1.2.3", "extra"],
    ["1.2.3", "--replace"],
    ["1.2"],
    ["01.2.3"],
    ["1.2.3-beta"],
    ["1.2.3;touch x"],
    ["--fresh-profile", "1.2.3"],
    ["1.2.3", "extra"],
  ]) {
    const result = run(args, {
      env: { PATH: "/nonexistent", TMPDIR: "/nonexistent" },
    });
    assert.equal(result.status, 2, `${args}: ${result.stderr}`);
    assert.match(result.stderr, /Usage:/);
  }
});

function release(version, overrides = {}) {
  return {
    tag_name: `v${version}`,
    draft: false,
    prerelease: false,
    published_at: "2026-11-05T06:50:25Z",
    assets: [
      `Farol-${version}-darwin-arm64.zip`,
      "farol-release.json",
      "SHA256SUMS",
    ].map((name) => ({ name, state: "uploaded", size: 100 })),
    ...overrides,
  };
}

test("latest selects the highest complete published stable semver, not list order", () => {
  const root = mkdtempSync(path.join(os.tmpdir(), "farol-latest-test-"));
  try {
    const listing = path.join(root, "releases.json");
    const newest = release("0.5.14");
    newest.assets.push({ name: "install.sh", state: "uploaded", size: 100 });
    writeFileSync(
      listing,
      JSON.stringify([
        release("0.5.9"),
        release("0.6.0", { prerelease: true }),
        newest,
        release("0.7.0", { draft: true }),
        release("0.4.0"),
      ]),
    );
    const result = run(["--resolve-latest", listing]);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(result.stdout.trim(), "0.5.14");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("latest fails closed for missing assets and an incomplete page", () => {
  const root = mkdtempSync(path.join(os.tmpdir(), "farol-latest-test-"));
  try {
    const listing = path.join(root, "releases.json");
    for (const releases of [
      [release("0.5.14", { assets: [] }), release("0.5.13")],
      Array.from({ length: 100 }, (_, index) => release(`0.5.${index + 1}`)),
    ]) {
      writeFileSync(listing, JSON.stringify(releases));
      const result = run(["--resolve-latest", listing]);
      assert.equal(result.status, 1);
      assert.match(result.stderr, /Latest release lookup failed/);
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("latest refuses malformed classification instead of selecting an older release", () => {
  const root = mkdtempSync(path.join(os.tmpdir(), "farol-latest-test-"));
  try {
    const listing = path.join(root, "releases.json");
    for (const malformed of [
      { prerelease: undefined },
      { draft: undefined },
      { published_at: null },
    ]) {
      const candidate = release("0.5.14", malformed);
      writeFileSync(listing, JSON.stringify([candidate, release("0.5.13")]));
      const result = run(["--resolve-latest", listing]);
      assert.equal(result.status, 1);
      assert.match(result.stderr, /Latest release lookup failed/);
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("latest does not downgrade an installed stable version", () => {
  for (const [installed, selected, allowed] of [
    ["0.6.0", "0.5.14", false],
    ["0.5.14", "0.5.14", true],
    ["0.5.13", "0.5.14", true],
    ["0.5.14-owner.beta.1", "0.5.14", false],
  ]) {
    const result = run(["--check-latest-version", installed, selected]);
    assert.equal(result.status, allowed ? 0 : 1);
  }
});

test("valid release extracts executable and safe framework symlink", () => {
  fixture("valid", (result, output) => {
    assert.equal(result.status, 0, result.stderr);
    assert.match(
      readFileSync(path.join(output, "Farol.app/Contents/MacOS/Farol"), "utf8"),
      /run-desktop-launcher/,
    );
    assert.equal(
      readFileSync(
        path.join(
          output,
          "Farol.app/Contents/Frameworks/Versions/Current/library",
        ),
        "utf8",
      ),
      "library",
    );
  });
});

for (const scenario of [
  "wrong-version",
  "wrong-repository",
  "wrong-name",
  "wrong-size",
  "wrong-hash",
  "wrong-sums",
  "missing-artifact",
  "wrong-artifact",
  "extra-file",
  "traversal",
  "absolute",
  "escape-link",
  "chain-escape",
  "under-link",
  "duplicate",
]) {
  test(`rejects ${scenario}`, () =>
    fixture(scenario, (result, output, root) => {
      assert.notEqual(result.status, 0, result.stdout);
      assert.match(result.stderr, /Release validation failed/);
      assert.throws(() => readFileSync(path.join(root, "escape")));
    }));
}

for (const [scenario, message] of [
  ["expanded-limit", /ZIP resource limit exceeded/],
  ["oversized-archive", /invalid archive size or digest/],
]) {
  test(`rejects ${scenario} before extraction`, () =>
    fixture(scenario, (result, output) => {
      assert.equal(result.status, 1);
      assert.match(result.stderr, message);
      assert.ok(!existsSync(output));
    }));
}

test("does not overwrite a caller-selected extraction directory", () => {
  fixture("valid", (_result, output, root) => {
    writeFileSync(path.join(output, "sentinel"), "keep");
    const result = run([
      "--validate-only",
      "1.2.3",
      path.join(root, "Farol-1.2.3-darwin-arm64.zip"),
      path.join(root, "farol-release.json"),
      path.join(root, "SHA256SUMS"),
      output,
    ]);
    assert.notEqual(result.status, 0);
    assert.equal(readFileSync(path.join(output, "sentinel"), "utf8"), "keep");
  });
});

// This copy has every host-effect command and installation path replaced with
// fixture-owned paths. The shipped script has no environment-based routing.
test("isolated installation orders checks, placement and launch without GUI scripting", () => {
  isolatedInstall("success", (result, root, log) => {
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /Installed and opened: Farol 1\.2\.3/);
    assert.match(
      result.stdout,
      /Outer app: unsigned; executable signatures and release tree verified/,
    );
    assert.ok(log.indexOf("codesign") < log.indexOf("ditto-stage"));
    assert.ok(!log.includes("osascript"));
    assert.deepEqual(log.match(/^(?:ditto-stage|place|open(?= ))/gm), [
      "ditto-stage",
      "place",
      "open",
    ]);
    assert.match(log, /^open-placed$/m);
    assert.match(log, /^sleep 3$/m);
    assert.ok(!readdirSync(root).some((name) => name.startsWith("release.")));
    assert.match(log, /^open \S*Farol\.app$/m);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
    assert.match(
      readFileSync(
        path.join(root, "Applications/Farol.app/Contents/MacOS/Farol"),
        "utf8",
      ),
      /run-desktop-launcher/,
    );
  });
});

test("a release that also lists and holds appcast.xml installs", () => {
  isolatedInstall("with-feed", (result, root) => {
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /Selected Farol 1\.2\.3/);
    assert.match(result.stdout, /Installed and opened: Farol 1\.2\.3/);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
  });
});

test("without the Command Line Tools the installer stops before Python", () => {
  isolatedInstall("no-command-line-tools", (result, root, log) => {
    assert.equal(result.status, 1);
    assert.equal(
      result.stderr.trim(),
      'ERROR: This command needs Apple\'s Command Line Tools. Install them with "xcode-select --install", or download Farol by hand: https://github.com/legrch/farol/releases/latest',
    );
    assert.equal(result.stdout, "");
    assert.equal(log, "");
    assert.ok(!readdirSync(root).some((name) => name.startsWith("release.")));
  });
});

test("isolated failed signature leaves the slot empty", () => {
  isolatedInstall("bad-signature", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /signature verification failed/);
    assert.ok(!existsSync(path.join(root, "Applications/Farol.app")));
    assert.ok(!log.includes("osascript"));
    assert.ok(!readdirSync(root).some((name) => name.startsWith("release.")));
  });
});

test("isolated slot taken during the copy is not replaced", () => {
  isolatedInstall("slot-taken", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /could not place Farol in Applications/);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
    assert.deepEqual(
      readdirSync(path.join(root, "Applications/Farol.app")),
      [],
    );
    assert.deepEqual(log.match(/^(?:place|open)/gm), ["place"]);
  });
});

test("isolated copy that fails its check is never placed", () => {
  isolatedInstall("bad-copy", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /copied backend signature verification failed/);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
    assert.match(log, /ditto-stage/);
    assert.doesNotMatch(log, /open/);
  });
});

for (const scenario of ["copy-altered", "copy-short", "copy-extra"])
  test(`isolated ${scenario} is never placed although its signatures hold`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.notEqual(result.status, 0);
      assert.match(result.stderr, /written copy differs from the release/);
      assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
      assert.doesNotMatch(log, /open/);
    });
  });

test("isolated placement whose answer was lost is not told as untouched", () => {
  isolatedInstall("answer-lost", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Farol was placed in Applications/);
    assert.doesNotMatch(result.stderr, /no app files were changed/);
    assert.deepEqual(log.match(/^(?:place|open)/gm), ["place"]);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
  });
});

test("isolated failed copy leaves nothing in Applications", () => {
  isolatedInstall("copy-failed", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /could not write the application/);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
    assert.doesNotMatch(log, /open/);
  });
});

function checkRecovery(message) {
  assert.match(
    message,
    /If Farol is not open, open it from Applications\. If it still does not open, quit Farol if it is running, delete it from Applications and run the command again\./,
  );
  assert.doesNotMatch(message, /data|profile/i);
}

test("only a failed open says Farol did not open and keeps the installed app", () => {
  isolatedInstall("bad-launch", (result, root) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Farol is installed, but it did not open/);
    checkRecovery(result.stderr);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
  });
});

for (const scenario of [
  "dev",
  "cursor-farol",
  "other-checkout",
  "vanished-after-quit",
  "first-electron",
]) {
  test(`isolated ${scenario} process is handled without touching unrelated apps`, () => {
    isolatedInstall(scenario, (result, _root, log) => {
      assert.equal(result.status, 0, result.stderr);
      assert.doesNotMatch(result.stderr, /Traceback|Process inspection failed/);
      assert.doesNotMatch(log, /osascript/);
      assert.match(log, /^open /m);
    });
  });
}

for (const scenario of [
  "process-title",
  "short-launcher",
  "private-only",
  "snapshot",
  "public-with-private-sidecars",
  "helper",
]) {
  test(`isolated ${scenario} process refuses placement before launch`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.notEqual(result.status, 0);
      assert.match(result.stderr, /Quit Farol with Command\+Q/);
      assert.ok(!existsSync(path.join(root, "Applications/Farol.app")));
      assert.match(log, new RegExp(`preinstall-process-${scenario}`));
      assert.doesNotMatch(log, /ditto-stage|open|signal-/);
    });
  });
}

for (const scenario of [
  "ps-failure",
  "unknown",
  "other-farol-app",
  "other-private-launch",
  "private-and-public",
  "stubborn",
  "escalate",
  "quit-failure",
  "backend-remains",
  "bad-tree",
  "unexpected-descendant",
  "inspection-error",
  "live-unreadable",
  "permission-denied",
  "wrong-main-title",
]) {
  test(`isolated ${scenario} preserves the empty slot and cleans pre-effect files`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.notEqual(result.status, 0);
      assert.ok(!existsSync(path.join(root, "Applications/Farol.app")));
      assert.doesNotMatch(log, /ditto-stage|open/);
      assert.ok(!readdirSync(root).some((name) => name.startsWith("release.")));
    });
  });
}

test("isolated stuck application is refused without termination or replacement", () => {
  isolatedInstall("escalate", (result, _root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Quit Farol with Command\+Q/);
    assert.doesNotMatch(log, /signal-|ditto-stage|open/);
  });
});

test("isolated installation takes the native launcher that the build declares", () => {
  isolatedInstall("native", (result) => {
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /Outer app: unsigned, native launcher;/);
    assert.match(result.stdout, /Installed and opened: Farol 1\.2\.3/);
  });
});

for (const [scenario, message] of [
  ["native-undeclared", /launcher does not match package contract/],
  ["native-oversized", /launcher does not match package contract/],
  ["native-signed", /expects an unsigned outer app/],
]) {
  test(`isolated ${scenario} launcher is refused before placement`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.notEqual(result.status, 0);
      assert.match(result.stderr, message);
      assert.ok(!existsSync(path.join(root, "Applications/Farol.app")));
      assert.doesNotMatch(log, /ditto-stage|open/);
    });
  });
}

test("isolated occupied slot is refused before download or replacement", () => {
  isolatedInstall("occupied", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.equal(
      result.stderr.trim(),
      "ERROR: Farol is already installed. To replace it, quit Farol and run this command with --replace before the version; your data stays.",
    );
    assert.equal(
      readFileSync(path.join(root, "Applications/Farol.app/old"), "utf8"),
      "old",
    );
    assert.equal(log, "");
  });
});

test("the installer pins the release team's identity", () => {
  assert.equal(
    readFileSync(script, "utf8").match(/^SIGNING_TEAM_ID='([^']*)'$/m)?.[1],
    SIGNING_TEAM_ID,
  );
});

test(
  "signed releases check both copies against the pinned requirements",
  { timeout: 15000 },
  () => {
    isolatedInstall("signed", (result, _root, log) => {
      assert.equal(result.status, 0, result.stderr);
      const calls = log
        .split("\n")
        .filter((line) => line.startsWith("verify "))
        .map((line) => JSON.parse(line.slice(7)));
      const components = [OUTER_COMPONENT, ...INNER_COMPONENTS];
      assert.equal(calls.length, 2 * (components.length + 1), log);
      for (const component of components) {
        const suffix =
          component === OUTER_COMPONENT
            ? "/Farol.app"
            : "/Farol.app/" + component.path;
        const checks = calls.filter(
          (args) =>
            args.at(-1).endsWith(suffix) &&
            args.includes(
              "-R=" + designatedRequirement(component.identifier, testTeam),
            ),
        );
        assert.equal(checks.length, 2, log);
        assert.ok(
          checks.every(
            (args) =>
              args.includes("--verify") &&
              args.includes("--strict") &&
              args.includes("--deep"),
          ),
        );
        assert.match(checks[0].at(-1), /extracted/);
        assert.match(checks[1].at(-1), /\.farol-install\./);
      }
      const tickets = calls.filter((args) =>
        args.includes("--check-notarization"),
      );
      assert.equal(tickets.length, 2);
      assert.ok(tickets.every((args) => args.includes("-R=notarized")));
      assert.match(tickets[0].at(-1), /extracted/);
      assert.match(tickets[1].at(-1), /\.farol-install\./);
      assert.match(result.stdout, /Installed and opened/);
    });
  },
);

test("a failed nested renderer signature stops installation", () => {
  isolatedInstall("signed-helper", (result, root, log) => {
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /failed its signature check/);
    assert.match(log, /Electron Helper \(Renderer\)\.app/);
    assert.doesNotMatch(log, /ditto-stage|^open /m);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
  });
});

for (const scenario of [
  ...Object.keys(mismatches).map((field) => "signed-mismatch-" + field),
  "signed-embedded",
  "signed-core",
  "signed-invalid-id",
  "signed-plist",
]) {
  test(`refuses ${scenario} before signature checks`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.equal(result.status, 1);
      assert.match(
        result.stderr,
        /Release validation failed: (invalid signed build ID|signed release .* mismatch)/,
      );
      assert.equal(log, "");
      assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
    });
  });
}

for (const scenario of Object.keys(floors)) {
  test(`refuses ${scenario} as the last unsigned release`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.equal(result.status, 1);
      assert.match(
        result.stderr,
        /signed release is not above the last unsigned release/,
      );
      assert.equal(log, "");
      assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
    });
  });
}

test("the installer names the pinned last unsigned release and team", () => {
  const source = readFileSync(script, "utf8");
  const named = (name) => new RegExp(`^${name}='(.*)'$`, "m").exec(source)?.[1];
  assert.deepEqual(
    {
      version: named("LAST_UNSIGNED_VERSION"),
      buildVersion: named("LAST_UNSIGNED_BUILD"),
    },
    LAST_UNSIGNED_RELEASE,
  );
  assert.equal(named("SIGNING_TEAM_ID"), SIGNING_TEAM_ID);
});

for (const scenario of [
  "claims-signed",
  "signed-empty",
  "signed-team",
  "signed-commit",
  "signed-dirty",
  "signed-unsigned",
  "signed-false",
  "signed-script",
  "signed-adhoc",
  "signed-unticketed",
  "signed-copy",
  "signed-altered",
]) {
  test(`refuses ${scenario} before placement`, () => {
    isolatedInstall(scenario, (result, root, log) => {
      assert.notEqual(result.status, 0);
      if (scenario === "claims-signed")
        assert.match(result.stderr, /unsigned release manifest mismatch/);
      if (scenario === "signed-empty") assert.match(result.stderr, /team/i);
      if (scenario === "signed-copy" || scenario === "signed-altered")
        assert.match(log, /ditto-stage/);
      assert.deepEqual(readdirSync(path.join(root, "Applications")), []);
      assert.doesNotMatch(log, /^open /m);
    });
  });
}

for (const scenario of [
  "never-starts",
  "dies",
  "replaced",
  "backend-only",
  "unreadable-after-open",
  "unreadable-recheck",
]) {
  test(
    `reports the installed app when Farol ${scenario}`,
    { timeout: 15000 },
    () => {
      isolatedInstall(scenario, (result, root, log) => {
        assert.notEqual(result.status, 0);
        assert.doesNotMatch(result.stdout, /Installed and opened/);
        assert.match(
          result.stderr,
          /Farol is installed, but the start could not be confirmed/,
        );
        checkRecovery(result.stderr);
        assert.doesNotMatch(result.stderr, /did not open/);
        assert.equal(log.match(/^open /gm)?.length, 1);
        if (scenario === "never-starts" || scenario === "backend-only")
          assert.equal(log.match(/^sleep 1$/gm)?.length, 30);
        else if (scenario !== "unreadable-after-open")
          assert.match(log, /^sleep 3$/m);
        assert.ok(existsSync(path.join(root, "Applications/Farol.app")));
      });
    },
  );
}

test(
  "Electron first appears in the final snapshot and stays for three seconds",
  { timeout: 15000 },
  () => {
    isolatedInstall("last-snapshot", (result, _root, log) => {
      assert.equal(result.status, 0, result.stderr);
      assert.equal(log.match(/^sleep 1$/gm)?.length, 30);
      assert.match(log, /^sleep 3$/m);
      assert.match(result.stdout, /Installed and opened/);
    });
  },
);

function installedCopy(root) {
  const app = path.join(root, "Applications/Farol.app");
  if (!existsSync(app)) return null;
  const info = lstatSync(app);
  return {
    inode: info.ino,
    link: info.isSymbolicLink(),
    marker: readFileSync(path.join(app, "old"), "utf8"),
    plist: readFileSync(path.join(app, "Contents/Info.plist")),
  };
}

function replace(scenario, callback, fields = {}) {
  isolatedInstall(scenario, callback, fields);
}

const unknownApp =
  "The Farol in Applications could not be recognized. No app files were changed.";
const unreadableSignature =
  "The signature of the Farol in Applications could not be read. No app files were changed.";
const changedApp =
  "The Farol in Applications changed during the installation. No app files were changed.";
const newerApp =
  "The Farol in Applications is newer than this release. No app files were changed.";
for (const [scenario, message, fields] of [
  [
    "empty",
    "Farol is not in Applications. Run this command without --replace.",
  ],
  ["link", unknownApp],
  ["broken", unknownApp],
  ["foreign", unknownApp, { CFBundleIdentifier: "another.app" }],
  ["invalid-version", unknownApp, { CFBundleShortVersionString: "1.2" }],
  ["invalid-build", unknownApp, { CFBundleVersion: "123a" }],
  ["helper", "Quit Farol with Command+Q"],
  ["short-electron", "Quit Farol with Command+Q"],
  ["unreadable-electron", "cannot inspect process table"],
  ["signature-error", unreadableSignature],
  ["signature-empty", unreadableSignature],
  ["signature-strange", unreadableSignature],
  ["signature-contradicts", unreadableSignature],
  ["signature-half", unreadableSignature],
  ["changed-signature", changedApp],
  [
    "older-build",
    newerApp,
    { CFBundleShortVersionString: "1.2.2", CFBundleVersion: "124" },
  ],
  [
    "older-version",
    newerApp,
    { CFBundleShortVersionString: "1.2.10", CFBundleVersion: "99" },
  ],
  [
    "team",
    "The Farol in Applications is signed and this release is not. No app files were changed.",
  ],
  [
    "refused",
    "Could not replace Farol in Applications. No app files were changed.",
  ],
  ["started-during-copy", "Farol started during the installation"],
  ["started-during-inspection", "Farol started during the installation"],
]) {
  test(`replacement refuses ${scenario} and preserves the slot`, () => {
    replace(
      scenario,
      (result, root, log, before) => {
        assert.equal(result.status, 1, result.stderr);
        assert.ok(result.stderr.includes(message), result.stderr);
        assert.deepEqual(installedCopy(root), before);
        assert.deepEqual(
          readdirSync(path.join(root, "Applications")),
          before ? ["Farol.app"] : [],
        );
        if (
          message === unknownApp ||
          scenario === "empty" ||
          scenario === "helper"
        ) {
          assert.doesNotMatch(result.stdout, /Downloading|Finding/);
          assert.doesNotMatch(log, /download/);
        }
        assert.equal(
          log.match(/^exchange$/gm)?.length ?? 0,
          scenario === "refused" ? 1 : 0,
        );
        assert.doesNotMatch(log, /^open /m);
      },
      fields,
    );
  });
}

for (const scenario of [
  "repair",
  "upgrade",
  "exchange-lost",
  "no-team",
  "other-electron",
]) {
  test(`replacement opens the verified copy after one exchange for ${scenario}`, () => {
    replace(
      scenario,
      (result, root, log) => {
        assert.equal(result.status, 0, result.stderr);
        assert.match(result.stdout, /Replaced and opened: Farol 1\.2\.3/);
        assert.deepEqual(log.match(/^(?:exchange|open-placed)$/gm), [
          "exchange",
          "open-placed",
        ]);
        assert.deepEqual(readdirSync(path.join(root, "Applications")), [
          "Farol.app",
        ]);
        const app = path.join(root, "Applications/Farol.app");
        assert.ok(!existsSync(path.join(app, "old")));
        assert.match(
          readFileSync(path.join(app, "Contents/MacOS/Farol"), "utf8"),
          /run-desktop-launcher/,
        );
      },
      scenario === "upgrade"
        ? { CFBundleShortVersionString: "1.1.12", CFBundleVersion: "99" }
        : {},
    );
  });
}

test("a build change inside the same directory stops replacement", () => {
  replace("changed-build", (result, root, log, before) => {
    assert.equal(result.status, 1);
    assert.ok(result.stderr.includes(changedApp), result.stderr);
    assert.doesNotMatch(log, /exchange|open/);
    const after = installedCopy(root);
    assert.equal(after.inode, before.inode);
    assert.match(after.plist.toString(), /<string>124<\/string>/);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
  });
});

test("a directory substituted during the copy stays in Applications", () => {
  replace("changed-slot", (result, root, log) => {
    assert.equal(result.status, 1);
    assert.doesNotMatch(log, /exchange|open/);
    assert.equal(
      readFileSync(path.join(root, "Applications/Farol.app/other"), "utf8"),
      "other",
    );
    assert.equal(readFileSync(path.join(root, "original/old"), "utf8"), "old");
  });
});

test("a failed launch with Farol stopped restores the original directory", () => {
  replace("bad-launch", (result, root, log, before) => {
    assert.equal(result.status, 1);
    assert.match(
      result.stderr,
      /The new Farol did not open\. The earlier Farol is back in Applications\./,
    );
    assert.deepEqual(installedCopy(root), before);
    assert.deepEqual(readdirSync(path.join(root, "Applications")), [
      "Farol.app",
    ]);
    assert.equal(log.match(/^exchange$/gm)?.length, 2);
  });
});

for (const scenario of [
  "replaced",
  "slot-during-launch",
  "unreadable-after-open",
  "restore-refused",
  "term",
  "unclear",
]) {
  test(
    `replacement keeps both copies and names the folder for ${scenario}`,
    { timeout: 15000 },
    () => {
      replace(scenario, (result, root, log) => {
        assert.notEqual(result.status, 0);
        const apps = path.join(root, "Applications");
        const folders = readdirSync(apps).filter((name) =>
          name.startsWith(".farol-install."),
        );
        assert.equal(folders.length, 1, result.stderr);
        const stage = path.join(apps, folders[0]);
        assert.ok(result.stderr.includes(stage), result.stderr);
        assert.ok(
          existsSync(path.join(apps, "Farol.app/Contents/MacOS/Farol")),
        );
        assert.equal(
          readFileSync(
            path.join(
              stage,
              scenario === "unclear" ? "Farol.app.moved/old" : "Farol.app/old",
            ),
            "utf8",
          ),
          "old",
        );
        assert.equal(
          log.match(/^exchange$/gm)?.length,
          scenario === "restore-refused" ? 2 : 1,
        );
        if (scenario === "slot-during-launch") {
          assert.match(log, /^sleep 3$/m);
          assert.match(result.stderr, /Could not confirm the location/);
          assert.ok(
            existsSync(path.join(root, "launched/Contents/MacOS/Farol")),
          );
          assert.doesNotMatch(result.stdout, /Replaced and opened/);
        }
        if (scenario === "term" || scenario === "unclear")
          assert.doesNotMatch(log, /^open /m);
      });
    },
  );
}

// `produced` is a release directory of the producers, installed as it is.
function isolatedInstall(scenario, callback, replacement, produced) {
  const root = mkdtempSync(path.join(os.tmpdir(), "farol-install-flow-"));
  try {
    if (produced) cpSync(produced, root, { recursive: true });
    else
      prepare(
        root,
        scenario === "bad-tree"
          ? "extra-file"
          : scenario.startsWith("native") ||
              scenario.startsWith("signed") ||
              scenario === "claims-signed"
            ? scenario
            : "valid",
      );
    const prep = spawnSync("/bin/mkdir", [
      "-p",
      path.join(
        root,
        scenario === "occupied" ? "Applications/Farol.app" : "Applications",
      ),
      path.join(root, "bin"),
    ]);
    assert.equal(prep.status, 0);
    if (scenario === "occupied")
      writeFileSync(path.join(root, "Applications/Farol.app/old"), "old");
    if (
      [
        "stubborn",
        "quit-failure",
        "backend-remains",
        "unexpected-descendant",
        "escalate",
        "private-and-public",
        "wrong-main-title",
        "process-title",
        "short-launcher",
        "private-only",
        "snapshot",
        "public-with-private-sidecars",
        "helper",
      ].includes(scenario)
    )
      writeFileSync(path.join(root, "running"), "yes");
    if (replacement && scenario !== "empty") {
      const slot = path.join(root, "Applications/Farol.app");
      const app = scenario === "link" ? path.join(root, "target") : slot;
      mkdirSync(path.join(app, "Contents"), { recursive: true });
      if (scenario === "link") symlinkSync(app, slot);
      writeFileSync(path.join(app, "old"), "old");
      const fields = {
        CFBundleIdentifier: "io.github.legrch.farol",
        CFBundleShortVersionString: "1.2.3",
        CFBundleVersion: "123",
        ...replacement,
      };
      const plist = path.join(app, "Contents/Info.plist");
      writeFileSync(
        plist,
        scenario === "broken"
          ? "broken"
          : `<?xml version="1.0"?><plist version="1.0"><dict>${Object.entries(
              fields,
            )
              .map(
                ([key, value]) => `<key>${key}</key><string>${value}</string>`,
              )
              .join("")}</dict></plist>`,
      );
    }
    const fake = String.raw`#!/usr/bin/env node
const fs = require('fs'), path = require('path');
const root = process.env.FIXTURE_ROOT, cmd = path.basename(process.argv[1]), args = process.argv.slice(2);
const log = x => fs.appendFileSync(path.join(root, 'log'), x + '\n');
if (cmd === 'uname') { console.log(args[0] === '-s' ? 'Darwin' : 'arm64'); }
else if (cmd === 'xcode-select') { process.exit(process.env.SCENARIO === 'no-command-line-tools' ? 1 : 0); }
else if (cmd === 'curl') { if (process.env.REPLACING) log('download'); const dest = args[args.indexOf('--output')+1]; fs.copyFileSync(path.join(root, path.basename(dest)), dest); }
else if (cmd === 'PlistBuddy' && process.env.SCENARIO === 'signed-produced') { const read = require('child_process').spawnSync('/usr/bin/python3', ['-I', '-c', 'import plistlib, sys\nprint(plistlib.load(open(sys.argv[1], "rb"))[sys.argv[2]])', args[2], args[1].split(':')[1]], { encoding: 'utf8' }); process.stdout.write(read.stdout); process.exit(read.status); }
else if (cmd === 'PlistBuddy') { const key = args[1]; if (key.endsWith(':CFBundleVersion')) { console.log('123'); process.exit(0); } console.log(key.includes('Identifier') ? 'io.github.legrch.farol' : key.includes('Executable') ? 'Farol' : '1.2.3'); }
else if (cmd === 'codesign' && args[0] === '-d' && args.at(-1) === path.join(root, 'Applications/Farol.app')) {
  const scenario = process.env.SCENARIO;
  if (scenario === 'started-during-inspection' && fs.existsSync(path.join(root, 'copied'))) fs.writeFileSync(path.join(root, 'running'), 'yes');
  if (scenario === 'team' || (scenario === 'changed-signature' && fs.existsSync(path.join(root, 'copied'))))
    console.error('TeamIdentifier=ABCDE12345');
  else if (scenario === 'no-team') console.error(['CodeDirectory v=20400 size=1 flags=0x20002(adhoc,linker-signed) hashes=1+0 location=embedded', 'Signature=adhoc', 'TeamIdentifier=not set', 'Sealed Resources=none'].join('\n'));
  else if (scenario === 'signature-half') console.error('TeamIdentifier=not set');
  else if (scenario === 'signature-contradicts') { console.error('TeamIdentifier=ABCDE12345\ncode object is not signed at all'); process.exit(1); }
  else if (scenario === 'signature-strange') console.error('TeamIdentifier=???');
  else if (scenario === 'signature-error') { console.error('cannot read bundle'); process.exit(1); }
  else if (scenario !== 'signature-empty') { console.error('code object is not signed at all'); process.exit(1); }
}
else if (cmd === 'codesign' && process.env.SCENARIO.startsWith('signed')) {
  const scenario = process.env.SCENARIO;
  if (args[0] === '-d') {
    if (scenario === 'signed-adhoc') process.exit(1);
    console.error('CodeDirectory v=20500 flags=0x10000(runtime)');
  } else {
    log('verify ' + JSON.stringify(args));
    if (scenario === 'signed-helper' && args.at(-1).endsWith('Electron Helper (Renderer).app')) process.exit(1);
    if (scenario === 'signed-adhoc' || (scenario === 'signed-unticketed' && args.includes('--check-notarization')) ||
        (scenario === 'signed-copy' && args.at(-1).includes('.farol-install.') && args.at(-1).endsWith('tunnel-client'))) process.exit(1);
  }
}
else if (cmd === 'codesign') { log('codesign'); if (args[0] === '-d' && process.env.SCENARIO.startsWith('native')) { console.error(process.env.SCENARIO === 'native-signed' ? 'CodeDirectory v=20500 flags=0x10000(runtime)\nTeamIdentifier=ABCDE12345\nSealed Resources version=2' : 'CodeDirectory v=20400 size=1 flags=0x20002(adhoc,linker-signed) hashes=1\nSignature=adhoc\nTeamIdentifier=not set\nSealed Resources=none'); process.exit(0); } if (args[0] === '-d') { console.error('code object is not signed at all'); process.exit(1); } if (process.env.SCENARIO === 'bad-signature' || (process.env.SCENARIO === 'bad-copy' && args.at(-1).includes('.farol-install.'))) process.exit(1); }
else if (cmd === 'ps') {
  if (process.env.SCENARIO === 'ps-failure') process.exit(1);
  if (['process-title', 'short-launcher', 'private-only', 'snapshot', 'public-with-private-sidecars', 'helper'].includes(process.env.SCENARIO)) log('preinstall-process-' + process.env.SCENARIO);
  console.log('1 0 /sbin/launchd');
  if (fs.existsSync(path.join(root, 'opened'))) {
    const first = !fs.existsSync(path.join(root, 'observed'));
    if (process.env.SCENARIO === 'unreadable-after-open' || (!first && process.env.SCENARIO === 'unreadable-recheck')) process.exit(1);
    if (process.env.SCENARIO === 'last-snapshot' && (fs.readFileSync(path.join(root, 'log'), 'utf8').match(/^sleep 1$/gm) || []).length < 30) process.exit(0);
    fs.writeFileSync(path.join(root, 'observed'), 'yes');
    const base = path.join(root, 'Applications/Farol.app');
    if (!first && process.env.SCENARIO === 'slot-during-launch') {
      fs.renameSync(base, path.join(root, 'launched'));
      fs.cpSync(path.join(root, 'launched'), base, { recursive: true });
    }
    if (process.env.SCENARIO === 'backend-only') console.log('41 1 ' + base + '/Contents/Resources/app/farol-backend');
    else if (process.env.SCENARIO !== 'never-starts' && (first || process.env.SCENARIO !== 'dies'))
      console.log((!first && process.env.SCENARIO === 'replaced' ? '51' : '42') + ' 1 ' + base + '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron');
  }
  if (fs.existsSync(path.join(root, 'running'))) {
    const app = path.join(root, 'Applications/Farol.app');
    const profile = path.join(root, 'Library/Application Support/io.github.legrch.farol/installed-updates');
    let base = ['private-and-public', 'private-only', 'helper', 'stubborn'].includes(process.env.SCENARIO) ? path.join(profile, 'a'.repeat(32), 'launch-Farol.app') : app;
    if (process.env.SCENARIO === 'snapshot') base = path.join(profile, 'installed-execution/snapshot/Farol.app');
    if (process.env.SCENARIO !== 'process-title') console.log('41 1 ' + (process.env.SCENARIO === 'short-launcher' ? 'farol-backend' : base + '/Contents/Resources/app/farol-backend'));
    const suffix = process.env.SCENARIO === 'backend-remains' ? '/Contents/Resources/app/farol-backend' : '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron';
    if (process.env.SCENARIO !== 'short-launcher') console.log('42 41 ' + (['process-title', 'wrong-main-title'].includes(process.env.SCENARIO) ? 'Farol' : base + suffix));
    if (process.env.SCENARIO === 'private-and-public') console.log('45 1 ' + app + '/Contents/Resources/app/farol-backend');
    if (process.env.SCENARIO === 'stubborn' || process.env.SCENARIO === 'helper') console.log('45 42 ' + base + '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron');
    if (['snapshot', 'public-with-private-sidecars'].includes(process.env.SCENARIO)) {
      console.log('46 42 ' + profile + '/installed-execution/snapshot/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron');
      console.log('47 46 ' + profile + '/installed-execution/snapshot/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron');
    }
  }
  if (process.env.SCENARIO === 'short-electron') console.log('42 1 Electron');
  if (process.env.SCENARIO === 'other-electron') console.log('46 1 eLeCtRoN');
  if (process.env.SCENARIO === 'first-electron' && !fs.existsSync(path.join(root, 'opened'))) console.log('43 1 Electron');
  if (process.env.SCENARIO === 'unreadable-electron') console.log('43 1 Electron');
  if (process.env.SCENARIO === 'unknown') console.log('43 1 farol-backend');
  if (['inspection-error', 'live-unreadable', 'permission-denied'].includes(process.env.SCENARIO)) console.log('43 1 farol-backend');
  if (process.env.SCENARIO === 'vanished-after-quit' && !fs.existsSync(path.join(root, 'running')) && !fs.existsSync(path.join(root, 'stale-sampled'))) {
    fs.writeFileSync(path.join(root, 'stale-sampled'), 'yes');
    console.log('43 1 farol-backend');
  }
  if (process.env.SCENARIO === 'other-farol-app') console.log('44 1 /tmp/other/Farol.app/Contents/MacOS/Electron');
  if (process.env.SCENARIO === 'other-private-launch') console.log('44 1 /Users/other/Library/Application Support/io.github.legrch.farol/installed-updates/operation/launch-Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron');
  if (process.env.SCENARIO === 'dev') console.log('44 1 /Applications/Farol Dev.app/Contents/MacOS/Farol Dev');
  if (process.env.SCENARIO === 'cursor-farol') console.log('44 1 Cursor Helper (Plugin): extension-host (user) farol [6-217]');
  if (process.env.SCENARIO === 'other-checkout') console.log('44 1 /Users/ac/code/other/farol/node_modules/electron/dist/Electron.app/Contents/MacOS/Electron');
}
else if (cmd === 'ditto') {
  log('ditto-stage');
  if (['changed-signature', 'started-during-inspection'].includes(process.env.SCENARIO)) fs.writeFileSync(path.join(root, 'copied'), 'yes');
  if (process.env.SCENARIO === 'changed-build') {
    const plist = path.join(root, 'Applications/Farol.app/Contents/Info.plist');
    fs.writeFileSync(plist, fs.readFileSync(plist, 'utf8').replace('>123<', '>124<'));
  }
  if (process.env.SCENARIO === 'changed-slot') {
    const slot = path.join(root, 'Applications/Farol.app');
    fs.renameSync(slot, path.join(root, 'original'));
    fs.mkdirSync(slot);
    fs.writeFileSync(path.join(slot, 'other'), 'other');
  }
  if (process.env.SCENARIO === 'started-during-copy') fs.writeFileSync(path.join(root, 'running'), 'yes');
  if (process.env.SCENARIO === 'copy-failed') process.exit(1);
  if (require('child_process').spawnSync('/bin/cp', ['-RPp', args[0], args[1]]).status !== 0) process.exit(1);
  const copied = path.join(args[1], 'Contents/Resources/app/farol-backend');
  if (['copy-altered', 'signed-altered'].includes(process.env.SCENARIO)) { const bytes = fs.readFileSync(copied); bytes[0] ^= 1; fs.writeFileSync(copied, bytes); }
  if (process.env.SCENARIO === 'copy-short') fs.rmSync(copied);
  if (process.env.SCENARIO === 'copy-extra') fs.writeFileSync(copied + '-extra', '');
  if (process.env.SCENARIO === 'slot-taken') fs.mkdirSync(path.join(root, 'Applications/Farol.app'));
}
else if (cmd === 'open') {
  fs.writeFileSync(path.join(root, 'opened'), 'yes');
  log('open ' + args.join(' '));
  if (fs.existsSync(path.join(args[0], 'Contents/MacOS/Farol'))) log('open-placed');
  if (['bad-launch', 'restore-refused'].includes(process.env.SCENARIO)) { if (process.env.REPLACING) fs.unlinkSync(path.join(root, 'opened')); process.exit(1); }
}
else process.exit(2);
`;
    const fakePath = path.join(root, "bin/fake");
    writeFileSync(
      fakePath,
      fake.replace("#!/usr/bin/env node", `#!${process.execPath}`),
      { mode: 0o755 },
    );
    for (const command of [
      "uname",
      "xcode-select",
      "curl",
      "PlistBuddy",
      "codesign",
      "ps",
      "ditto",
      "open",
    ]) {
      const link = spawnSync("/bin/ln", [
        "-s",
        fakePath,
        path.join(root, "bin", command),
      ]);
      assert.equal(link.status, 0);
    }
    let copy = readFileSync(script, "utf8");
    if (scenario.startsWith("signed") && !produced)
      copy = copy.replace(
        /^SIGNING_TEAM_ID='.*'$/m,
        `SIGNING_TEAM_ID='${scenario === "signed-empty" ? "" : testTeam}'`,
      );
    for (const [name, value] of Object.entries(floors[scenario] ?? {})) {
      assert.match(copy, new RegExp(`^${name}='.*'$`, "m"));
      copy = copy.replace(
        new RegExp(`^${name}='.*'$`, "m"),
        `${name}='${value}'`,
      );
    }
    // Advance a fixture clock without making a failed launch take 30 seconds.
    copy = copy.replace(
      "def confirm_launch(rows):",
      `class Clock:
    elapsed = 0
    def monotonic(self):
        return self.elapsed
    def sleep(self, seconds):
        self.elapsed += seconds
        if self.elapsed == 30:
            self.elapsed += 0.1
        with open(os.environ['FIXTURE_ROOT'] + '/log', 'a') as log:
            log.write('sleep ' + str(seconds) + '\\n')
time = Clock()
def confirm_launch(rows):`,
    );
    for (const command of [
      "uname",
      "xcode-select",
      "curl",
      "codesign",
      "ditto",
      "open",
    ])
      copy = copy.replaceAll(
        `/usr/bin/${command}`,
        path.join(root, "bin", command),
      );
    copy = copy
      .replaceAll("/usr/libexec/PlistBuddy", path.join(root, "bin/PlistBuddy"))
      .replaceAll("/bin/ps", path.join(root, "bin/ps"))
      .replaceAll(
        "/Applications/Farol.app",
        path.join(root, "Applications/Farol.app"),
      )
      .replace(
        "/tmp/farol-release.XXXXXXXX",
        path.join(root, "release.XXXXXXXX"),
      );
    if (
      [
        "vanished-after-quit",
        "inspection-error",
        "live-unreadable",
        "unreadable-electron",
        "first-electron",
        "permission-denied",
      ].includes(scenario)
    ) {
      copy = copy.replace(
        "found = False\ntry:",
        `class FakePidPath:
    def __call__(self, pid, buf, size):
        if pid == 43:
            if os.environ['SCENARIO'] == 'inspection-error':
                raise RuntimeError('fixture inspection error')
            return 0
        value = os.fsencode(installed + ('/Contents/Resources/app/farol-backend' if pid == 41 else '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron'))
        buf.value = value
        return len(value)
class FakeProc:
    def __init__(self):
        self.proc_pidpath = FakePidPath()
ctypes.CDLL = lambda *args, **kwargs: FakeProc()
original_kill = os.kill
def fake_pid_probe(pid, signal):
    if pid == 43:
        if os.environ['SCENARIO'] == 'vanished-after-quit':
            raise ProcessLookupError()
        if os.environ['SCENARIO'] == 'permission-denied':
            raise PermissionError()
        return None
    return original_kill(pid, signal)
os.kill = fake_pid_probe
found = False
try:`,
      );
    } else {
      copy = copy.replace(
        "found = False\ntry:",
        `def resolve_executable(pid):
    if pid == 41:
        if os.environ['SCENARIO'] in ('private-only', 'private-and-public', 'helper', 'stubborn'):
            return profile + '/' + 'a' * 32 + '/launch-Farol.app/Contents/Resources/app/farol-backend'
        return installed + '/Contents/Resources/app/farol-backend'
    if pid == 42:
        if os.environ['SCENARIO'] in ('wrong-main-title',):
            return '/tmp/unrelated'
        if os.environ['SCENARIO'] in ('private-only', 'private-and-public', 'helper', 'stubborn'):
            return profile + '/' + 'a' * 32 + '/launch-Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron'
        return installed + '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron'
    if pid == 45:
        if os.environ['SCENARIO'] == 'private-and-public':
            return installed + '/Contents/Resources/app/farol-backend'
        return installed + '/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron'
    if pid == 44:
        return '/Applications/Cursor.app/Contents/MacOS/Cursor'
    if pid == 46:
        return '/Applications/Other.app/Contents/MacOS/Electron'
    return '/tmp/other/farol-backend'
found = False
try:`,
      );
    }
    // Linux has the same refusing rename under another name.
    if (process.platform === "linux")
      copy = copy.replace(
        /library\.renamex_np\((.*), (.*), 0x4\)/,
        "library.renameat2(-100, $1, -100, $2, 1)",
      );
    if (replacement) {
      copy = copy
        .replace(
          "# RENAME_SWAP exchanges both names atomically.",
          `with open(os.environ['FIXTURE_ROOT'] + '/log', 'a') as log:
    log.write('exchange\\n')
if os.environ['SCENARIO'] == 'refused' or (direction == 'restore' and os.environ['SCENARIO'] == 'restore-refused'):
    sys.exit(1)`,
        )
        .replace(
          /(^if library.*0x2.*\n    sys.exit\(1\)\n)/m,
          `$1if os.environ['SCENARIO'] == 'term':
    os.kill(os.getppid(), 15)
if os.environ['SCENARIO'] == 'exchange-lost':
    os.kill(os.getpid(), 9)
if os.environ['SCENARIO'] == 'unclear':
    os.rename(staged, staged + '.moved')
`,
        );
      if (process.platform === "linux")
        copy = copy.replace(
          /library\.renamex_np\((.*), (.*), 0x2\)/,
          "library.renameat2(-100, $1, -100, $2, 2)",
        );
    }
    const placed = copy.replace(
      /^if library\.rename(?:x_np|at2)\(/m,
      (attempt) =>
        `with open(os.environ['FIXTURE_ROOT'] + '/log', 'a') as log:\n    log.write('place\\n')\n${attempt}`,
    );
    assert.notEqual(placed, copy);
    copy = placed;
    if (scenario === "answer-lost")
      copy = copy.replace(
        /(    print\(os\.strerror.*\n    sys\.exit\(1\)\n)(PY\n\}\nlaunch_failed)/,
        "$1os.kill(os.getpid(), 9)\n$2",
      );
    if (scenario === "with-feed" || produced) {
      // What a signed release lists and holds beside the three installed files.
      const listed = release(produced ? VERSION : "1.2.3");
      listed.assets.push({ name: "appcast.xml", state: "uploaded", size: 100 });
      writeFileSync(path.join(root, "releases.json"), JSON.stringify([listed]));
      if (!produced) writeFileSync(path.join(root, "appcast.xml"), "<rss/>");
    }
    const copyPath = path.join(root, "isolated-installer.sh");
    writeFileSync(copyPath, copy);
    const before = replacement ? installedCopy(root) : null;
    const result = spawnSync(
      "/bin/sh",
      [
        copyPath,
        ...(replacement ? ["--replace"] : []),
        scenario === "with-feed" || produced ? "latest" : "1.2.3",
      ],
      {
        encoding: "utf8",
        env: {
          ...process.env,
          HOME: root,
          FIXTURE_ROOT: root,
          SCENARIO: scenario,
          REPLACING: replacement ? "yes" : "",
        },
      },
    );
    let log = "";
    try {
      log = readFileSync(path.join(root, "log"), "utf8");
    } catch {}
    callback(result, root, log, before);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

describe("a signed release as the producers make it", () => {
  let root;
  let signed;
  beforeAll(async () => {
    root = realpathSync(
      mkdtempSync(path.join(os.tmpdir(), "farol-produced-release-")),
    );
    // Above 16 MiB, which the launcher may be: its producer stops at 32 MiB.
    signed = await signedPackage(root, { launcherSize: 17 * 1024 * 1024 });
  }, 60_000);
  afterAll(() => rmSync(root, { recursive: true, force: true }));

  test("is installed from its four files", { timeout: 60_000 }, async () => {
    const directory = await producedRelease(signed, path.join(root, "whole"));
    await verifyReleaseAssets(directory, {
      version: VERSION,
      head: signed.head,
      updates: signed.updates,
    });
    isolatedInstall(
      "signed-produced",
      (result, installRoot) => {
        assert.equal(result.status, 0, result.stderr);
        assert.ok(
          result.stdout.includes(`Installed and opened: Farol ${VERSION}`),
        );
        assert.deepEqual(readdirSync(path.join(installRoot, "Applications")), [
          "Farol.app",
        ]);
      },
      undefined,
      directory,
    );
  });

  test.each([
    ["a relative toolchain path", (raw) => (raw.nativeToolchain.ld = "bin/ld")],
    [
      "a toolchain path with a detour",
      (raw) => (raw.nativeToolchain.sdkRoot += "/../SDK"),
    ],
    ["a short tool digest", (raw) => (raw.nativeToolchain.ldSha256 = "a")],
    ["no toolchain build", (raw) => delete raw.nativeToolchain.xcodeBuild],
    ["an unknown toolchain field", (raw) => (raw.nativeToolchain.as = "/as")],
    ["an unknown field", (raw) => (raw.signed = true)],
    ["a size over the limit", (raw) => (raw.size = 32 * 1024 * 1024 + 1)],
    ["a size under the limit", (raw) => (raw.size = 63)],
  ])("is refused with %s", { timeout: 60_000 }, async (name, change) => {
    const directory = await producedRelease(
      signed,
      path.join(root, name.replaceAll(" ", "-")),
      (manifest) => {
        change(manifest.rawLauncher);
        // The producer's own reader refuses it too.
        assert.throws(() => assertLauncherDeclaration(manifest.rawLauncher));
      },
    );
    isolatedInstall(
      "signed-produced",
      (result, installRoot) => {
        assert.equal(result.status, 1);
        assert.match(result.stderr, /launcher does not match package contract/);
        assert.deepEqual(
          readdirSync(path.join(installRoot, "Applications")),
          [],
        );
      },
      undefined,
      directory,
    );
  });
});
