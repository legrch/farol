# Pull request checks, tagged releases and the unstable build

This page describes the active GitHub Actions checks and release flow in
`.github/workflows/`. It is an operating guide; it does not configure branch
protection, rulesets, or other repository settings. Required-check enforcement
is an operating policy. The owner explicitly chose no branch protection or
rulesets; the checks run without either setting. There is no workflow triggered
by pushes to `main`.

## Pull request checks

`.github/workflows/pr.yml` runs for every pull request. Runs for the same pull
request use concurrency cancellation, so a newer commit cancels superseded
work.

The `changes` job quickly classifies changed paths on Ubuntu. A separate
Ubuntu `checks` job always runs type, lint, format, architecture, runtime and
documentation checks, delivery-parity checks, and `scan:secrets`, in parallel
with the heavy jobs.
The heavy work runs as parallel jobs, so a pull request waits for the slowest
one rather than their sum: the three parts of `portable`, the five parts of the
Linux core gate and `native`. Together they run every command that the previous single
`portable` and `native` jobs ran, with these differences: the Linux core gate runs
apart, in [five parts](#the-parts-of-the-core-gate); the static checks and the
secret scan run once, in `checks`; and the Mac tests only the
Go packages that differ by platform ([Go on the Mac](#go-on-the-mac)).
Each may be skipped only when the changed paths match the strict docs-only
allowlist.

- `portable_tests_1`, `portable_tests_2` and `portable_tests_3` run on Ubuntu and
  execute `task ci:portable:1`, `task ci:portable:2` and `task ci:portable:3`: each its share of the
  Cloud-selected unit, integration and renderer files
  ([the parts of the portable tests](#the-parts-of-the-portable-tests)), the
  first also the release preflight and the tooling checks, the second the VM
  isolation tests. `portable` then succeeds only when all of them did. Together with
  `checks` they run every command of `task ci:cloud:portable`, which is
  `task ci:cloud` without `task test:core`. `task ci:cloud` itself is that task
  followed by `task test:core`, so a local run keeps its full meaning and the two
  cannot drift. A red test group does not hide the next one: the run of a part
  goes on through every group, fails at the end and lists the red groups, with
  the red tests of the groups that write a Vitest report; for another group see
  its output. It stops early only after a group that was killed for its time
  limit or whose end is not known. The commands before and after the groups
  still stop at their first failure, and the other parts run either way.
- `portable_core_computer`, `portable_core_modules`, `portable_core_engine`,
  `portable_core_lasting` and `portable_core_rest` run on Ubuntu and together execute `task test:core`: generated bindings, Go
  import enforcement, root and nested Go race/vet, protocol tests and strict
  desktop bridge compilation. `portable_core` then succeeds only when all of
  them did.
- `native` runs on `macos-26`. The native-selection runner in
  `tooling/ci-native.mjs` runs the union of four lists from
  `tooling/cloud-test-prerequisites.mjs`, each file once:
  `cloudDeferredFiles`, `cloudMixedFiles`, `nativeLockFiles` and
  `nativeHelperFiles`. The job then runs `task test:core:native` and
  `task test:witness-inputs` in the same step,
  then the two hidden Electron lanes below. Mixed files run in full on macOS, so
  a small portable overlap avoids brittle inverse test-name filters. This
  preserves native coverage for the files excluded or partially selected by the
  Cloud profile. The lock suites run in the Cloud profile too, but there they
  run over the Linux stand-in of the macOS `open(2)` lock
  ([Kernel locks on Linux](cloud-source-integration.md#kernel-locks-on-linux)),
  so only this job exercises the lock the application ships.

### The parts of the portable tests

`tooling/portable-test-plan.mjs` divides the files that `task test:cloud` runs.
Nothing lists the files of a part: every file of the selection goes to one of
them, the longest first onto the lightest, by the estimates of
`tooling/cloud-shards.mjs`; a file without an estimate, a new one included,
counts as a short one. A file that lasts minutes costs its part its whole time,
any other one half, because most groups run two at a time. Within a part the ordinary files
are dealt out over groups of at most 64, so that long neighbours by name do not
meet in one group and its time limit. A part is
`--scope=cloud --part=<number>/3` of the same entry point, with the same time
limits and name patterns. Before it runs,
every part plans all of them and refuses a union that is not the whole selection,
and `tests/tooling/portable-parts.test.mjs` asks the entry point for each part
and requires each file once. To rebalance, correct an estimate; to change the
number of parts, change it in the plan, and the delivery policy asks for the
jobs, tasks and results that go with it.

`checks` alone runs the type, lint, format, architecture, runtime and
documentation checks and the secret scan, which the one `portable` job used to
repeat on the same commit. The delivery policy holds the two together: every
command of `ci:cloud:portable` must run in a part or in `checks`, and `checks`
must stay a required job that nothing skips. So a check added to `ci:cloud` needs
its line in `checks`, and one dropped there fails the policy.

### The parts of the core gate

`tooling/core-test-plan.mjs` is the one list of the parts. `task test:core` still
runs every step over every package; a pull request runs `task test:core:computer`,
`task test:core:modules`, `task test:core:engine`, `task test:core:lasting` and
`task test:core:rest`, each on its own machine:

| Part       | What it runs                                                                                                    |
| ---------- | --------------------------------------------------------------------------------------------------------------- |
| `computer` | the root race tests of `apps/engine/modules/computer`                                                           |
| `modules`  | the root race tests of `apps/engine/modules/chat`, `apps/engine/modules/release` and `apps/engine/modules/task` |
| `engine`   | the race tests of `tests/engine`, those of `lasting` aside                                                      |
| `lasting`  | the race tests of `tests/engine` that last longest, named in the plan                                           |
| `rest`     | the root race tests of every other package, and every step that is not the root race test run                   |

A package that no part names, a new one included, falls to `rest`. A step that
no part names, or that two name, fails the run, and
`tests/tooling/core-parts.test.mjs` runs the real entry point to show that the
parts add up to the whole gate. Each part has 25 minutes, far above what it
needs. `portable_core` is skipped only for a docs-only change; a part that
failed, was cancelled, was skipped or did not run fails it. To rebalance, move a
directory between the parts in that one file, or a test of the engine into or out
of the list that `lasting` runs and `engine` skips. A new test of the engine falls
to `engine`.

A part runs every step, a red one included, so that one run shows every red step.
It then fails, names them in a line `core-steps failed:` and prints no completion
line. `task test:core` without a part stops at its first red step.

### Downloads in the cache

The setup action restores the npm, Go module and Electron downloads in every
run, and saves them only in a run of `main`. A cache saved for a pull request
serves no other pull request, and many of them push `main`'s entry out of the
repository's quota. A pull request or a branch of the on-demand Linux run can
restore only what its own branch, its base branch or `main` saved, so it hits
only while `main` holds the entry. Nothing runs on a push to `main`, so the daily
[unstable workflow](#dry-unstable-build) is what saves: its `warm` job for Linux,
and its build, when `main` changed, for macOS. After a change of `go.sum` or
`package-lock.json`, runs download again until that next daily run. Build
outputs are never cached.

The setup action builds `task` and `gitleaks` from their pinned versions, about
half a minute of every job. The input `gate-tools: "false"` leaves both out. It is
for a development workflow written by hand whose jobs run neither: no job in this
repository passes it, so every job here builds both.

### Go on the Mac

Go packages that do not differ by platform are tested on Linux only, in the
parts of `portable_core`. `task test:core:native` (`tooling/check-core-native.mjs`) lists
both Go modules with `go list` for Darwin and for Linux, with `-race` and cgo as
the hosted runners build them, and selects a package when any of these holds:

- its product files differ between the two platforms, or its test files do,
  external tests included;
- it or its tests directly import a repository package whose product files
  differ (direct only: an importer of an importer is not selected);
- one of its files names `GOOS`, however `runtime` is imported;
- it or its tests import `syscall` or `golang.org/x/sys/unix`, whose behaviour
  follows the kernel and filesystem even where both platforms compile one file;
- it is `apps/engine/boot/container`, the composition root.

It then runs `go test -p=2 -race` on the selection, `go vet ./...` on both whole
modules, the [gated tests](../testing-standalone.md), and `tests/contract/desktop-wire.test.ts`, which drives the core built
for the host. A planner error, an empty listing, a module without a selected
package, a directory with Go files that neither platform lists and an unlisted
nested module all fail the job. The job log prints every selected package with
its reason and the number left to Linux; `task test:core:native -- --plan` prints
the same without testing.

The Mac no longer runs, per pull request, the race tests of the unselected
packages, or these steps of `task test:core`, which read source only and give the
same result on Linux: the generated wire check, the Go and TypeScript import
checks and their two tests, and the two strict TypeScript compilations.

No static rule can tell that portable code, for example one using only `os`,
behaves differently on APFS. The full Mac core is therefore `task ci`, which
contains the whole `task test:core`: the unstable build runs it daily when `main`
has changed (see below), and every tag or prepare run of the release workflow
runs it. A failure of an earlier `task ci` step stops it before the core gate.
The delivery policy pins the step that starts `task ci` in both workflows and
expands `ci` as Task runs it on macOS down to the `check-core.mjs` command, so a
platform limit, a condition or an ignored failure on the way is refused.

One macOS runner is used per pull request. The Darwin core gate stays in
`native` because it reuses the Go build cache that the native selection warms
(a separate Mac job measured slower than the single job it replaced), and
because every macOS job waits for runner capacity and counts against the
account's concurrent macOS limit.
Its limit is 60 minutes: at 25 the job was cut off within the Go checks of pull
requests 594, 595 and 597 and gave no result.

`checks`, `portable`, the core parts and `native` require, right after `setup-ci`, that the
checked-out `HEAD` is `GITHUB_SHA` (for a pull request, the commit the checkout
leaves detached) and end with a guard that requires an unchanged tree and the
same `HEAD` again. These checks detect revision drift in the working tree; they
do not make the candidate's own code trustworthy, which still needs independent
review. The parts of `portable` and the `native` job print the failed test-scope
cases on failure.

Parity is machine-checked: `tests/tooling/delivery-policy.test.mjs` expands each
job's commands through `Taskfile.yml` and requires the same commands on the same
platform as the reviewed list of the single-job graph (with `task test:core:native`
in place of `task test:core` on the Mac, and without the second run of the static
checks and the secret scan), and the delivery policy
pins the job graph, runners, `needs`, guards and the `required` script, and
compares every job of `pr.yml` with its reviewed definition in
`tooling/reviewed-ci-steps.mjs` (steps, names, order, run text, timeouts). It also
requires that nothing changes how jobs execute: an unconditional aggregate
step, no `continue-on-error`, `defaults`, `shell` or `strategy`, exactly one
unconditional first checkout per job with only `fetch-depth: 0` and
`persist-credentials: false`, and only the Taskfile keys (`desc`, `cmds`,
`platforms`) that the command expansion models. The policy also pins the
`changes` job (the base-branch classifier and the `docs_only` output), the
`checks` steps, the exact text of the `portable`, `portable_core` and `required`
scripts and
the `setup-ci` action, and allows actions in source-consuming jobs only as the checkout first
and `setup-ci` second; `setup-ci` may not check out or fetch other revisions.
Moving a command between jobs is therefore a reviewed change to that list.
Coverage by executed test is not machine-compared here: only
`tooling/test-scopes.mjs` suites write per-test evidence, so for the core gate,
tooling, VM tests, the Electron lanes and the secret scan command parity is the
evidence.

After the selection the `native` job runs two hermetic hidden-Electron e2e
lanes, reusing the Electron runtime that the setup action installed (no build
and no package step): `task test:e2e:chatgpt-startup-readiness` (the readiness
run plus its `--cleanup-failure-fixture` run) and
`tests/e2e/deep-test-ipc-order.e2e.mjs`. Each creates only `show:false`
windows over loopback or `data:` pages and disposable state, and needs no
network, account or built app. Measured locally these take about 12 and 3
seconds; on the macOS runner expect roughly one extra minute including
Electron start-up. `tests/e2e/chatgpt-update-idle.e2e.mjs` ran here for three
pull requests and was removed: on its third hosted run its detached hidden view
did not commit a viewport resize within five seconds
(`fixture viewport not committed`), so it is not reliable on a hosted runner. They run whenever `native` runs, so the docs-only skip covers
them. All other `tests/e2e` entries stay outside pull request checks: they need
`_output/build` or a packaged app, a visible or secondary display, a Codex
binary, the system clipboard, or are not green on `main` today
(`chatgpt-public-source` and `shell-rail`). The unstable build runs only
the readiness lane of these, through `task ci`.

The core gate (`task test:core`) runs every Go package with race detection and at
most two test binaries at once (`go test -p=2 -race`), for both root and transitional
nested modules, and gives a package of the root module twenty minutes. This bounds filesystem and process contention independently of
the host CPU count. It changes no test selection, timeout inside a test, race check
or unavailable/unknown result predicate. A passing isolated test is diagnostic
evidence; only the completed aggregate gate accepts the candidate.

The final Ubuntu `required` job is the stable status check. It needs `changes`,
`checks`, `portable`, `portable_core` and `native` and rejects any failed,
cancelled, missing or unexpected result. For a code change `checks` and all
three of the others must be exactly `success`; it accepts skipped heavy jobs only
when path classification has established that the change is docs-only, and then
all three must be exactly `skipped`. A successful portable source
check is source evidence; it does not establish native qualification, package
acceptance, installation, or live behavior.

## On-demand Linux run

`.github/workflows/linux.yml` runs the Linux checks for any pushed branch, so
full suites do not have to run on a developer Mac. It starts only by
`workflow_dispatch`:

```
gh workflow run linux.yml --ref <branch> -f scope=all
```

`scope` is one of `all`, `checks`, `portable`, `core` and `electron`. The jobs
`linux-dev checks`, the three `linux-dev portable <part>` and the five
`linux-dev core <part>` run the same steps as `checks`, the `portable_tests` parts
and the `portable_core` parts above; the delivery policy fails if they differ.
Scope `portable` runs `linux-dev checks` too, where the static checks are, and
scope `core` runs all five parts. `linux-dev electron` is described below, and
the delivery policy pins its steps. The jobs run in parallel. A new run on the same ref cancels the
previous one, whatever its scope. GitHub offers the workflow once the file is on
`main`, and runs the copy on the selected ref.

A focused Vitest run on Linux goes through
`node tooling/focus-vitest.mjs <vitest filters and flags>`. It leaves out the
files and cases that the portable scope leaves out, from the same list
(`tooling/cloud-test-prerequisites.mjs`), prints each with its reason, and runs
the window's files with their own configuration. Put the filters before the
flags: a word after a flag that does not always take a value is refused, unless it
is written `--flag=value`. A selection of which no case runs on Linux fails with
`FOCUS_VITEST_NOTHING_TO_RUN_ON_LINUX`. It selects nothing for any required job.

This is development feedback, **not acceptance**. It has no `required` job, its
job names differ from every pull request check, and a green run does not replace
any check of the pull request, which tests the candidate again. It reads the
repository only and uses no secrets.

### Hidden Electron lanes on Linux

`linux-dev electron` runs the hidden Electron lanes of the `native` job (the
readiness run, its cleanup-failure run and the IPC-order run) under
`xvfb-run`, with the same assertions, through `tooling/linux-electron.mjs`. The
lanes still run on the Mac; the required checks have not moved.

After them it runs journeys that no hosted Mac job runs. None needs the built
application or its Go core:

| Lane                    | What it drives                                                        |
| ----------------------- | --------------------------------------------------------------------- |
| `shell-rail`            | the shipping renderer over a synthetic preload, with native bounds    |
| `chatgpt-public-source` | the production page scripts over synthetic ChatGPT documents          |
| `chatgpt-clipboard`     | the production clipboard permission handlers                          |
| `chatgpt-update-idle`   | the update idle probe, the composer scripts and the update-time close |

Three rows of `chatgpt-clipboard` do not run on Linux. They are reported as
`not-run`, and the log names each with its reason on a `LINUX_ELECTRON_NOT_RUN`
line, which a passing lane keeps. A permission query and a delayed write need a document that has lost
focus, which a hidden window cannot without a window manager. A Copy click in a
frame of a foreign origin does not arrive under offscreen rendering; the same
frame's permission query still has to be denied there.

Where macOS pins the extracted `Electron.app` tree, Linux relies on the archive
digest that `setup-ci` checks. The application's activation policy, hiding and
Dock are asserted on macOS only; on every platform the windows must stay hidden
and unfocused. A lane that uses Playwright passes `chromiumSandbox: true`,
without which Playwright starts Electron on Linux with `--no-sandbox`.

The journeys that start the application drive a test application on Linux.
`tooling/build.mjs` compiles the Go core and its native resources for macOS
only, so before any lane the runner builds `tests/support/linux-app` into
`_output/linux-app`: the shipping desktop with a Go core built for Linux, no
macOS Shell, the Linux file lock and the connector's root below `/tmp`. It is test input. Packaging reads only
`_output/build/app`, and the builder fails unless the production build policy
refuses what it built. Every lane that starts it gets a `/tmp` of its own, because the
application admits an E2E profile only directly under `/tmp` and only below
directories that others cannot write. Its unshown windows
render offscreen, because a hidden window of a virtual display may never paint
the frame a screenshot waits for. The `go-computer-mcp` lane keeps the runner's
`/tmp`: the core opens a connector's socket only below root's sticky directory.

| Lane                | What it drives                                                     |
| ------------------- | ------------------------------------------------------------------ |
| `operations-log`    | the application, its Go core and a real folder, across two starts  |
| `persistence-fault` | a live task whose registry directory becomes read-only             |
| `lifecycle-soak`    | fifty live tasks opened and closed, across four starts, in bounds  |
| `startup-recovery`  | two starts after the first host was killed, over what it left      |
| `go-computer-mcp`   | the desktop's host, Go and the built MCP adapter, without Electron |

The two live-task lanes sign in at a loopback ChatGPT page. `lifecycle-soak`
prints its measurements on a `LINUX_ELECTRON_SOAK` line, which a passing lane
keeps.

- **Binary.** `setup-ci` with `electron: "true"` downloads the Linux x64 archive
  of the Electron version in `package-lock.json` and checks it against the
  SHA-256 committed in the action before unpacking it. The delivery policy
  requires both to match the lock and the `checksums.json` of the locked
  package, so an Electron update changes all of them together. No other job
  downloads it.
- **Sandbox.** The Chromium sandbox is on for the application: no lane is
  started with `--no-sandbox`. One window is outside it, on the Mac as on Linux:
  the IPC-order fixture has always opened its own window with `sandbox: false`,
  `nodeIntegration: true` and `contextIsolation: false`, on a `data:` page.
  Ubuntu 24.04 restricts unprivileged user namespaces, so the job gives the
  unpacked `chrome-sandbox` helper owner `root` and mode `4755`. No runner-wide
  setting changes.
- **Network.** Each lane runs in its own network and process namespaces. The
  default routes lead to a dummy interface. Every TCP or UDP packet to port 53,
  and every packet of any protocol to anything beyond loopback, is refused and
  counted. Only the ICMPv6 that the kernel sends by itself passes: router and
  neighbour solicitations, neighbour advertisements and multicast listener
  reports. Before each lane, an echo request, a connection and a query to a
  named loopback name server must each be refused and counted; after it, any
  counted packet fails the lane and prints the rule counters. A name lookup that
  a host service answers over a Unix socket is not a packet and is not counted;
  a connection to its result is.
- **Cleanup.** A lane gets a disposable `HOME` and `TMPDIR` and only the display
  from the runner's environment. A cancelled lane gets `SIGTERM`, stops its own
  Electron and removes its fixture, and no further lane starts. A lane must not
  leave processes behind: when it has exited, the rest of its namespace gets five
  seconds to end. What is still running then is ended and fails the lane as
  `LINUX_ELECTRON_PROCESS_LEFT`, and only then are the packets counted. What a
  lane added under `_output/tmp` is removed after its namespace has ended, also
  when it was ended by force.
- **Logs.** The output of a failed lane is printed and kept for three days as
  the `linux-electron-logs` artifact. It comes from fixtures only.

Differences that come from the platform are named beside the code: the Dock
exists only on macOS, and Linux Electron would download a spelling dictionary,
which the fixtures point at a closed loopback port.

## Linux Go adapters

Linux is a test target, not a supported product platform: some Go adapters are
also built for Linux so that the `portable_core_*` jobs can test them there, and nothing
ships from that build. Where the Linux call gives less than the Darwin one, the
adapter says so beside the call and its Darwin test remains required.

Chat's native recovery, the connector socket (`pkg/socket`) and the
composed core's tests differ in these rows only; the file producer lists its own
in [file mutation](../reference/modules/computer/mutation.md). Other platforms
refuse.

| Platform row          | Darwin                                        | Linux (tests only)                                                    |
| --------------------- | --------------------------------------------- | --------------------------------------------------------------------- |
| Chat archive rename   | `RenameatxNp`, `RENAME_EXCL` and no links     | `renameat2` with `RENAME_NOREPLACE`, one-component names; no fallback |
| Connector peer        | `LOCAL_PEERCRED`, current user only           | `SO_PEERCRED`, current user only; a failed or short read refuses      |
| Connector root parent | `/private/tmp`, protected by macOS            | `/tmp`, required to be root's sticky directory; `TMPDIR` is not read  |
| Socket path           | under 104 bytes                               | under the same 104 bytes, though the kernel admits 108                |
| Refused creation      | retirement faults set the owner's `uchg` flag | the same faults withdraw the owner's write permission                 |

A missing rename flag refuses the rename itself. The preservation around it has
already written its durable intent, so it stays unknown, as any failed rename
does on macOS. The Shell stays macOS only: its tests skip or are not built.

## Linux checks in cloud shards

Full suites do not need a developer Mac. Check in this order:

1. On the Mac, the changed package or test file only.
2. In the cloud, the full Linux suites of a pushed commit: `task ci:cloud` split
   over four machines.
3. In GitHub, the pull request checks, whose `required` job is the merge gate.
4. On a Mac, only what needs one: native, package, installed and live checks.

The cloud run is development feedback, **not a merge check**. It replaces no job
of the pull request checks.

```
node tooling/cloud-verdict.mjs payloads --sha <40-hex> --ref <branch>
node tooling/cloud-verdict.mjs join --sha <40-hex> <verdict files>
```

The first command prints one fire text per shard for the stored task in
[`.agents/environment/routines/ci-shard.md`](../../.agents/environment/routines/ci-shard.md);
the second joins the four verdicts. How the container is prepared and which
files come from `main` is in
[`.agents/environment/README.md`](../../.agents/environment/README.md).

## Tagged release flow

`.github/workflows/release.yml` accepts `v*` tag pushes and explicit
`workflow_dispatch` actions `prepare` and `publish`. Tag and prepare runs are
build-only: on `macos-26` they verify the exact version and channel from
`package.json` (an ordinary semantic version selects `github-stable`, a
`-owner.beta.N` version selects `github-owner-beta`),
exact source on accepted `origin/main` ancestry, provision approved Go inputs,
run the unchanged full `task ci`, then clean `task package` and offline
three-asset preparation/verification. A tag push additionally verifies the
annotated remote tag. Runs are serialized without cancellation.

Build-only runs upload no binary artifacts and never auto-publish. Actions
artifacts in the public repository are downloadable by signed-in readers; do
not transfer unqualified binaries through artifacts, caches, workflow logs or
a public-upload fallback. Hosted rebuilt bytes are source/package evidence
only; they are not automatically selected for publication. Existing caches
hold dependency downloads only.

Root/Lead separately qualifies the exact locally prepared ZIP,
`farol-release.json` and `SHA256SUMS` through CP1/CP2, native/package,
installed/live and actual owner gates. Only then, under Root's release authority,
the operator creates the exact annotated accepted-main version tag, waits for
its actual successful full tag build, and stages only those qualified local
files with `gh release create --draft --verify-tag --prerelease --latest=false`.
That example selects owner-beta. Stable versions omit `--prerelease`; the
committed package version/channel and private draft flag must agree.
Draft releases are private to push-access users. Preserve the draft release ID,
uploaded asset IDs/names/sizes and the local manifest SHA256; private evidence
stays local. The complete gated command sequence and GitHub visibility sources
are in [release publication](../release-publication.md#private-qualified-draft-publication-d31).
This guide performs no staging or external action.

A separate explicit `action: publish` dispatch at the same source takes
`candidate_run_id`, `draft_release_id` and `manifest_sha256`. Only a distinct
prior successful tag run with `build: success`, `publish: skipped`, matching
repository/workflow/source/current attempt qualifies; prepare dispatches do not.
The supplied manifest digest is an exact-byte assertion after qualification,
not proof of that qualification. The publisher verifies checkout/dispatch SHA,
main ancestry, exact annotated remote tag, unpublished draft ID with the version's matching prerelease flag and
exactly three uploaded asset IDs/names/sizes, including complete matching asset
and release listings. Existing public releases, other same-tag drafts, extra or
private files, missing assets and tag mismatches refuse.

It downloads private assets by explicit API IDs only, permits one HTTPS redirect
to the two documented GitHub-owned asset hosts without forwarding Authorization,
bounds byte reads to metadata size plus one and contract maxima with finite
deadlines, and creates exclusive no-follow files in a new physical directory.
It binds the supplied manifest digest and reuses `verifyReleaseAssets` for
archive/checksum/source verification. Before mutation it re-fetches and checks
the same run/attempt, remote tag, draft and asset identities. It never rebuilds,
creates tags/releases, uploads/replaces assets, deletes or edits an already
published release. Its only final mutation is PATCH of that same still-draft
release with `{draft:false, prerelease:<selected channel flag>, make_latest:<"true" for stable; "false" for prerelease>}`. Root keeps
the selected draft/assets/tag quiescent during this final read gate; the API
provides no atomic compare-and-swap here.

The release remains unsigned and not notarized (D16). Denied/unknown HTTP,
timeouts and partial effects remain terminal: retain private evidence and
reconcile, with no retry or overwrite. No token, response headers, presigned
URL or full private API body is logged. Mocked regression tests prove local
contract behavior only, not actual staging/publication or release readiness.

### Trust model

GitHub runs the release workflow as defined at the tagged commit. Its checks can
therefore catch a mistaken tag, but they cannot authenticate the workflow that
runs them: a tag on an unmerged commit could change those checks. A tag event
also exists only after someone with repository write access pushes the tag.
Forks and pull requests cannot create tags here, and pull request workflows get
no write permission or secrets.

The trust root for a release is therefore repository write access. Today only
the owner has it. The owner currently selects no branch protection or rulesets; write access
already permits changing `main` and its workflows. A tag adds no access beyond
that. The ancestry, annotated-tag and
remote-identity checks keep an honest release consistent with reviewed `main`.

Pull request checks are evidence for the reviewer, not a merge authority. The
docs-only skip is decided by `tooling/ci-paths.mjs` as committed on the base
branch, so a pull request cannot rewrite the classifier to skip its own heavy
jobs; any change outside documentation Markdown, including `.github/` and CI
tooling, runs everything. A pull request can still change its own workflow
file, so a change under `.github/` or to CI tooling is reviewed as a change to
the gate itself before merge.

Granting write access to anyone else changes this boundary. Before that, add a
tag ruleset that restricts creating, updating and deleting `v*` tags to the
owner, or move publication behind a protected environment that requires
approval.

The existing producer requires a separately approved Go SDK declaration. The
Go input provisioning step (`tooling/ci-go-inputs.mjs`) refuses with
`CI_GO_SDK_APPROVAL_REQUIRED` when
`config/ci-go-sdk.json` is missing and with `CI_GO_SDK_APPROVAL_INVALID` when it
does not name `farol-ci-go-sdk/1`, `go1.27.3`, `darwin`, `arm64` and a 64-hex
`treeSha256`.

CI does not use `actions/setup-go`: its toolcache SDK is repackaged and
measures differently. The shared setup action downloads the official go.dev
archive for the runner, checks the sha256 that go.dev publishes, and extracts
it unchanged. The native archive builder trusts exactly two compilers, each an
exact go binary and SDK tree pair: the owner's Homebrew Go and that pristine
official extraction. Both compile the byte-identical archive pinned in
`NATIVE_ARCHIVE_SHA256`.

The committed approval pins the tree digest of the official
`go1.27.3.darwin-arm64.tar.gz`. Its archive digest matches the one go.dev
publishes, and the tree digest was measured over the verified extraction of that
archive, the same SDK pin the local release chain uses. The `approval` block
records that provenance. Change the version only together with a new approval
taken the same way.

The 12 November 2026 reapproval used the Lead-verified official archive and its
unchanged extraction. `measureGoToolchain` in `tooling/go-backend-build.mjs`
hashes sorted relative file paths, executable bits and content digests with the
`farol-go-sdk-v1` prefix. The archive builder separately measures the resolved
`bin/go` bytes and its complete SDK with `snapshotTree`, including file modes.
These two tree digest formats are distinct and must not be substituted for one
another. Both approved Go 1.27.3 compilers passed the builder's source tests and
produced byte-identical 3,489,170-byte archives before the build and runtime pins
were updated. This is compiler/archive evidence, not package or installed
acceptance. Frozen witness scripts, receipts and historical source-transfer
records retain the toolchain versions under which their evidence was produced.

`tooling/ci-go-inputs.mjs` compares the installed SDK with that approved digest
and resolves the eight pinned module inputs; the unchanged producer authenticates
module bytes against `go.sum`. A freshly measured SDK digest does not constitute
approval, and a hosted SDK that differs fails with `CI_GO_SDK_DIGEST_MISMATCH`.
The declared Go inputs are ignored build outputs, never public release assets.

All GitHub Actions are pinned to commit SHAs. npm, Go, and Electron downloads
use caches that only runs of `main` save ([above](#downloads-in-the-cache)). Repository contents permission is read-only by default; only the
separate release publication job receives `contents: write`. The publisher retains `actions: read` solely for run/job metadata checks.
The workflow explicitly exports `GH_TOKEN` only for the publication step; the job-scoped
automatic GitHub token remains governed by GitHub Actions permissions.

## Dry unstable build

`.github/workflows/unstable.yml` builds `main` on a daily schedule (03:17 UTC;
GitHub may start scheduled runs late) and on `workflow_dispatch`. It is the
first step towards an unstable channel and is deliberately dry: it creates no
tag, release, draft or publication, and no installed app can see its output.

- `decide` (Ubuntu, `contents: read` and `actions: read`) runs
  `tooling/unstable-build.mjs decide`. It reads this workflow's successful
  runs on `main` and skips, with a log line and a job summary, when the newest
  one has the same head commit as the current run. Every successful run either
  built its head or skipped because that head was already built, so that head is
  the last built commit. Runs of other workflows, branches or repositories never
  count. A failed or malformed API read fails the job rather than guessing. The
  `force` input builds anyway. A re-run of an older successful run makes the next
  scheduled run build again; that costs one build and is never a wrong skip.
- `build` (`macos-26`, `contents: read`) checks out that exact commit, requires
  it to be an ancestor of `origin/main`, runs the release preflight, provisions
  the approved Go inputs, runs the unchanged full `task ci` (which includes
  `task test:e2e:chatgpt-startup-readiness`, now also run by pull request
  checks), then the clean
  `task package` and the offline three-asset preparation and
  `verify-release-assets.mjs`, the same commands as the tag build.
- It then writes a job summary with the source commit, version, build version,
  build ID, digests and per-step durations, and stops.
- Its limit is 120 minutes, and so is that of the tag build, which runs the same
  gate: on 25 December 2026 (run 51787983479) the gate failed 57 minutes in,
  before its remaining steps and the packaging had run. The shorter times in the
  table below are of November.
- `warm` (Ubuntu, `contents: read`, only on `main`) runs the setup action and
  nothing else, to keep the Linux [downloads](#downloads-in-the-cache) cached.

The dry build publishes nothing and uploads nothing. The tagged-release rule
above applies unchanged: hosted rebuilds never travel through Actions
artifacts, caches, workflow logs or a public release upload, and the three
assets stay on the disposable runner. The bytes are unqualified, and they carry
the committed version, build version and channel, so they can match an already
published release's identity with different bytes.

The workflow runs one build at a time (`unstable-main`, no cancellation) and
needs no secrets. Later changes add an update rehearsal, publication to an
unstable pre-release, and a promotion workflow behind a GitHub Environment. How
a rehearsal receives the bytes is an open owner decision. Build identity still
comes only from the committed `package.json` (`farolRelease.buildVersion` and
`updateChannel`); taking a build number from `GITHUB_RUN_NUMBER` needs its own
reviewed change.

## A real update on a hosted Mac

`tests/e2e/real-update/journey.mjs` lets installed, unmodified packages update
themselves on a disposable `macos-26` runner. It starts nowhere else. No workflow
in this repository starts it: run it from a branch of your own, whose
`unstable.yml` builds the new versions and is never merged.

1. Give each new version a commit of its own that raises the version and the
   build version in `package.json`, `package-lock.json` and `resources.json`.
2. For each commit, oldest first, run `task package`,
   `tooling/prepare-release-archive.py` and `tooling/verify-release-assets.mjs`,
   and move the three files to `<packages>/<version>/`.
3. Run `node tests/e2e/real-update/journey.mjs update <packages>`. A read-only
   `GITHUB_TOKEN` is enough. `probe` in place of `update <packages>` needs no
   package and shows whether the runner lets the journey work at all.

It takes exactly three packages and makes three updates: A from the published
0.5.34, whose archive digest is pinned, to the first; B to the second; C to the
third, with a `SIGKILL` of the desktop during the download, one when the helper
has just started and, if the old version is still there, one when the helper
waits for the exit. A restart that the published version refuses is pressed
again; a refusal of a new version fails. C fails if no kill met the restart.
After each of them it goes on with what the window offers. It installs with
`scripts/install-release.sh`, presses the buttons a person presses, through the
accessibility interface, and prints the time of each step with the windows,
processes, records and requests. An update passes when the new version runs from
`/Applications` with its own window, the records are settled, no application is
left below `installed-updates` but the image that the new version runs from, and
a second start says that it is up to date. Farol removes the others behind its
start, so the journey waits up to three minutes for it. In C this includes the
`staged.app` of an operation that a kill ended.

GitHub itself is not asked: the three hosts resolve to
`tests/e2e/real-update/server.mjs` on the same runner, which answers in the shape
of answers recorded from GitHub at the start of the run, with a certificate that
the runner is made to trust. The journey therefore does not show:

- the new packages on GitHub, its rate limits, or a slow or broken network;
- a download by a browser and the Gatekeeper dialog that follows it: the
  installer uses `curl`, which sets no quarantine attribute;
- trust as a user has it: the Node part of the application gets the certificate
  from `NODE_EXTRA_CA_CERTS`, the Go part from the system keychain;
- a used profile, a ChatGPT sign-in, a connector, a tunnel or work in progress
  during the restart, nor any macOS version but the runner's.

## Activation and observed timing

The pull request checks and the release workflow are active. After a reviewed
candidate is merged, the Lead can exercise build-only preparation. Only after the actual native and owner
gates may Root create the immutable annotated version tag and stage the exact
qualified local files as a private draft, then deliberately dispatch publication
after its tag build succeeds. This page records the
process; it does not perform a push or publish a release.

These durations were observed on hosted runners: four successful pull request
runs on 2026-11-13 (43407174547, 43414121461, 43420233027, 43426987599) and one
tag build on 2026-11-12 (43312057880). They are observations, not qualified
service targets:

| Work                   | Observed duration                                             |
| ---------------------- | ------------------------------------------------------------- |
| `checks` (every PR)    | 2.5–4 minutes                                                 |
| `portable`             | 13.5–17 minutes, single job before the split                  |
| `native`               | 15–16 minutes, single job before the split                    |
| Pull request, all jobs | 16–17 minutes                                                 |
| Tag build job          | 21 minutes: full `task ci` 18.5, `task package` 1, assets 0.2 |
| Tag build runner queue | 5 minutes before the job started                              |

Cache misses, npm/Go downloads, runner queueing and native compiler work can
increase these times. One macOS job runs per source PR and one per release;
PR cancellation reduces stale work. GitHub account capacity still bounds the
number of concurrent macOS jobs. Tag concurrency does not cancel a running
release; GitHub may replace older pending runs in the same concurrency group,
so observe each intended tag run rather than treating a pushed tag as success.
Do not move a published tag or use a rerun to overwrite release assets.

The pull request goal is at most 15 minutes. The observed runs above took
16–17 minutes before the Linux core gate was split off. The first hosted
measurement of the Linux split (`portable` 7.7 and `portable_core` 7.0 minutes,
against 19.1 before) is encouraging; the Mac split that was tried first was not
faster, so `native` is a single job again. Measure each job attempt separately: a cancelled
and retried job is a different attempt, so never sum or average across
attempts. The pull request uses one macOS runner. Native or resource prerequisites can
block a run; do not bypass them to meet the goal.
