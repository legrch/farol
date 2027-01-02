# Signed package

What a Developer ID build of Farol is, in which order it is made, and what every
reader must check. Releases are signed from 0.6.0 on. A local `task package`
build stays unsigned. One build is either unsigned or signed.

Marks: **[today]** is in the code now, **[part 2]** is still to be written in the
VM reader, **[certificate]** can be proven only
with a real certificate, Apple's notary service and a Mac.

With `--replace`, the installer refuses an unsigned release when the installed app
has a Team Identifier. It checks that both the version and the build number are
at least as high as those in the installed copy.

## Identity

| Value     | Rule                                                                                              |
| --------- | ------------------------------------------------------------------------------------------------- |
| Team ID   | `86WTRL7VG2`, pinned as `SIGNING_TEAM_ID` in `tooling/signing-policy.mjs` and in the installer.   |
| Bundle ID | `io.github.legrch.farol`, unchanged.                                                              |
| Identity  | `Developer ID Application: <name> (<Team ID>)`. Another team, or an ad hoc signature, is refused. |

The explicit designated requirement of a component with identifier `ID` and team
`TEAM` is:

```text
identifier "ID" and anchor apple generic
and certificate 1[field.1.2.840.113635.100.6.2.6]
and certificate leaf[field.1.2.840.113635.100.6.1.13]
and certificate leaf[subject.OU] = "TEAM"
```

A reader passes this text to `codesign --verify --strict -R` itself. It never takes
the team or the requirement from a manifest or from the signature that it judges.

## What is signed, inside out

Every signature has the hardened runtime and a secure timestamp. `--deep` is never
used to sign. Paths are below `Contents/`; `RT` is
`Frameworks/Electron Runtime.app/Contents`.

| Step | Component                                                                   | Identifier                            | Entitlements               |
| ---- | --------------------------------------------------------------------------- | ------------------------------------- | -------------------------- |
| 1    | `RT/Frameworks/Electron Framework.framework/Versions/A/Libraries/*`         | `libffmpeg`, `libvk_swiftshader`      | none                       |
| 1    | `RT/Frameworks/Electron Framework.framework/Versions/A/Helpers/*`           | `chrome_crashpad_handler`             | none                       |
| 1    | `RT/Frameworks/Squirrel.framework/Versions/A/Resources/ShipIt`              | `ShipIt`                              | none                       |
| 2    | `RT/Frameworks/{Electron Framework,Mantle,ReactiveObjC,Squirrel}.framework` | the vendor's bundle IDs               | none                       |
| 3    | `RT/Frameworks/Electron Helper.app`                                         | `com.github.Electron.helper`          | `allow-jit`                |
| 3    | `RT/Frameworks/Electron Helper (Renderer).app`                              | `com.github.Electron.helper`          | `allow-jit`                |
| 3    | `RT/Frameworks/Electron Helper (GPU).app`                                   | `com.github.Electron.helper`          | `allow-jit`                |
| 3    | `RT/Frameworks/Electron Helper (Plugin).app`                                | `com.github.Electron.helper`          | none                       |
| 4    | `Frameworks/Electron Runtime.app`                                           | `com.github.Electron`                 | `allow-jit`, `audio-input` |
| 5    | `Resources/app/farol-backend`                                               | `io.github.legrch.farol.backend`      | none                       |
| 5    | `Resources/app/tunnel-client`                                               | `io.github.legrch.farol.tunnel`       | none                       |
| 6    | `Frameworks/Sparkle.framework/Versions/B/Autoupdate`                        | `Autoupdate`                          | none                       |
| 6    | `Frameworks/Sparkle.framework/Versions/B/Updater.app`                       | `org.sparkle-project.Sparkle.Updater` | none                       |
| 6    | `Frameworks/Sparkle.framework`                                              | `org.sparkle-project.Sparkle`         | none                       |
| 7    | `Farol.app`, with `MacOS/Farol` as its main executable                      | `io.github.legrch.farol`              | none                       |

Why these entitlements:

- `com.apple.security.cs.allow-jit`: V8 makes executable memory. Electron's
  notarization guide asks for this one, and says that
  `allow-unsigned-executable-memory` is for Electron 11 and older and must not be
  given later. Farol has Electron 44.
- `com.apple.security.device.audio-input`: voice input in ChatGPT, only on the
  process that asks (`apps/desktop/chatgpt/surface/harden.ts`). Whether the audio helper or the
  backend, which is the process that macOS holds responsible, needs it too is
  **[certificate]**. It is added there only if voice fails without it.
- The Plugin helper gets none. Electron's defaults give it
  `disable-library-validation` for foreign libraries, and Farol loads none.
- Go programs have no JIT and load no foreign library. The camera, Bluetooth, USB,
  location and photos of Electron's defaults are not used.

The upstream tunnel client has only a linker signature, so the notary would refuse
it as it is; Farol signs it. The launcher has to be a Mach-O file: a script keeps its
signature in extended attributes, and a ZIP loses them.

## Hashes, and when each is written

| Holder                                                             | Holds                                                                         | Written      |
| ------------------------------------------------------------------ | ----------------------------------------------------------------------------- | ------------ |
| `core-artifact.json`                                               | backend                                                                       | step 6       |
| `main.cjs`, the host's compiled declarations                       | every other built entry, both signed programs, the tree of the signed runtime | step 6       |
| `build-manifest.json` `core`, `entrySha256`                        | both signed programs and every built entry, `main.cjs` included               | step 6, last |
| `build-manifest.json` `rawLauncher`                                | the launcher **before** signing                                               | step 6, last |
| `_CodeSignature/CodeResources`, sealed by the launcher's signature | every file of the bundle                                                      | step 7       |
| `signed-derivative.json` (beside the app)                          | raw and signed bytes, before the ticket                                       | step 9       |
| `artifact.json` (beside the app)                                   | the final tree                                                                | step 13      |
| `farol-release.json`, `SHA256SUMS`                                 | the final tree and the archive                                                | step 14      |

Two holders decide the order:

- `build-manifest.json` can never hold the signed launcher. That signature covers the
  seal, and the seal covers the manifest. The manifest keeps the raw digest as the
  record of the build, under the name `rawLauncher`; the signed launcher is proven by
  the outer signature.
- `main.cjs` holds compiled digests **[today]** (`tooling/build.mjs`,
  `__FAROL_GO_CORE__`, `__FAROL_GO_RESOURCES__`, and the pin of the tunnel client).
  Signing changes those programs, so step 6 replaces exactly the raw digest and size
  of the signed programs and of `core-artifact.json`. It also holds the tree digest of
  the Electron runtime, in the declaration of the shell support: the host measures the
  runtime before it starts the engine and refuses any other tree, so step 6 replaces
  this digest too, and the reader of a signed package refuses one that kept it. Putting the raw values back must
  give the raw `main.cjs` byte for byte, otherwise signing stops.

## Order

1.–4. sign Electron, 5. sign the Go programs, 6. sign Autoupdate, Updater.app
and the framework in that order and write the inner manifests, 7. sign
the app, 8. verify every signature against the policy, 9. bind the declaration, 10. ZIP for the notary, 11. submit once and wait, 12. staple and validate, 13. verify
everything again and write the final tree digest, 14. make the release archive and
the release manifest.

Stapling adds `Contents/CodeResources`. No signature covers that file, so the tree
digest is taken after it, and never before. Nothing changes the app after step 13.

`tooling/sign-package.mjs` does steps 1 to 13. Step 14 stays with
`prepare-release-archive.py` **[today]**.

**One owner.** The tool holds a lock beside its work folder from before the first look
until the end; a second call gets `SIGNING_BUSY`. Each run works in a scratch folder of
its own below `_output/signing`. The record of the submission lies beside it,
`_output/signing.notary.json`, names the scratch folder whose bytes were sent, and only
the first one is ever written, right before the submission leaves. So a run whose lock
was lost removes neither the record nor the bytes of another one, and sends nothing
after it. The record goes only when its signed package has its name. For anything else,
a refused package for example, the owner removes `_output/signing` and the record. The
folder, the record and the lock belong to one user account. The raw bytes are read once, and everything that is written comes
from that reading. The package has to be the one of the clean selected checkout, which
is asked again right before the submission. Before and after the outer signature the
whole app is compared with the raw one: only the listed programs, their seals and the
three rewritten manifests may differ. The last comparison is right before the result
gets its name. A program of the same user that writes between that comparison and the
rename, against the lock, is outside this contract.

Every call of a tool has a deadline. A call that ran out of time or never ran is no
refusal: it is called `TOOL_UNANSWERED`, and for the notary the submission stays
unknown or keeps its ID. `NOTARY_PENDING` and `NOTARY_STATUS_UNKNOWN` name the ID.

The notary gets one submission. The tool writes that it is about to submit before it
submits. A submission is named in lower case, in the record and in the package, whatever
case the notary answers in; Go reads no other. An answer that was lost is unknown: the
tool never sends again, and only asks about a submission whose ID it has. The result
has its final name only after step 13, so a half-done package cannot be taken for a signed one.

## Rehearsal

`node tooling/sign-package.mjs --identity=… --rehearse` tries the real certificate
before the app is submitted to Apple's notary service; signing still asks Apple for a
secure timestamp. It takes the same lock, reads the same unsigned package,
checks the same checkout and does steps 1 to 9. It never calls `notarytool` and takes no
notary profile. The signed app and `signed-derivative.json` go to
`_output/signing-rehearsal`, so that the app can be started.

The result is no release: it is not notarized, has no ticket and no `artifact.json`.
Remove the folder by hand after the trial; a second rehearsal stops with
`SIGNED_OUTPUT_EXISTS` while it is there. Beside a submission record the rehearsal stops
with `REHEARSAL_BESIDE_SUBMISSION` and leaves the record and its bytes as they are.

## Vendor bytes

The raw package is proven first: the Electron tree against `ELECTRON_RUNTIME`, the
tunnel client against its pin, the backend and the launcher against the build
manifest. The signed bytes are a declared derivative in the form of
[the signed-derivative declaration](../../../signed-derivative-provenance.md): the raw
digest, the signed digest and the observed signature of each component. The words
`unmodified-vendor-bundle` are only for an unsigned package. In schema 8 whatever
describes the bytes before signing is called raw: `rawArtifactSha256`,
`rawElectronTreeSha256` and `runtime.rawDistribution`, with the layout
`nested-signed-vendor-derivative`.

## Words of a signed release

| Document             | Unsigned **[today]**                                              | Signed                                                                                                                                                         |
| -------------------- | ----------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `artifact.json`      | schema 7, `signing.kind: unsigned`, `notarized: false`            | schema 8, `signing: {kind: developer-id, teamId, identifier, runtimeBytes: signed-vendor-derivative, derivativeSha256, notarySubmissionId}`, `notarized: true` |
| `farol-release.json` | `farol.github-release/1`, `signing: unsigned`, `notarized: false` | `farol.github-release/2`, `signing: developer-id`, `teamId`, `notarized: true`                                                                                 |

Format 1 is always unsigned and format 2 is always signed and notarized; any other
combination is invalid.

These words choose what is checked. They never prove it. The release tools and
the installer accept a signed package only with the pinned team. The producer
uses the private `signed-derivative.json` beside the app to check both the source
and the restored copy. Only the declaration digest goes in the ZIP.

## Version of the first signed release

Both numbers of a signed release, version and build version, are strictly higher than
those of the last unsigned release. The pair is pinned in
`tooling/last-unsigned-release.json` (0.5.34, build 89). The team is pinned, so the
pair stays where it is. `sign-package.mjs` refuses before it signs,
and `prepare-release-archive.py` refuses a signed package again, both with
`SIGNED_VERSION_NOT_ABOVE_UNSIGNED`. `verify-release-assets.mjs` refuses such published
files with the same code. The installer names both numbers itself and refuses before it
unpacks the archive.

The reason: the unsigned package and its signed form come from one build and differ in
the tree digest, so one version and build version would name two sets of bytes.

## Consumers

"Policy check" is `codesign --verify --strict` with the explicit requirement for the
pinned team and `io.github.legrch.farol`, the hardened runtime, and the same for the
backend and the Electron runtime.

`--strict` alone looks at the nested code only as sealed files. Before a digest of a
package or of a copy is trusted, the check therefore goes to all nested code:
`codesign --verify --deep --strict` for the app, and the explicit requirement of every
component in the table above. `--deep` is only for checking.

The release tools and the installer check both formats. The VM reader refuses a signed
release until the guest can be told a team and a notarization **[part 2]**.

| Consumer                                                        | Unsigned checks                                                 | Signed checks                                                                                             | Answers otherwise                  |
| --------------------------------------------------------------- | --------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- | ---------------------------------- |
| `tooling/verify-package-content.mjs`                            | `signing.kind` unsigned, no signature on the app, vendor digest | schema 8: policy check, declaration, stapled ticket, `_CodeSignature` and `CodeResources` in the contents | `PACKAGE_SIGNING_IDENTITY_INVALID` |
| `tooling/prepare-release-archive.py` `read_artifact`, `prepare` | unsigned, `notarized: false`                                    | schema 8, the verifier's answer, format 2                                                                 | `RELEASE_IDENTITY_INVALID`         |
| `tooling/verify-release-assets.mjs`                             | `signing: unsigned`                                             | format 2 with the pinned team, the four files, the signed feed, the pinned update key and feed URL        | `RELEASE_ASSET_IDENTITY_INVALID`   |
| `tooling/vm_app_service.py` `farol_release_policy`              | exact script launcher, explicitly unsigned app                  | refused **[part 2]**                                                                                      | `APP_PAYLOAD_INCOMPATIBLE`         |
| `scripts/install-release.sh`                                    | backend and Electron valid, app unsigned                        | policy check with the team in the script, notarization asked from Apple, on the download and on the copy  | stops, `/Applications` untouched   |

## What a new signing identity changes in an existing profile

| Subject              | Known                                                                                                                | To be tried **[certificate]**                                                                                  |
| -------------------- | -------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| Single-instance lock | A file in the profile. It does not depend on the signature.                                                          | nothing                                                                                                        |
| Keychain             | Farol's code does not use `safeStorage`. If Chromium made a "Safe Storage" item, macOS ties it to the old signature. | whether macOS asks once at the first signed start, and whether the ChatGPT sign-in survives, also after "Deny" |
| Privacy permissions  | macOS ties a permission to the bundle ID and the signature. Ad hoc code is tied to its exact bytes.                  | whether microphone and folder permissions are asked for once more, and then stay across signed versions        |
| Gatekeeper           | Today the installer's copy has no quarantine attribute.                                                              | a downloaded, stapled copy opens offline                                                                       |

Only a real certificate can also prove: that the notary accepts the package, that
Electron, the shell sandbox and the tunnel work under the hardened runtime with these
entitlements, and that `codesign` prints the requirement as the policy expects.

## Update inputs

Every Developer ID package requires the [patched Sparkle build](../../../development/sparkle.md)
and the native launcher. Packaging and signing independently measure the unsigned
framework against the reviewed v2 `treeSha256` in `tooling/sparkle/source.json`.
A new Xcode build or Sparkle tag requires a new reviewed `treeSha256`.
The outer plist binds the HTTPS feed and Ed25519 public key to the update
policy. Manual checks require a signed feed for this bundle and verification before
extraction. Automatic checks, automatic installation, pre-extraction key rotation
and the profiling prompt are disabled. A failed signed feed expires immediately.
The patched framework itself demands an install request and an atomic replacement.

The unsigned build manifest stores the feed, key, pins and file inventory under
`updates`. Signing checks those bytes before invoking Apple tools, and refuses a
key or feed URL other than the ones pinned in `tooling/signing-policy.mjs`. It keeps
`rawUpdates` for recovering the input manifest and rewrites `updates` with the
signed programs and seals before signing the outer app. Both copies checked by
the installer have to meet the same three Sparkle requirements. The VM guest
refuses payloads containing Sparkle.

## The native launcher before any signature

`apps/engine/cmd/launcher` runs as `Contents/MacOS/Farol` until the desktop exits.
It checks that `Contents/Resources/app/farol-backend` exists and is executable
before starting Electron. A missing backend gives exit code 127 and one that
its permissions do not let run gives 126. It does not read the engine: the desktop
compares the engine's bytes with the package before it uses it. The launcher passes that path to the [release module](README.md)
to locate the desktop. It runs the same command as the script in its own process,
so the kernel keeps the original executable and PID. Electron receives the app
directory, the original arguments and `ELECTRON_FORCE_IS_PACKAGED=true`. The
launcher forwards signals and returns the desktop supervisor's exit code.

Every build that has authenticated Go inputs compiles it. This puts it into the package,
whose `build-manifest.json` then names it as `launcher`:

```sh
task package -- --launcher=native --go-inputs=<absolute path of the inputs file>
```

The backend builds with cgo disabled. For the launcher the build resolves
Xcode, clang, ld and the macOS SDK through `/usr/bin/xcrun`. It sets `CC`,
`SDKROOT` and `DEVELOPER_DIR` for that compilation. The launcher declaration
records these paths, the linker path, the Xcode and SDK build numbers and
both programs' SHA-256 digests in `nativeToolchain`. A change between the
measurements before and after compilation fails with `NATIVE_TOOLCHAIN_MOVED`.

An ordinary unsigned build records the local identity. Packaging with
`--updates` and signing each require the recorded identity to match
`tooling/native-toolchain.json` exactly. A different toolchain fails with
`NATIVE_TOOLCHAIN_UNAPPROVED`. Signing preserves the identity in `rawLauncher`.

Without `--launcher=native` the package has the shell script, and its manifest does not
speak of a program that it does not have. A signed package always has the native one.

A Go program gets an ad hoc signature from its linker, and `codesign -d` reports it for
the whole app. An app counts as unsigned when `codesign` finds no signature, or finds
only that one: ad hoc, linker-signed, no team, no sealed resources.

## Release workflow, proposed

`release.yml` stays unchanged. When the owner decides, the D16 placeholder becomes:

1. [Build Sparkle and configure the feed](../../../development/sparkle.md),
   then run `task package -- --launcher=native --updates=/absolute/updates.json --go-inputs=/absolute/inputs.json`;
2. import the certificate into a temporary keychain, in a protected environment that
   only the owner approves;
3. `node tooling/sign-package.mjs --identity=… --notary-profile=…`;
4. delete the temporary keychain, also after a failure;
5. `prepare-release-archive.py`, then `appcast.mjs make` with
   `--out=<release directory>/appcast.xml`, then `verify-release-assets.mjs`.
   A signed release has four assets: the ZIP, `farol-release.json`,
   `SHA256SUMS` and `appcast.xml`.

A lost or pending notary answer ends the job. No job makes a new submission until the
owner has looked up the first one.

A hosted machine is deleted with its job. `_output/signing`, with the signed bytes,
`_output/signing.notary.json` and the unsigned package in `_output/package` have to outlive it:
otherwise a pending submission can never be stapled, and a second job knows nothing of
the first. There are two routes, and **the owner chooses**:

| Route                                          | How it goes on after a stop                                                                                                                            | What it exposes                                                                                                                                                                                                                                                    |
| ---------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| A. Hosted job, folders kept outside            | Both folders and the record are saved after every end of step 3, also a failed one, and put back before the next. Only one such job may run at a time. | The certificate and the notary password are secrets of the repository's environment. Artifacts of a public repository can be downloaded by others: they would get a signed app before it is notarized and released. The folders need private or encrypted storage. |
| B. The owner's Mac, or another disk that stays | They simply stay; the same command goes on.                                                                                                            | The certificate is in a keychain of that Mac, and nothing of the package leaves it but the submission. The release then depends on that Mac, and hosted checks have to verify the result that it uploads.                                                          |

In route A a machine that is lost in the middle of a submission, before anything is
saved, leaves no record. So the job also has to save outside that a submission is about
to start, and a later job that finds this mark without the folder stops for the owner.
