# ci-shard: one machine of the split Linux checks

One stored cloud task, fired once per shard. Each fire gets its own fresh
container with this repository cloned. It is development feedback, **not a merge
check**: the merge gate stays the `required` job of the pull request checks in
GitHub.

## Settings

- Model: the smallest available, at the lowest effort.
- Allowed tools: Bash and Monitor only. Disallow PushNotification, SendUserFile,
  RemoteTrigger, CronCreate, ScheduleWakeup, WebFetch, WebSearch and Agent.
- No connectors, no schedule, no webhook, no notifications.
- Source: this repository. The task needs no write access and posts nothing.
- Network: the hosts listed in [the environment notes](../README.md#the-container).

## Stored prompt

```text
Read-only test runner. Do exactly these steps, with no commentary, and edit nothing.
1. Run this Bash command with timeout 600000, with <P> replaced by the fire text, verbatim:
cd "$(git rev-parse --show-toplevel 2>/dev/null || ls -d */.git | head -1 | xargs dirname)"; rm -f /tmp/farol-cloud-run.sh; { timeout -k 10 120 git fetch -q origin main && git show FETCH_HEAD:tooling/cloud-run.sh > /tmp/farol-cloud-run.sh; } 2>/dev/null; if [ -s /tmp/farol-cloud-run.sh ]; then bash /tmp/farol-cloud-run.sh "$(cat <<'FAROL_FIRE_TEXT'
<P>
FAROL_FIRE_TEXT
)"; else echo 'SHARD ?/? FAIL 0 sha=none run=none step=fetch-launcher'; fi
If its last line does not start with "started", reply with its output and stop.
2. Load Monitor (ToolSearch select:Monitor). Monitor, with a description: until [ -s /tmp/farol-cloud/verdict ]; do sleep 60; done; cat /tmp/farol-cloud/verdict
with timeout_ms 1800000. If it expires, re-arm it, at most 5 times. Never sleep or poll yourself.
3. Your final message is the content of /tmp/farol-cloud/verdict, exactly. If it never appeared, reply: SHARD ?/? FAIL 0 sha=none run=none step=no-verdict
```

The fire text reaches the launcher through a quoted here-document, so the shell
expands nothing in it. A fire text with a line that is exactly the closing word
would leave the here-document; only the owner of the task fires it, so this is
an accepted limit.

A cloud session may start in the folder above the checkout, so the command enters
it first.

## Fire and join

The commit must be on the named branch of origin. Print one fire text per shard,
fire the task once with each, and keep each final message in a file:

```sh
node tooling/cloud-verdict.mjs payloads --sha <40-hex> --ref <branch> --shards 4
node tooling/cloud-verdict.mjs join --sha <40-hex> --shards 4 <files>
```

A fire text is `TARGET_SHA=<40-hex> TARGET_REF=<branch> SHARD=K/N RUN=<id>` with
`N` at most 8. Every key is required once; any other word refuses.

`join` passes only when all `N` shards passed on the same commit, run and plan
digest, and prints the three item totals. A shard that did not answer is a failed
run, and so is any line starting with `SHARD` that is not a verdict.

## What the verdict trusts

The split and a shard's record come from the tested commit, as the pull request
checks come from their candidate; the judge from `main` requires only that a
shard claims gate steps, Go packages and test files and passes each exactly once.
A commit that edits the plan can therefore narrow its own run: compare the
`items` totals, and rely on the `required` check for merging.

## The verdict

At most 1000 characters:

```text
SHARD K/N PASS|FAIL <minutes> sha=<12> run=<id> plan=<digest> items=<gates>+<packages>+<files>
failed: <steps>
- <package or file>: <test name>
times: <name>=<seconds> ...
```

The `failed:` and `-` lines appear only on failure, with at most five tests. A
refusal before the run starts, or a check or judge that stalls after it
(`step=verify-timeout`, `step=judge-timeout`), has `step=<reason>` instead of a
plan. Missing,
cut or timed-out evidence is `FAIL`. No other log text leaves the container, and
home paths, addresses and token-like values are cut out of what does. A run is
never repeated by the task; a new run is a new fire.
