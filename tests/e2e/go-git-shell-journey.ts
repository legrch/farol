import { productName } from "../../tooling/harness-identity.ts";
// Test-side package Go/MCP Shell journey. No owner HOME, credentials or provider.
import assert from "node:assert/strict";
import fs from "node:fs/promises";
import path from "node:path";
import { randomUUID } from "node:crypto";
import type { Peer } from "./go-computer-mcp.diagnostics.ts";

// Test-only sequential use of the normal Settings listing and evidence owner.
export async function verifyGitWorkspaceScopes(input: {
  configuration: Pick<
    import("../support/settings.ts").OwnerConfigurationService,
    "snapshot" | "recordComputerVerification"
  >;
  host: {
    publishCurrent(): Promise<unknown>;
    listSettingsWorkspace(
      generation: number,
      workspaceId: string,
      relativePath: string,
    ): Promise<unknown>;
  };
  workspaceIds: readonly string[];
  buildId: string;
  observe: (value: {
    stage: string;
    workspaceId: string;
    generation: number;
    ok: boolean;
    code: string | null;
  }) => Promise<void>;
}) {
  await input.host.publishCurrent();
  for (const workspaceId of input.workspaceIds) {
    const snapshot = input.configuration.snapshot();
    assert.equal(snapshot.status, "ready");
    if (snapshot.status !== "ready") throw Error("SETTINGS_UNAVAILABLE");
    // Every successful check advances policy; carry only freshly read authority.
    const generation = snapshot.settings.computer.generation;
    const selected = snapshot.settings.computer.workspaces.find(
      (w) => w.workspaceId === workspaceId,
    );
    assert.ok(selected?.rootIdentity);
    await input.host.listSettingsWorkspace(generation, workspaceId, ".");
    const recorded = await input.configuration.recordComputerVerification(
      workspaceId,
      {
        profile: "computer.local.write/1",
        runtimeGeneration: `fixture:${input.buildId}`,
        buildId: input.buildId,
        protocol: "mutable-workspace/1",
      },
      {
        rootIdentity: selected.rootIdentity,
        expectedGeneration: generation,
        expectedRoot: selected.root,
      },
    );
    await input.observe({
      stage: "workspace-verification",
      workspaceId,
      generation,
      ok: recorded.ok,
      code: recorded.ok ? null : recorded.error,
    });
    assert.equal(recorded.ok, true);
    await input.host.publishCurrent();
  }
}

export async function runGitShellJourney(input: {
  peer: Pick<Peer, "request" | "call">;
  fixture: {
    home: string;
    writer: string;
    repository: string;
    canary: string;
    expected: Record<string, string>;
  };
  workspaceId: string;
  report: Record<string, unknown>;
  checkpoint: () => Promise<unknown>;
}) {
  const { fixture: f, peer } = input;
  // Model the launcher discovery that needs dirname, pwd and readlink. Both
  // entrypoints live only in the disposable workspace used by this witness.
  await fs.writeFile(
    path.join(f.writer, "brain-like"),
    '#!/usr/bin/env bash\nset -eu\nsource=$0\nif [[ -L $source ]]; then source=$(/usr/bin/readlink "$source"); fi\ndir=$(/usr/bin/dirname "$source")\ncd "$dir"\n/bin/pwd\nprintf "discovery-complete\\n"\n',
    { mode: 0o700 },
  );
  await fs.symlink("brain-like", path.join(f.writer, "brain-link"));
  // Installed Git runs with system attributes disabled. Exercise a real
  // workspace-owned attribute instead of assuming Apple's CLT defaults.
  await fs.writeFile(
    path.join(f.writer, ".gitattributes"),
    "*.swift diff=swift\n",
    {
      mode: 0o600,
    },
  );
  const hooks = path.join(f.home, ".config/git/hooks");
  const policy = path.join(f.repository, "system/hooks");
  await fs.mkdir(policy, { recursive: true, mode: 0o700 });
  await fs.writeFile(
    path.join(policy, "commit-msg"),
    `#!/usr/bin/env python3
from pathlib import Path
import sys
if not Path(sys.argv[1]).read_text().startswith('Work/Fixture: '):
    print('fixture-python-commit-msg-rejected',file=sys.stderr)
    raise SystemExit(1)
`,
    { mode: 0o700 },
  );
  await fs.symlink(
    path.relative(hooks, path.join(policy, "commit-msg")),
    path.join(hooks, "commit-msg"),
  );
  await fs.writeFile(
    path.join(hooks, "pre-commit"),
    `#!/usr/bin/env python3
from pathlib import Path
import json, hashlib, sys
assert json.loads('{"allowed":true}')['allowed']
assert hashlib.sha256(b'fixture').hexdigest()
if Path('.fixture-reject').exists():
    print('fixture-python-pre-commit-rejected',file=sys.stderr)
    raise SystemExit(1)
`,
    { mode: 0o700 },
  );
  const operationId = randomUUID();
  const witness: Record<string, unknown> = {
    operationId,
    state: "start-outcome-unknown",
    limits:
      "Synthetic ordinary configuration and hooks; no owner/installed/ChatGPT proof",
  };
  input.report.gitShell = witness;
  await input.checkpoint();
  const script = `set -eu
stage=launcher
trap 'code=$?; if test "$code" -ne 0; then printf "git-fixture-failed=%s\\n" "$stage" >&2; fi' EXIT
canonical=$(./brain-like)
linked=$(./brain-link)
test "$canonical" = "$linked"
case "$canonical" in *discovery-complete) ;; *) exit 73 ;; esac
stage=user-name
# HOME, PATH and Git configuration are supplied only by the product host.
test "$(git config --get user.name)" = '${productName} Fixture Author'
stage=xdg-config
test "$(git config --get farolFixture.xdg)" = xdg-config-read
stage=relative-include
test "$(git config --get farolFixture.included)" = relative-include-read
stage=conditional-include
test "$(git config --get farolFixture.conditional)" = linked-worktree-include-read
stage=worktree-config
test "$(git config --worktree --get farolFixture.worktree)" = only-this-worktree
stage=attributes
test "$(git check-attr diff -- fixture.swift)" = 'fixture.swift: diff: swift'
stage=commit-and-hooks
base=$(git rev-parse HEAD)
printf 'foreign staged\\n' > foreign.txt
printf 'owned unstaged\\n' > owned.txt
git add foreign.txt owned.txt
git restore --staged -- owned.txt
test "$(git diff --cached --name-only)" = foreign.txt
test "$(cat owned.txt)" = 'owned unstaged'
git add owned.txt
git commit --only -qm 'Work/Fixture: verify ordinary Git hooks' -- owned.txt
head=$(git rev-parse HEAD)
test "$head" != "$base"
test "$(git diff --cached --name-only)" = foreign.txt
test "$(git show --format= --name-only HEAD)" = owned.txt
printf 'next owned\\n' > owned.txt
git add owned.txt
if result=$(git commit --only -qm invalid -- owned.txt 2>&1); then exit 71; else test "$?" = 1; fi
test "$result" = fixture-python-commit-msg-rejected
test "$(git rev-parse HEAD)" = "$head"
printf 'reject\\n' > .fixture-reject
if result=$(git commit --only -qm 'Work/Fixture: must reject pre-commit' -- owned.txt 2>&1); then exit 72; else test "$?" = 1; fi
test "$result" = fixture-python-pre-commit-rejected
test "$(git rev-parse HEAD)" = "$head"
printf 'git-shell-accepted=%s\\n' "$head"
`;
  const reply = await peer.request("tools/call", {
    name: "computer_shell_start",
    arguments: {
      operationId,
      workspaceId: input.workspaceId,
      relativeCwd: path.relative(f.home, f.writer),
      write: true,
      command: script,
    },
  });
  const start = reply.structuredContent;
  assert.ok(start && typeof start === "object" && !Array.isArray(start));
  const admission = start as Record<string, unknown>;
  // Retain the original closed response before any expectation can throw.
  // A transport response alone cannot establish that an effect was absent.
  witness.admission = {
    isError: reply.isError === true,
    status: typeof admission.status === "string" ? admission.status : "unknown",
    code:
      typeof admission.code === "string" &&
      /^[A-Z][A-Z0-9_]{0,79}$/u.test(admission.code)
        ? admission.code
        : null,
  };
  witness.state =
    admission.status === "refused"
      ? "original-start-refused-never-retry"
      : admission.status === "ok"
        ? "original-start-response"
        : "original-start-unconfirmed-never-retry";
  await input.checkpoint();
  assert.equal(reply.isError === true, false);
  assert.equal(admission.status, "ok");
  const data = admission.data as Record<string, unknown>;
  assert.equal(data.operationId, operationId);
  assert.ok(typeof data.handle === "string");
  witness.handle = data.handle;
  witness.state = "running";
  await input.checkpoint();
  const stopAt = Date.now() + 30000;
  let stdoutOffset = 0,
    stderrOffset = 0,
    stdout = "",
    stderr = "";
  while (Date.now() < stopAt) {
    const result = await peer.call("computer_shell_read", {
      operationId,
      handle: data.handle,
      stdoutOffset,
      stderrOffset,
    });
    assert.equal(result.status, "ok");
    const observed = result.data as Record<string, unknown>;
    assert.equal(observed.operationId, operationId);
    const page = (value: unknown, offset: number, next: unknown) => {
      assert.equal(typeof value, "string");
      assert.equal(typeof next, "string");
      assert.match(next as string, /^(?:0|[1-9][0-9]*)$/u);
      const bytes = Buffer.from(value as string, "base64");
      assert.equal(bytes.toString("base64"), value);
      const end = Number(next);
      assert.ok(Number.isSafeInteger(end) && end <= 4 * 1024 * 1024);
      assert.equal(end - offset, bytes.length);
      return { text: bytes.toString("utf8"), end };
    };
    assert.equal(observed.stdoutOffset, String(stdoutOffset));
    assert.equal(observed.stderrOffset, String(stderrOffset));
    const out = page(observed.stdoutBase64, stdoutOffset, observed.stdoutNext);
    const err = page(observed.stderrBase64, stderrOffset, observed.stderrNext);
    stdout += out.text;
    stderr += err.text;
    stdoutOffset = out.end;
    stderrOffset = err.end;
    assert.ok(stdout.length + stderr.length <= 65536);
    witness.last = observed;
    if (observed.state === "exited" && observed.outputDrained === true) {
      witness.state = "terminal-observed";
      await input.checkpoint();
      assert.equal(observed.exitCode, 0, stderr);
      assert.equal(stderr, "");
      const match = /^git-shell-accepted=([a-f0-9]{40})\n$/u.exec(stdout);
      assert.ok(match);
      witness.commit = match[1];
      const ref = await fs.readFile(
        path.join(f.repository, ".git/refs/heads/fixture-worker"),
        "utf8",
      );
      assert.equal(ref.trim(), match[1]);
      assert.equal(await fs.readFile(f.canary, "utf8"), f.expected.outside);
      witness.state = "passed-package-go-shell-git";
      await input.checkpoint();
      return;
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  witness.state = "original-operation-unconfirmed-never-retry";
  await input.checkpoint();
  throw Error("ORIGINAL_SHELL_OUTCOME_UNKNOWN");
}

// Same built Go/MCP process owner, one original start and one cancel request.
// A cancellation ACK is followed by readback; it is never terminal proof alone.
export async function runShellControlJourney(input: {
  peer: Pick<Peer, "call" | "request">;
  workspaceId: string;
  relativeCwd: string;
  report: Record<string, unknown>;
  checkpoint: () => Promise<unknown>;
}) {
  const operationId = randomUUID();
  const cancelOperationId = randomUUID();
  const witness: Record<string, unknown> = {
    operationId,
    cancelOperationId,
    state: "start-intent",
  };
  input.report.shellControl = witness;
  await input.checkpoint();
  const started = await input.peer.call("computer_shell_start", {
    operationId,
    workspaceId: input.workspaceId,
    relativeCwd: input.relativeCwd,
    write: false,
    command: `exec python3 -B -c 'import time; print("cancel-ready", flush=True); time.sleep(20)'`,
  });
  witness.admission = { status: started.status, code: started.code ?? null };
  await input.checkpoint();
  assert.equal(started.status, "ok");
  const target = started.data as Record<string, unknown>;
  assert.ok(target && typeof target.handle === "string");
  const handle = target.handle;
  witness.handle = handle;
  const read = async () => {
    const response = await input.peer.call("computer_shell_read", {
      operationId,
      handle,
      stdoutOffset: 0,
      stderrOffset: 0,
    });
    assert.equal(response.status, "ok");
    const observed = response.data as Record<string, unknown>;
    assert.equal(observed.operationId, operationId);
    assert.equal(observed.handle, handle);
    witness.last = observed;
    return observed;
  };
  let ready = false;
  const readyDeadline = Date.now() + 5000;
  while (Date.now() < readyDeadline) {
    const observed = await read();
    assert.notEqual(
      observed.state,
      "exited",
      "SHELL_CONTROL_EXITED_BEFORE_CANCEL",
    );
    assert.equal(typeof observed.stdoutBase64, "string");
    if (
      Buffer.from(observed.stdoutBase64 as string, "base64").toString(
        "utf8",
      ) === "cancel-ready\n"
    ) {
      assert.equal(observed.state, "running");
      ready = true;
      break;
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  assert.ok(ready, "SHELL_CANCEL_READINESS_UNCONFIRMED");
  witness.state = "cancel-intent";
  await input.checkpoint();
  const cancellationReply = await input.peer.request("tools/call", {
    name: "computer_shell_cancel",
    arguments: { operationId, handle, cancelOperationId },
  });
  witness.cancellation = {
    isError: cancellationReply.isError === true,
    response: cancellationReply.structuredContent,
  };
  await input.checkpoint();
  assert.equal(cancellationReply.isError === true, false);
  const cancelled = cancellationReply.structuredContent as Record<
    string,
    unknown
  >;
  assert.equal(cancelled.status, "ok");
  const ack = cancelled.data as Record<string, unknown>;
  assert.equal(ack.cancelOperationId, cancelOperationId);
  assert.equal(ack.status, "requested");
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    const observed = await read();
    if (observed.state === "exited" && observed.outputDrained === true) {
      assert.equal(observed.rootWaited, true);
      assert.equal(observed.cancelRequested, true);
      assert.ok(
        Number.isInteger(observed.exitSignal) &&
          (observed.exitSignal as number) > 0,
      );
      // The watchdog confirms the owned process group separately from the
      // root Wait. Descendants outside that group are not covered.
      assert.equal(observed.groupCleanup, "confirmed");
      assert.equal(observed.descendantCleanup, "unverified");
      witness.scope = "owned-root-and-group; descendants unverified";
      witness.state = "passed-owned-group-cancel-readback";
      await input.checkpoint();
      return;
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  witness.state = "original-cancellation-unconfirmed-never-retry";
  await input.checkpoint();
  throw Error("ORIGINAL_SHELL_CANCEL_OUTCOME_UNKNOWN");
}
