# Cloud environment

Farol's full Linux checks can run in Claude Code cloud containers, split over
several machines. This is development feedback for a pushed commit, **not a merge
check**: the merge gate stays the `required` job of the pull request checks in
GitHub. The order of checks is in
[CI](../../docs/development/ci.md#linux-checks-in-cloud-shards).

## The parts

| File                                                           | Runs from         | Does                                                           |
| -------------------------------------------------------------- | ----------------- | -------------------------------------------------------------- |
| [`tooling/cloud-run.sh`](../../tooling/cloud-run.sh)           | `main`            | Reads the fire text, checks out the commit, starts the run     |
| [`tooling/cloud-prepare.sh`](../../tooling/cloud-prepare.sh)   | `main`            | Installs what `setup-ci` pins, drops to an ordinary user       |
| [`tooling/cloud-shard.mjs`](../../tooling/cloud-shard.mjs)     | the tested commit | Runs one part of `task ci:cloud` and records it                |
| [`tooling/cloud-shards.mjs`](../../tooling/cloud-shards.mjs)   | the tested commit | The split: every step, Go package and test file exactly once   |
| [`tooling/cloud-verdict.mjs`](../../tooling/cloud-verdict.mjs) | `main`; locally   | Judges one shard; prints the fire texts and joins the verdicts |

The stored task is described in [routines/ci-shard.md](routines/ci-shard.md). Its
model reads no log: scripts decide, the model starts them, waits and repeats the
verdict.

## The container

The scripts assume Ubuntu 24.04 on x86_64 with root, a clone of this repository
as the working directory, the cloud's proxy CA, and network access to origin,
`nodejs.org`, `registry.npmjs.org` and `proxy.golang.org`. Git, a Go able to
fetch another toolchain, `flock` and `runuser` come with the image; missing
build tools are installed with `apt-get`. The launcher refuses any host that is
not a Linux cloud container, and the preparation does so again.

Nothing is cached between runs: each fire is a fresh container, which installs
Node 24 (checked against the SHA-256 list nodejs.org publishes), the pinned Go
toolchain (verified by the Go checksum database), npm dependencies, the Go
modules, `task` and `gitleaks`.

## Changing what runs

A step added to `task ci:cloud` must also be added to
`tooling/cloud-shards.mjs`; `tests/tooling/cloud-shards.test.mjs` fails until it
is. New Go packages and test files are planned without any change. The seconds
in that file only steer the balance; replace them with what
`node tooling/cloud-verdict.mjs join` prints.

The launcher, preparation and judge come from `main`, so a change to them takes
effect after it is merged.
