# Signed package

What a Developer ID build of Farol is, in which order it is made, and what every
reader must check. Unsigned packages stay as they are until the owner switches. One
build is either unsigned or signed.

Marks: **[today]** is in the code now, **[part 2]** is still to be written in the
updater, the installer or the verifiers, **[certificate]** can be proven only with a
real certificate, Apple's notary service and a Mac.

## Identity

| Value     | Rule                                                                                                                                                                                                                                        |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Team ID   | One pinned value, `SIGNING_TEAM_ID` in `tooling/signing-policy.mjs`, compiled into Go (`domain/signature`) and the desktop (`src/modules/release/domain/github.ts`); a test keeps the three equal. It is empty now, and empty fails closed. |
| Bundle ID | `io.github.legrch.farol`, unchanged.                                                                                                                                                                                                        |
| Identity  | `Developer ID Application: <name> (<Team ID>)`. Another team, or an ad hoc signature, is refused.                                                                                                                                           |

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

| Step | Component                                                                   | Identifier                       | Entitlements               |
| ---- | --------------------------------------------------------------------------- | -------------------------------- | -------------------------- |
| 1    | `RT/Frameworks/Electron Framework.framework/Versions/A/Libraries/*`         | `libffmpeg`, `libvk_swiftshader` | none                       |
| 1    | `RT/Frameworks/Electron Framework.framework/Versions/A/Helpers/*`           | `chrome_crashpad_handler`        | none                       |
| 1    | `RT/Frameworks/Squirrel.framework/Versions/A/Resources/ShipIt`              | `ShipIt`                         | none                       |
| 2    | `RT/Frameworks/{Electron Framework,Mantle,ReactiveObjC,Squirrel}.framework` | the vendor's bundle IDs          | none                       |
| 3    | `RT/Frameworks/Electron Helper.app`                                         | `com.github.Electron.helper`     | `allow-jit`                |
| 3    | `RT/Frameworks/Electron Helper (Renderer).app`                              | `com.github.Electron.helper`     | `allow-jit`                |
| 3    | `RT/Frameworks/Electron Helper (GPU).app`                                   | `com.github.Electron.helper`     | `allow-jit`                |
| 3    | `RT/Frameworks/Electron Helper (Plugin).app`                                | `com.github.Electron.helper`     | none                       |
| 4    | `Frameworks/Electron Runtime.app`                                           | `com.github.Electron`            | `allow-jit`, `audio-input` |
| 5    | `Resources/app/farol-backend`                                               | `io.github.legrch.farol.backend` | none                       |
| 5    | `Resources/app/update-archive.py` (a Go program under an old name)          | `io.github.legrch.farol.archive` | none                       |
| 5    | `Resources/app/tunnel-client`                                               | `io.github.legrch.farol.tunnel`  | none                       |
| 7    | `Farol.app`, with `MacOS/Farol` as its main executable                      | `io.github.legrch.farol`         | none                       |

Why these entitlements:

- `com.apple.security.cs.allow-jit`: V8 makes executable memory. Electron's
  notarization guide asks for this one, and says that
  `allow-unsigned-executable-memory` is for Electron 11 and older and must not be
  given later. Farol has Electron 44.
- `com.apple.security.device.audio-input`: voice input in ChatGPT, only on the
  process that asks (`apps/desktop/chat/harden.ts`). Whether the audio helper or the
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

| Holder                                                             | Holds                                          | Written      |
| ------------------------------------------------------------------ | ---------------------------------------------- | ------------ |
| `core-artifact.json`                                               | backend                                        | step 6       |
| `main.cjs`, the host's compiled declarations                       | every other built entry, all three Go programs | step 6       |
| `build-manifest.json` `core`, `entrySha256`                        | the same, and `main.cjs`                       | step 6, last |
| `build-manifest.json` `rawLauncher`                                | the launcher **before** signing                | step 6, last |
| `_CodeSignature/CodeResources`, sealed by the launcher's signature | every file of the bundle                       | step 7       |
| `signed-derivative.json` (beside the app)                          | raw and signed bytes, before the ticket        | step 9       |
| `artifact.json` (beside the app)                                   | the final tree                                 | step 13      |
| `farol-release.json`, `SHA256SUMS`                                 | the final tree and the archive                 | step 14      |

Two holders decide the order:

- `build-manifest.json` can never hold the signed launcher. That signature covers the
  seal, and the seal covers the manifest. The manifest keeps the raw digest as the
  record of the build, under the name `rawLauncher`; the signed launcher is proven by
  the outer signature.
- `main.cjs` holds compiled digests **[today]** (`tooling/build.mjs`,
  `__FAROL_GO_CORE__`, `__FAROL_GO_RESOURCES__`, and the pins of the tunnel client and
  the extractor). Signing changes those programs, so step 6 replaces exactly the raw
  digest and size of the signed programs and of `core-artifact.json`. Putting the raw
  values back must give the raw `main.cjs` byte for byte, otherwise signing stops.

`update-package.mjs`, the verifier that judges the next package, keeps the raw pins
too: for a signed package it has to compare them with the raw side of the declaration
**[part 2]**.

One pin cannot be rewritten: `farol-backend` has the raw digest of the extractor
compiled in (`extractorDigest` in `infra/native/verification/verification.go`). It
counts in a build without a pinned team. A signed build takes the digest from the
`build-manifest.json` of its own captured image, after the whole image was measured
(`extractorOf` in `infra/native/verification/image.go`) **[today]**, and never from the
package that it judges. Without a captured image it has no tools and opens no package.

## Order

1.–4. sign Electron, 5. sign the Go programs, 6. write the inner manifests, 7. sign
the app, 8. verify every signature against the policy, 9. bind the declaration, 10. ZIP for the notary, 11. submit once and wait, 12. staple and validate, 13. verify
everything again and write the final tree digest, 14. make the release archive and
the release manifest.

Stapling adds `Contents/CodeResources`. No signature covers that file, so the tree
digest is taken after it, and never before. Nothing changes the app after step 13.

`tooling/sign-package.mjs` does steps 1 to 13. Step 14 stays with
`prepare-release-archive.py` **[part 2]**.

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
tool never sends again, and only asks about a submission whose ID it has. The result has its final name only after step 13,
so a half-done package cannot be taken for a signed one.

## Vendor bytes

The raw package is proven first: the Electron tree against `ELECTRON_RUNTIME`, the
tunnel client and the extractor against their pins, the backend and the launcher
against the build manifest. The signed bytes are a declared derivative in the form of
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
combination is invalid. Format 2 rather than a new word in format 1, because released
copies already know a later format and say `release_format_newer`
(`domain/selection/document.go`), while a changed word would read as a broken release.

These words choose what is checked. They never prove it.

## Version of the first signed release

Both numbers of a signed release, version and build version, are strictly higher than
those of the last unsigned release. The pair is pinned in
`tooling/last-unsigned-release.json` (0.5.34, build 89) and moves with every further
unsigned release until a team is pinned. `sign-package.mjs` refuses before it signs,
and `prepare-release-archive.py` refuses a signed package again, both with
`SIGNED_VERSION_NOT_ABOVE_UNSIGNED`.

The reason: the unsigned package and its signed form come from one build and differ in
the tree digest, while an installation takes an equal version for an equal digest
(`follows` in `apps/engine/modules/release/domain/install/profile.go`). Such a pair would
be refused on the owner's Mac, after publication, instead of before it.

## Consumers

"Policy check" is `codesign --verify --strict` with the explicit requirement for the
pinned team and `io.github.legrch.farol`, the hardened runtime, and the same for the
backend and the Electron runtime.

`--strict` alone looks at the nested code only as sealed files. Before a digest of a
package or of a copy becomes a baseline, the check therefore goes to all nested code:
`codesign --verify --deep --strict` for the app, and the explicit requirement of every
component in the table above. `--deep` is only for checking.

The last two columns are **[part 2]**, but for the words and the extractor's pin, which
are read **[today]**: Go `release.go`, `document.go`, `claim.go`, the manifest of a
local record in `github-release.ts`, and `verification.go`. Three limits hold until the
policy check is written:

- Go's installer refuses every signed release. One of the pinned team ends with
  `INSTALL_SIGNATURE_INVALID`, because `signature.go` still accepts any signer. One of
  another team, or any in a build without a pinned team, is no manifest that this build
  reads, and ends earlier with `INSTALL_MANIFEST_INVALID`.
- `claim.go` asks the verifier for the measured `teamId`, and no verifier gives one yet.
- The desktop's own verifier, which works only where no Go core runs and for the import
  with the app closed, refuses every signed release, and with a pinned team every
  unsigned one too (`packageMatchesRelease`). So a signed build imports nothing yet.

A fourth one is a limit for part 2. An image is captured only of the copy in
`/Applications`. A signed copy in `~/Applications` has none, so it finds no extractor
that it may trust and cannot update. Part 2 either captures one there too, or says
that a signed copy belongs in `/Applications`.

A build without a pinned team answers a release of format 2 in the feed with
`release_format_newer`, as released copies do.

| Consumer                                                                                       | Checks today                                                    | Must check for a signed release                                                                                                                              | Answers otherwise                                                                 |
| ---------------------------------------------------------------------------------------------- | --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------- |
| `tooling/verify-package-content.mjs` (also bundled as `update-package.mjs`)                    | `signing.kind` unsigned, no signature on the app, vendor digest | schema 8: policy check, declaration, stapled ticket, `_CodeSignature` and `CodeResources` in the contents                                                    | `PACKAGE_SIGNING_IDENTITY_INVALID`                                                |
| `tooling/prepare-release-archive.py` `read_artifact`, `prepare`                                | unsigned, `notarized: false`                                    | schema 8, the verifier's answer, format 2                                                                                                                    | `RELEASE_IDENTITY_INVALID`                                                        |
| `tooling/verify-release-assets.mjs`                                                            | `signing: unsigned`                                             | format 2 with the pinned team                                                                                                                                | `RELEASE_ASSET_IDENTITY_INVALID`                                                  |
| `tooling/vm_app_service.py` `farol_release_policy`                                             | exact script launcher, explicitly unsigned app                  | policy check                                                                                                                                                 | `APP_PAYLOAD_INCOMPATIBLE`                                                        |
| `scripts/install-release.sh`                                                                   | backend and Electron valid, app unsigned                        | policy check with the team in the script, stapled ticket                                                                                                     | stops, `/Applications` untouched                                                  |
| Go `domain/install/release.go`, `domain/selection/document.go`, `domain/verification/claim.go` | words of format 1                                               | words of format 2, equal to the compiled team; format 1 only as a past record                                                                                | the existing refusal of an invalid manifest                                       |
| Go `infra/native/install/signature.go`                                                         | two valid signatures, any signer                                | policy check on the staged and the placed copy                                                                                                               | `SignatureInvalid`                                                                |
| Go `infra/native/process/signature.go`                                                         | two valid signatures, any signer                                | policy check before the relaunch                                                                                                                             | `launch_signature_refused`; `launch_signature_unknown` when it could not be asked |
| TypeScript `src/modules/release/app/github-release.ts`                                         | `signing: unsigned`                                             | the same words as Go                                                                                                                                         | manifest invalid                                                                  |
| Extractor pin: `infra/native/verification`                                                     | the raw digest                                                  | in a signed build, `entrySha256["update-archive.py"]` of the running copy's `build-manifest.json`, read after its tree was measured; never the package's own | the existing extractor refusal                                                    |
| First launch: `apps/desktop/update/{startup,adoption}.ts`                                      | the published manifest and the tree digest                      | policy check of the own copy, then the measured digest is the baseline                                                                                       | a startup notice, and exit                                                        |

## No unsigned package after a signed one

**The rule.** An unsigned package, or one of another signer, is refused when any of
these is true: the running or installed copy is signed, `publisher.json` exists in any
state, or the baseline says that a signed copy was here. It makes no difference whether
there is an installed copy.

What a file says, the same in Go and in the desktop **[today]**:

| File                    | State                                                                                   | A signed copy was here |
| ----------------------- | --------------------------------------------------------------------------------------- | ---------------------- |
| `publisher.json`        | there, readable or not                                                                  | yes                    |
| `adopted-baseline.json` | a JSON object with exactly the schema `/1` and no member that `/1` does not have        | no                     |
| `adopted-baseline.json` | any other JSON object: `/2`, a later form, `/1` with one member more                    | yes                    |
| `adopted-baseline.json` | cut, no object, a key twice, a wrong mode, a link: nothing a reader takes for an object | says nothing           |

The last row is why `publisher.json` comes first and stays. An unsigned copy with a
damaged baseline and no `publisher.json` behaves as it did before there were signed
copies: it starts beside a settled receipt and may update in the app, it is stopped
where the baseline itself is needed, and the installer refuses. A signed package or a
signed copy never goes on over a baseline that it cannot read.

One Go rule decides this from the records and the pinned team, for the updater before a
download and before a package is opened, and for the installer
(`SignedRecords.Judge`, `domain/install/signature.go`) **[today]**.

- **In the app.** A signed build is compiled with the team. Its updater accepts only
  format 2 **[today]** and a package that passes the policy check **[part 2]**, whatever
  the profile says. The records are asked before the download, and again right before the
  package is opened.
- **By the installer.** Go places only into an empty slot, so it asks for both records,
  always **[today]**. The signature of an installed copy is asked by the script that
  would move it away, `scripts/install-release.sh` **[part 2]**.
- **By hand, in Finder.** Farol cannot stop a copy from being replaced, and the unsigned
  copy judges itself. Unsigned builds that have these readers refuse to start **[today]**.
  Every start of an installed copy passes one step, `confirmStart`
  (`apps/desktop/update/startup.ts`), before anything is written or captured: a
  start by hand in `/Applications`, in `~/Applications` or of a private image, and
  every relaunch by the helper, which repeats it under the lease. A development folder
  is not asked. The start comes before Go runs, so
  the desktop checks the closed form there: whole records, this slot, this profile, the
  publisher of this build. Who may follow whom stays with Go.

**Accepted limit: 0.5.34 put back by hand.** It may start over a signed copy's profile.
It takes its own settled `last-update.json` first and then never reads the baseline
(`observeSharedSlotStartup`). Without that file it reads the baseline, does not know `/2`,
and refuses with `UPDATE_ACCEPTED_SOURCE_UNCONFIRMED`. The signed version does not
change `last-update.json` to prevent this: it is the evidence of another update.

## The two records of a signed profile

`installed-updates/adopted-baseline.json`, form `farol.adopted-baseline/2`, says what
was measured in the running copy:

| Field                                | Source                                                |
| ------------------------------------ | ----------------------------------------------------- |
| `slot`, `userData`, `adoptedAt`      | as in `/1`                                            |
| `version`, `buildVersion`, `buildId` | the sealed build identity, equal to the running build |
| `sourceCommit`, `sourceTreeDigest`   | the same                                              |
| `artifactSha256`                     | the tree digest, measured after the policy check      |
| `publisher`: `teamId`, `bundleId`    | what macOS confirmed                                  |

It has no release manifest. The ZIP, its digest and its size are unknown to a copy that
was placed by hand, so nothing here may need them.

`installed-updates/publisher.json`, form `farol.publisher/1`, has slot, profile path,
team, bundle ID, and the version and build of the first signed copy.

Go owns both forms and the decision; the desktop gives it the measured facts and shows
the answer. Both read the two records **[today]**; the cases they share are in
`tests/fixtures/release-signed-cases.json`. Nothing writes them yet **[part 2]**. A
version has three parts, each at most 18446744073709551615, which is what Go holds.

**How Go compares `/2` with the next candidate.** A signed candidate needs a named slot
and profile before anything else, also in an empty profile. Slot, profile, team and bundle ID have
to be equal, whatever the versions are. Then the rule of `/1` (`follows` in
`domain/install/profile.go`) with the fields of `/2`: an equal version is admitted only with equal `buildVersion`,
`buildId` and `artifactSha256`; a higher version only with a higher `buildVersion`;
everything else is refused.

The version in `publisher.json` is not compared: without a `/2` nothing says what ran
last, and the first signed version is above every unsigned one.

**Readers first.** Every reader of `/2` and of `publisher.json`, in Go and in the
desktop, lands before the first writer. `/1` stays readable. A `/2` that is refused is
never answered by falling back to `/1` or to an unsigned package.

**Order of writing, a condition for part 2: `publisher.json` first, then the baseline.**
Both only after the policy check of the running copy, and after every check for a
pending or unknown update. Nothing ever removes `publisher.json`: no update, repair,
cleanup or installer. Without these two an unsigned copy would pass where a signed one
was, as soon as the baseline is damaged, because a damaged one says nothing.

What a signed copy does that passes the policy check, when team, bundle ID, slot and
profile of every record on disk agree with it:

| On disk                                                       | At start                                                                    |
| ------------------------------------------------------------- | --------------------------------------------------------------------------- |
| neither, or a valid `/1` of any build                         | writes `publisher.json`, then `/2`, over the unchanged `/1` if there is one |
| `publisher.json` without `/2`, alone or beside a valid `/1`   | a stop between the two writes: keeps `publisher.json` and writes `/2`       |
| both, `/2` of the same build with the same digest             | writes nothing                                                              |
| both, `/2` of another signed build, which the copy may follow | replaces `/2`, only while its old bytes are unchanged                       |
| `/2` of the same build with another digest                    | refuses, writes nothing                                                     |
| `/2` of another signed build that is newer                    | refuses, writes nothing                                                     |
| `/2` without `publisher.json`                                 | writes `publisher.json` first, then goes on as in the row of its `/2`       |

The last row does not come from this order; it is a profile from which somebody removed
a file. An unsigned package is refused in every row but the first; there it is refused
as soon as the installed copy is signed.

A record with another team, bundle ID, slot or profile path, and one that cannot be
read, stops the start. It is kept as it is, and neither file is written. A missing file
is created only where no file is, so a record that appeared meanwhile is read again,
not written over.

**Open: one lock over compare and write.** `publishAdoptedRecord`
(`apps/desktop/update/adoption.ts`) compares the old bytes and then writes, in two
steps. Its comment assumes that every concurrent writer agrees. With `/1` and `/2`
that is no longer given: another version of Farol could write between the steps and
lose its record. Part 2 either proves one lock over both steps for every writer of
both forms, or injects a rival write between them in a test and keeps the rival's
record. Until then this is a risk, not a known fault.

## First signed copy, over an unsigned one

The owner quits Farol and replaces `/Applications/Farol.app`. The profile stays,
because its path depends only on the bundle ID. There is no automatic way from an
unsigned beta to a signed version.

The start is refused while anything about an update is pending or unknown **[today]**:
an installer record that is `pending`, a restore intent, an active operation whose
helper is live or unknown, or a download or cleanup marker beside a settled receipt
(`observeSharedSlotStartup` in `startup.ts`). Part 2 keeps every one of these checks before the new source of
trust.

Two cases of today's code, both for a copy placed by hand:

| Case                                | Path                                                                                                               | What the user sees                                                                                                                                                                   |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Offline, no `adopted-baseline.json` | `readAdoptedRecord` says absent; `startup.ts` asks GitHub; `adoption.ts` answers `UPDATE_ADOPTION_NETWORK_FAILURE` | "Farol can't verify this copy yet … Connect to the internet, then open Farol again." (`host/reason.ts:151`), exit 1. Nothing is written.                                             |
| A valid old record of another build | `readAdoptedRecord` says superseded, and the same question goes to GitHub                                          | Offline: the same notice. Online and published: Farol starts, and the record is replaced only if its bytes did not change. Not published: "Farol isn't a published release", exit 1. |

Two neighbours. A copy that the public installer placed starts offline, because its
completed record carries the manifest. A copy whose slot still has
`Farol.app.receipt.json` of an older build and no `last-update.json` is refused with
`UPDATE_ACCEPTED_SOURCE_UNCONFIRMED` even online (`startup.ts`); part 2 has to
treat such a valid receipt as superseded, like the old baseline.

Where can trust come from?

| Failure                                      | A. The package proves itself (signature and sealed manifest) | B. The manifest must be public before anyone installs |
| -------------------------------------------- | ------------------------------------------------------------ | ----------------------------------------------------- |
| No network, or GitHub limits requests        | starts                                                       | does not start                                        |
| Trying the package before publication        | starts                                                       | impossible                                            |
| Release withdrawn later                      | starts                                                       | a first start is refused                              |
| Damaged or changed copy                      | the signature fails, refused                                 | the digest differs, refused                           |
| Package of another signer with Farol's words | refused by the team                                          | refused, unless it is also published                  |
| Certificate stolen or revoked                | needs macOS and a new release                                | the publication is a second lock                      |

**Decision proposed: A.** macOS checks the seal, Farol checks team and bundle ID by the
explicit requirement, and the sealed `build-manifest.json` must name the running build.
The tree digest measured after that check becomes the baseline. B would keep the
dependency on the network that blocks the start today, and the owner could not try a
build before publishing it.

With A, an old record is read first and is never taken for the new build. A valid one
of another build is replaced only if its bytes are unchanged; an unreadable one stops
the start and is kept. A pending or unknown update stops the start before any of this.
The records of a signed profile are compared as in the section above.

A copy that was changed can also change its own check. A protects against accidents, a
wrong package and a foreign signer in the updater and the installer; on the first
opening of a download the judge is Gatekeeper.

## Signed to signed

The same updater as today, with format 2 and the policy check on the staged copy, on
the placed copy and before the relaunch. The team and the bundle ID must be equal on
both sides. A new team is not an update; it needs its own decision.

## What a new signing identity changes in an existing profile

| Subject                 | Known                                                                                                                | To be tried **[certificate]**                                                                                  |
| ----------------------- | -------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| Single-instance lock    | A file in the profile. It does not depend on the signature.                                                          | nothing                                                                                                        |
| Keychain                | Farol's code does not use `safeStorage`. If Chromium made a "Safe Storage" item, macOS ties it to the old signature. | whether macOS asks once at the first signed start, and whether the ChatGPT sign-in survives, also after "Deny" |
| Privacy permissions     | macOS ties a permission to the bundle ID and the signature. Ad hoc code is tied to its exact bytes.                  | whether microphone and folder permissions are asked for once more, and then stay across signed updates         |
| Gatekeeper              | Today the installer's copy has no quarantine attribute.                                                              | a downloaded, stapled copy opens offline                                                                       |
| Private execution image | Farol runs a private copy of itself. A signature survives a plain copy.                                              | the copy passes the policy check and voice works from it                                                       |

Only a real certificate can also prove: that the notary accepts the package, that
Electron, the shell sandbox and the tunnel work under the hardened runtime with these
entitlements, and that `codesign` prints the requirement as the policy expects.

## The native launcher before any signature

`apps/engine/cmd/launcher` is a small Go program that replaces the shell script: it
sets `ELECTRON_FORCE_IS_PACKAGED` and becomes
`Resources/app/farol-backend run-desktop-launcher`, with the same process ID,
arguments and exit code.

Every build that has authenticated Go inputs compiles it. This puts it into the package,
whose `build-manifest.json` then names it as `launcher`:

```sh
task package -- --launcher=native --go-inputs=<absolute path of the inputs file>
```

Without `--launcher=native` the package is the same as before, and its manifest does not
speak of a program that it does not have. The switch exists because installed copies up to 0.5.34
verify the next package with their own verifier, which knows only the exact script:
they answer `PACKAGE_LAUNCHER_INVALID` to a native launcher. A signed package always
has the native one.

A Go program gets an ad hoc signature from its linker, and `codesign -d` reports it for
the whole app. An app counts as unsigned when `codesign` finds no signature, or finds
only that one: ad hoc, linker-signed, no team, no sealed resources.

## Release workflow, proposed

`release.yml` stays unchanged. When the owner decides, the D16 placeholder becomes:

1. `task package -- --launcher=native --go-inputs=<absolute path>`;
2. import the certificate into a temporary keychain, in a protected environment that
   only the owner approves;
3. `node tooling/sign-package.mjs --identity=… --notary-profile=…`;
4. delete the temporary keychain, also after a failure;
5. `prepare-release-archive.py` and `verify-release-assets.mjs` for format 2.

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
