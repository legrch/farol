# Build Sparkle for Farol

Use a local clone of the [upstream repository](https://github.com/sparkle-project/Sparkle)
with the tag and Xcode build in [source.json](../../tooling/sparkle/source.json).
Choose a new output directory outside tracked source. The build reads the Git
archive of the pinned commit, so local edits in the clone have no effect.

```sh
node tooling/sparkle.mjs --source=/absolute/Sparkle --out=/absolute/patched
```

The build accepts only the unsigned framework whose v2 tree digest matches
`treeSha256` in the reviewed source pin. A new Xcode build or Sparkle tag
requires a new reviewed `treeSha256`. Compare two clean builds from different
directories after removing headers, modules and UI resources. A refused build
prints the digest it measured.

Two rules of the patch hold for every app that uses this framework. They read no
setting, because a plist on disk can change before the installer looks. The
installer replaces the app only after an install request from the updater, never
because the app ended. It replaces the app only by an atomic swap.

Check that `sparkle.json` lists the arm64 Release framework, Autoupdate and
Updater.app. Keep the receipt next to `Sparkle.framework`. Supply the directory
in an absolute JSON file with exactly these fields. The feed URL below is
the one of Farol releases. Replace the illustrative key with the canonical base64
encoding of the feed's 32-byte public Ed25519 key.

```json
{
  "feedUrl": "https://github.com/legrch/farol/releases/latest/download/appcast.xml",
  "publicEdKey": "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=",
  "framework": "/absolute/patched"
}
```

```sh
task package -- --launcher=native --updates=/absolute/updates.json
```

This uses the authenticated Go inputs at `_output/go-build-inputs.json`.
Use `--go-inputs=/absolute/inputs.json` to select another approved file.
Check the feed, key, typed settings and embedded file digests before
[signing](../reference/modules/release/signed-package.md). Omitting
`--updates` produces an ordinary unsigned app.

On a disposable Mac, run `node tests/native/update/journey.mjs --framework=/absolute/patched`
from the repository root with the output directory from the build above. Allow
five minutes for the real launcher to check local signed feeds and quit in
sixteen scenarios. The journey uses ad hoc signatures, a stand-in for Electron
and a stub backend. It prints each verdict and removes the disposable apps and
the test identifier’s caches and preferences on exit.

After preparing the signed release ZIP, [make and check the appcast](appcast.md).

## Before upgrading Sparkle

Verify the upstream tag, commit, archive SHA-256, license and Xcode build.
Review each hunk of the approval patch against the new installer and driver.
Check that a crash or exit without approval leaves Farol in place and that
a failed atomic swap stops installation. Review the build switches, offline
project edits, framework version directory, bundle IDs, links and Mach-O
inventory. Repeat the refusal tests, then verify the signed app, the ticket,
and an approved update on a disposable Mac.

[Development](README.md)
