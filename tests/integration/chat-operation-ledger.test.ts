import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { afterAll, beforeAll, expect, it } from "vitest";
import type { LedgerAnswer } from "../../apps/desktop/bridge/chat/operation";
import {
  createOperationLedger,
  type LedgerBridge,
  type OperationLedger,
} from "../../apps/desktop/chat/task/ledger";
import {
  recoverChatGptTask,
  recoveredOperations,
} from "../../apps/desktop/chat/task/recover";
import { createRetainedConversation } from "../../apps/desktop/chat/history/retained";
import { createConfigurationChatgpt } from "../../apps/desktop/configuration/chatgpt";
import {
  startDesktopGoCore,
  type DesktopGoCore,
} from "../../apps/desktop/core/host";
import { launchSettings } from "../../apps/desktop/core/launch";
import type { ChatTaskPage } from "../../apps/desktop/bridge/wire";
import {
  OwnerConfigurationService as ProductConfigurationService,
  ProductSettingsStore,
} from "../support/settings";
import type { ChatGptTaskJournalRecord } from "../../apps/desktop/chatgpt/record";
import type { BuildIdentity } from "../../apps/desktop/ipc/shell/identity";
import { scriptedChatgptPorts } from "../support/chatgpt-configuration-ports";
import { engineChild } from "../support/engine-child";

// The desktop's ledger side over the real host, pipes and Go process, with a
// process per start and disposable state. No Electron, provider or profile.
let root: string;
let artifactRoot: string;
let artifact: unknown;
const build: BuildIdentity = {
  schema: 1,
  product: "Farol",
  version: "0.0.0",
  bundleId: "io.github.legrch.farol",
  updateChannel: "local-preview-only",
  builtAt: "2026-10-04T00:00:00.000Z",
  sourceCommit: "b".repeat(40),
  sourceTreeDigest: "c".repeat(64),
  sourceDirty: false,
  buildId: "a".repeat(64),
};
beforeAll(() => {
  // The desktop core host runs on darwin/arm64 only.
  if (process.platform !== "darwin" || process.arch !== "arm64")
    throw new Error("DARWIN_ARM64_HOST_TEST_REQUIRED");
  const parent = path.resolve("_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  root = fs.realpathSync(fs.mkdtempSync(path.join(parent, "go-ledger-")));
  artifactRoot = path.join(root, "artifact");
  fs.mkdirSync(artifactRoot, { mode: 0o700 });
  const executable = path.join(artifactRoot, "farol-backend");
  execFileSync(
    "go",
    [
      "build",
      "-ldflags",
      `-X github.com/legrch/farol/apps/engine/boot.BuildID=${build.buildId}`,
      "-o",
      executable,
      "./apps/engine/cmd/farol",
    ],
    {
      timeout: 120_000,
      env: {
        ...process.env,
        GOTOOLCHAIN: "local",
        GOPROXY: "off",
        GOSUMDB: "off",
        GOAUTH: "off",
      },
    },
  );
  const bytes = fs.readFileSync(executable);
  artifact = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: build.buildId,
      sourceSHA: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      platform: { goos: "darwin", goarch: "arm64" },
    },
    binary: {
      path: "farol-backend",
      size: bytes.length,
      sha256: createHash("sha256").update(bytes).digest("hex"),
    },
  };
  fs.writeFileSync(
    path.join(artifactRoot, "core-artifact.json"),
    JSON.stringify(artifact),
  );
}, 150_000);
afterAll(() => {
  if (root) fs.rmSync(root, { recursive: true, force: true });
});

type Profile = Readonly<{ state: string; home: string }>;
function profile(): Profile {
  const base = fs.mkdtempSync(path.join(root, "profile-"));
  const value = {
    state: path.join(base, "state"),
    home: path.join(base, "home"),
  };
  fs.mkdirSync(value.state, { mode: 0o700 });
  fs.mkdirSync(value.home, { mode: 0o700 });
  return value;
}
const sharedFile = (at: Profile) =>
  path.join(at.state, "chatgpt-task-journal", "chatgpt-task-journal.json");

const forbidden = async (): Promise<never> => {
  throw new Error("PROVIDER_FORBIDDEN");
};

/** One core process over the profile; it ends when `work` does. */
async function run<T>(
  at: Profile,
  work: (
    ledger: OperationLedger,
    bridge: LedgerBridge,
    host: DesktopGoCore,
    configuration: ProductConfigurationService,
  ) => Promise<T>,
  // How a Go build starts: nothing of an earlier process is taken as drained.
  fresh = false,
): Promise<T> {
  // A core retires only with its settings store connected, as at a real start.
  const configuration: ProductConfigurationService =
    new ProductConfigurationService(
      new ProductSettingsStore({ root: at.state }),
    );
  await configuration.initialize();
  const host: DesktopGoCore = await startDesktopGoCore({
    previousHostDrainConfirmed: !fresh,
    ...(fresh ? { startupPurpose: "fresh" as const } : {}),
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot: at.state,
    // As the product composes it: the state directory goes to the core.
    home: at.home,
    ...launchSettings(configuration),
    browser: () => ({
      driver: {
        prepare: forbidden,
        verifySend: forbidden,
        send: forbidden,
        observe: forbidden,
        cancel: forbidden,
        dispose: forbidden,
      },
      withdraw: () => undefined,
    }),
  });
  configuration.attachDocuments(host.documents);
  try {
    return await work(
      createOperationLedger(() => host.operations, "persist:farol-dev-chatgpt"),
      host.operations,
      host,
      configuration,
    );
  } finally {
    await host.close();
  }
}

/** The recovery of a desktop start, as boot orders it. */
async function recover(ledger: OperationLedger, fresh = false) {
  let retained: ChatGptTaskJournalRecord | null = null;
  await recoverChatGptTask<ChatGptTaskJournalRecord>({
    recover: async () =>
      (await recoveredOperations(ledger, false, fresh))[0] ?? null,
    setRecoverableTask: (task) => {
      retained = task;
    },
  });
  const deep = await recoveredOperations(ledger, true, fresh);
  return {
    retained: retained as ChatGptTaskJournalRecord | null,
    deep,
  };
}

function acknowledgeThroughHandler(
  ledger: OperationLedger,
  operationId: string,
) {
  const handler = createConfigurationChatgpt(
    scriptedChatgptPorts({
      operationLedger: ledger,
      recoverableChatGptTask: () => null,
      configurationFailure: (code) => ({ ok: false, code }) as never,
    }),
  );
  return handler.configureAdmittedChatgpt({
    kind: "chatgpt.ack-task-result",
    operationId,
  }) as unknown as Promise<{ ok: boolean; code: string }>;
}

const completed = {
  state: "completed",
  code: null,
  deltaCount: 2,
  observedCharacters: 9,
} as const;
const interrupted = {
  state: "outcome_unknown",
  code: "CHATGPT_TASK_INTERRUPTED_AFTER_INTENT",
};
const done = <T>(answer: LedgerAnswer<T>): T => {
  if (answer.status !== "done")
    throw new Error(`${answer.status}:${answer.code}`);
  return answer.value;
};

// The shared journal's preview and intent are Go's task owner's: the app
// has no caller of them, so these tests ask that owner directly.
const facts = {
  buildId: build.buildId,
  settings: {
    reviewRequired: false,
    account: "a".repeat(64),
    accountBuildId: build.buildId,
    computerGeneration: "1",
    workspaces: [],
  },
};

function attach(
  host: DesktopGoCore,
  at: Profile,
  operationId: string = randomUUID(),
) {
  const file = path.join(at.home, `${randomUUID()}.txt`);
  fs.writeFileSync(file, "private", { mode: 0o600, flag: "wx" });
  return host.preparedTasks.prepare({
    operationId,
    kind: "attachment",
    facts,
    paths: [{ path: file }],
  });
}

const submit = (host: DesktopGoCore, operationId: string) =>
  host.preparedTasks.submit({ operationId, facts, saved: true });

// The page of a permitted Send ended: the desktop's one command over it.
const ends = async (
  host: DesktopGoCore,
  operationId: string,
  page?: ChatTaskPage,
) =>
  done(
    await host.preparedTasks.finish({
      operationId,
      state: "completed",
      deltaCount: String(completed.deltaCount),
      observedCharacters: String(completed.observedCharacters),
      ...(page ? { page } : {}),
    }),
  );

// A whole task that leaves its conversation at this address.
async function converses(
  ledger: OperationLedger,
  host: DesktopGoCore,
  at: Profile,
  owner: ReturnType<typeof createRetainedConversation>,
  address: string,
) {
  const operationId = randomUUID();
  done(await attach(host, at, operationId));
  expect(done(await submit(host, operationId)).granted).toBe(true);
  await expect(
    owner.retain(
      "completed",
      async (keep) =>
        (
          await ends(
            host,
            operationId,
            keep ? { routed: true, address } : undefined,
          )
        ).saved,
    ),
  ).resolves.toBe("retained");
  done(await ledger.acknowledge(null, operationId));
}

/** Whether any call of the desktop still grants a Send of a stored operation. */
async function granted(
  ledger: OperationLedger,
  host: DesktopGoCore,
  operationId: string,
) {
  const answers = [
    await ledger.permit(operationId),
    await submit(host, operationId),
  ] as const;
  return (
    answers[0].status === "done" ||
    (answers[1].status === "done" && answers[1].value.granted)
  );
}

// One record as both journals hold it.
const journaled = (operationId: string, phase: string, state: string | null) =>
  Buffer.from(
    JSON.stringify({
      schema: 1,
      operationId,
      kind: "readonly",
      phase,
      createdAt: "2026-10-27T01:00:00.000Z",
      updatedAt: "2026-10-27T01:00:00.000Z",
      result:
        state === null
          ? null
          : {
              state,
              code: state === "outcome_unknown" ? interrupted.code : null,
              deltaCount: 0,
              observedCharacters: 0,
              attachmentCount: 0,
              totalBytes: 0,
              stagingCleanup: null,
            },
    }) + "\n",
  );

// A file the TypeScript journal wrote, one for each phase.
function oldFile(
  at: Profile,
  phase: string,
  state: string | null,
): { operationId: string; bytes: Buffer } {
  const operationId = randomUUID();
  const bytes = journaled(operationId, phase, state);
  fs.mkdirSync(path.dirname(sharedFile(at)), { mode: 0o700 });
  fs.writeFileSync(sharedFile(at), bytes, { mode: 0o600, flag: "wx" });
  return { operationId, bytes };
}

it("publishes an interrupted result to Setup once across restart and acknowledgement", async () => {
  const at = profile();
  const { operationId } = oldFile(at, "dispatch_intent", null);
  let revision = 0;
  for (const start of [1, 2]) {
    await run(at, async (ledger, _bridge, _host, configuration) => {
      const answer = await recover(ledger);
      expect(answer.retained?.operationId).toBe(operationId);
      await configuration.refresh();
      const view = configuration.snapshot();
      if (view.status !== "ready") throw new Error(view.error);
      expect(view.settings.setup.chatgpt.outcomeUnknown).toBe(true);
      expect(view.settings.setup.chatgpt.observedAt).toBe(
        answer.retained?.updatedAt,
      );
      if (start === 1) {
        revision = view.settings.revision;
        return;
      }
      expect(view.settings.revision).toBe(revision);
      done(await ledger.acknowledge(null, operationId));
      await configuration.refresh();
      expect(configuration.snapshot()).toMatchObject({
        settings: { revision },
      });
    });
  }
}, 60000);

it.each([
  ["dispatch_intent", null],
  ["result_retained", "outcome_unknown"],
  ["result_retained", "completed"],
] as const)(
  "keeps an old %s / %s file across two fresh starts",
  async (phase, state) => {
    const at = profile();
    const { operationId, bytes } = oldFile(at, phase, state);
    const before = fs.statSync(sharedFile(at), { bigint: true });
    for (let start = 0; start < 2; start++)
      await run(at, async (ledger, _bridge, host) => {
        const started = await recover(ledger, true);
        expect(started.retained).toBeNull();
        expect(await acknowledgeThroughHandler(ledger, operationId)).toEqual({
          ok: false,
          code: "CHATGPT_TASK_JOURNAL_FAILED",
        });
        expect(await granted(ledger, host, operationId)).toBe(false);
        // The closed journal takes no new task either.
        expect((await attach(host, at)).status).toBe("refused");
      });
    expect(fs.readFileSync(sharedFile(at))).toEqual(bytes);
    const after = fs.statSync(sharedFile(at), { bigint: true });
    for (const key of ["ino", "size", "mtimeNs"] as const)
      expect(after[key]).toBe(before[key]);
  },
  60_000,
);

it.each([
  ["prepared", null],
  ["delivery_acknowledged", "completed"],
  ["delivery_acknowledged", "outcome_unknown"],
] as const)(
  "takes a new operation after a fresh start over an old %s / %s file",
  async (phase, state) => {
    const at = profile();
    const { operationId, bytes } = oldFile(at, phase, state);
    const next = randomUUID();
    await run(
      at,
      async (ledger, _bridge, host) => {
        const started = await recover(ledger, true);
        expect(started.retained).toBeNull();
        expect(done(await ledger.read(null))?.phase).toBe(
          "delivery_acknowledged",
        );
        // Only the preview is rewritten; a delivered record is only read.
        expect(fs.readFileSync(sharedFile(at)).equals(bytes)).toBe(
          phase !== "prepared",
        );
        expect(await granted(ledger, host, operationId)).toBe(false);
        done(await attach(host, at, next));
        expect(done(await submit(host, next)).granted).toBe(true);
        done((await ends(host, next)).record);
        done(await ledger.acknowledge(null, next));
      },
      true,
    );
    await run(
      at,
      async (ledger, _bridge, host) => {
        await recover(ledger, true);
        done(await attach(host, at));
      },
      true,
    );
  },
  60_000,
);

it.each([
  ["prepared", null, "delivery_acknowledged", null],
  ["dispatch_intent", null, "result_retained", "outcome_unknown"],
  ["result_retained", "outcome_unknown", "result_retained", "outcome_unknown"],
  ["result_retained", "completed", "result_retained", "completed"],
  ["delivery_acknowledged", "completed", "delivery_acknowledged", null],
] as const)(
  "recovers an old %s / %s file and never sends it again",
  async (phase, state, next, delivered) => {
    const at = profile();
    const { operationId } = oldFile(at, phase, state);
    for (let start = 0; start < 2; start++)
      await run(at, async (ledger, _bridge, host) => {
        const started = await recover(ledger);
        expect(started.retained?.result?.state ?? null).toBe(delivered);

        expect(done(await ledger.read(null))?.phase).toBe(next);
        expect(await granted(ledger, host, operationId)).toBe(false);
      });
  },
  60_000,
);

it("keeps a new journal open for a fresh start without history", async () => {
  const at = profile();
  await run(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const operationId = randomUUID();
    done(await attach(host, at, operationId));
    expect(done(await submit(host, operationId)).granted).toBe(true);
  });
});

const attemptFile = (at: Profile, operationId: string) =>
  path.join(at.state, `deep-test-${operationId}.json`);

// No connector runs in these profiles, so Go begins no check in them.
it("begins no check that no connector can carry, and stores nothing of it", async () => {
  const at = profile();
  const operationId = randomUUID();
  await run(at, async (ledger, _bridge, host) => {
    await recover(ledger);
    const refused = (code: string) => ({ status: "refused", code });
    // Go has to conclude first what an earlier version left of the fence.
    expect(
      await ledger.begin(operationId, "deep", { appName: null, unread: false }),
    ).toEqual(refused("CONNECTION_CHECK_SETUP_UNRESOLVED"));
    await host.liveTasks.recover();
    expect(
      await ledger.begin(operationId, "deep", { appName: null, unread: false }),
    ).toEqual(refused("CONNECTION_CHECK_CONNECTOR_NOT_SET_UP"));
    expect((await ledger.permit(operationId)).status).toBe("refused");
    expect(done(await ledger.read(operationId))).toBeNull();
  });
  expect(fs.existsSync(attemptFile(at, operationId))).toBe(false);
});

// The shared journal and one deep test attempt go through the same phases. The
// attempt is put there as a run left it, since only a running connector begins
// one: tests/engine/check_test.go runs that.
it.each([false, true])(
  "recovers each phase a run was stopped in (deep=%s)",
  async (deep) => {
    for (const stoppedIn of [
      "prepared",
      "dispatch_intent",
      "result_retained",
      "delivery_acknowledged",
    ]) {
      const at = profile();
      const operationId = randomUUID();
      if (deep)
        fs.writeFileSync(
          attemptFile(at, operationId),
          journaled(
            operationId,
            stoppedIn,
            stoppedIn === "prepared" || stoppedIn === "dispatch_intent"
              ? null
              : "completed",
          ),
          { mode: 0o600, flag: "wx" },
        );
      else
        await run(at, async (ledger, _bridge, host) => {
          await recover(ledger);
          done(await attach(host, at, operationId));
          if (stoppedIn === "prepared") return;
          expect(done(await submit(host, operationId)).granted).toBe(true);
          if (stoppedIn === "dispatch_intent") return;
          done((await ends(host, operationId)).record);
          if (stoppedIn === "result_retained") return;
          done(await ledger.acknowledge(null, operationId));
        });
      await run(at, async (ledger, _bridge, host) => {
        const started = await recover(ledger);
        const waiting = deep
          ? (started.deep[0] ?? null)
          : (started.retained ?? null);
        if (stoppedIn === "dispatch_intent")
          expect(waiting?.result).toMatchObject(interrupted);
        else if (stoppedIn === "result_retained")
          expect(waiting?.result).toMatchObject(
            deep ? { state: "completed" } : completed,
          );
        else expect(waiting).toBeNull();
        if (deep)
          expect((await ledger.permit(operationId)).status).not.toBe("done");
        else expect(await granted(ledger, host, operationId)).toBe(false);
      });
    }
  },
  60_000,
);

it("takes no change in a core that the desktop start did not recover", async () => {
  const at = profile();
  const operationId = randomUUID();
  await run(at, async (ledger, _bridge, host) => {
    await recover(ledger);
    done(await attach(host, at, operationId));
  });
  const bytes = fs.readFileSync(sharedFile(at));
  await run(at, async (ledger, _bridge, host) => {
    expect(await attach(host, at)).toEqual({
      status: "refused",
      code: "CHATGPT_TASK_JOURNAL_FAILED",
    });
    expect(await granted(ledger, host, operationId)).toBe(false);
    expect(done(await ledger.read(null))?.phase).toBe("prepared");
  });
  expect(fs.readFileSync(sharedFile(at))).toEqual(bytes);
});

it("recovers once in a core process", async () => {
  await run(profile(), async (ledger) => {
    await recover(ledger);
    expect((await ledger.recover(false, false)).status).toBe("refused");
    expect((await ledger.recover(true, false)).status).toBe("refused");
  });
});

it("permits one Send when two callers ask for the same operation", async () => {
  const at = profile();
  await run(at, async (ledger, _bridge, host) => {
    await recover(ledger);
    const operationId = randomUUID();
    done(await attach(host, at, operationId));
    const permits = await Promise.all([
      submit(host, operationId),
      submit(host, operationId),
      submit(host, operationId),
    ]);
    expect(permits.map((permit) => permit.status).sort()).toEqual([
      "done",
      "unknown",
      "unknown",
    ]);
  });
});

it("sends nothing over an intent whose answer was lost and keeps it unknown", async () => {
  const at = profile();
  const operationId = randomUUID();
  await run(at, async (ledger, _bridge, host) => {
    await recover(ledger);
    done(await attach(host, at, operationId));
    // Go stored the intent; nobody uses its answer.
    await submit(host, operationId);
  });
  await run(at, async (ledger, _bridge, host) => {
    expect((await recover(ledger)).retained?.result).toMatchObject(interrupted);
    expect(await granted(ledger, host, operationId)).toBe(false);
  });
});

// The other record the same process keeps for the chat window.
it("keeps the saved conversation across core processes", async () => {
  const at = profile();
  const address = "https://chatgpt.com/c/12345678-abcd";
  await run(at, async (ledger, _bridge, host) => {
    await recover(ledger);
    const owner = createRetainedConversation(() => host.retainedConversation);
    await expect(owner.recover(null)).resolves.toBeNull();
    await converses(ledger, host, at, owner, address);
  });
  await run(at, async (_ledger, _bridge, host) => {
    const owner = createRetainedConversation(() => host.retainedConversation);
    await expect(owner.recover(null)).resolves.toBe(address);
    await expect(owner.remove()).resolves.toEqual({ dismissed: null });
    expect(owner.view()).toBe("new");
  });
});

// The record beside the ledger, and its owner over one core.
const older = "https://chatgpt.com/c/12345678-abcd";
const recordFile = (at: Profile) =>
  path.join(at.state, "chatgpt-conversation", "chatgpt-conversation.json");
const stored = (file: string) => JSON.parse(fs.readFileSync(file, "utf8"));
const conversation = (host: DesktopGoCore) =>
  createRetainedConversation(() => host.retainedConversation);
// Every start of a Go build recovers the ledger fresh, changing nothing.
const starts = (at: Profile, work: Parameters<typeof run<void>>[1]) =>
  run(at, work, true);

// A core killed between a task and its record: the record still names an older
// chat and the ledger holds an intent. It names that operation.
async function lostBeforeTheRecord(at: Profile): Promise<string> {
  const operationId = randomUUID();
  let killed = false;
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await owner.recover(null);
    await converses(ledger, host, at, owner, older);
    done(await attach(host, at, operationId));
    expect(done(await submit(host, operationId)).granted).toBe(true);
    const child = engineChild(host["client"]);
    const gone = new Promise((resolve) => child.once("exit", resolve));
    child.kill("SIGKILL");
    await gone;
    killed = true;
  }).catch((error: unknown) => {
    if (!killed) throw error;
  });
  expect(stored(recordFile(at))).toMatchObject({ state: "retained" });
  return operationId;
}

// The next start must not open the older chat as the current one, and a reset
// made then must stay made.
it("asks for a review after a core lost between a task and its record", async () => {
  const at = profile();
  const record = recordFile(at);
  const operationId = await lostBeforeTheRecord(at);
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await expect(owner.recover(null)).resolves.toBeNull();
    expect(owner.view()).toBe("review_required");
  });
  expect(stored(record)).toMatchObject({ state: "unresolved", operationId });
  const reviewed = fs.readFileSync(record);
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await owner.recover(null);
    expect(owner.view()).toBe("review_required");
    expect(fs.readFileSync(record)).toEqual(reviewed);
    await expect(owner.remove()).resolves.toEqual({ dismissed: operationId });
  });
  expect(stored(sharedFile(at))).toMatchObject({
    operationId,
    phase: "delivery_acknowledged",
  });
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await owner.recover(null);
    expect(owner.view()).toBe("new");
  });
  expect(fs.existsSync(record)).toBe(false);
}, 60_000);

// The dismissal is written before the record is removed. A record that then
// stays is not a refused reset: nothing is known of it for the rest of the run.
it("leaves the conversation unproven where the record outlives the dismissal", async () => {
  const at = profile();
  const record = recordFile(at);
  const operationId = await lostBeforeTheRecord(at);
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await owner.recover(null);
    const reviewed = fs.readFileSync(record);
    // A record that others can read is not removed.
    fs.chmodSync(record, 0o644);
    await expect(owner.remove()).resolves.toBeNull();
    expect(fs.readFileSync(record)).toEqual(reviewed);
    expect(stored(sharedFile(at))).toMatchObject({
      operationId,
      phase: "delivery_acknowledged",
    });
    // No task is admitted, no second reset leaves
    // and Quit does not confirm its saves.
    expect(owner.view()).toBe("unavailable");
    expect(owner.refusal()).toBe("CHATGPT_CONVERSATION_STATE_FAILED");
    expect(owner.holds(owner.mark())).toBe(false);
    await expect(owner.remove()).resolves.toBeNull();
    await expect(owner.saved()).resolves.toBe(false);
    await expect(
      owner.seal(Date.now() + 5_000, Promise.resolve()),
    ).rejects.toThrow("CHATGPT_CONVERSATION_STATE_FAILED");
  });
  fs.chmodSync(record, 0o600);
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await owner.recover(null);
    expect(owner.view()).toBe("review_required");
    // The dismissal of the refused reset stands: there is none to name.
    await expect(owner.remove()).resolves.toEqual({ dismissed: null });
    expect(owner.view()).toBe("new");
  });
  expect(fs.existsSync(record)).toBe(false);
}, 60_000);

// A finished task nobody acknowledged: the reset names what it dismissed, and
// the desktop holds no result of it to deliver.
it("forgets a finished result that a reset dismissed", async () => {
  const at = profile();
  await starts(at, async (ledger, _bridge, host) => {
    await recover(ledger, true);
    const owner = conversation(host);
    await owner.recover(null);
    const operationId = randomUUID();
    done(await attach(host, at, operationId));
    expect(done(await submit(host, operationId)).granted).toBe(true);
    const kept = done((await ends(host, operationId)).record);
    let waiting: ChatGptTaskJournalRecord | null = kept;
    const handler = createConfigurationChatgpt(
      scriptedChatgptPorts({
        operationLedger: ledger,
        retainedConversation: owner,
        desktopAdmission: {
          occupied: () => false,
          reserveAdmitted: () => ({ refusal: async () => null, release() {} }),
        } as never,
        configuration: () =>
          ({
            snapshot: () => ({
              status: "error",
              error: "SETTINGS_READ_FAILED",
            }),
          }) as never,
        chatGptRoute: () => ({ resetConversation: () => {} }) as never,
        pendingChatGptReadonlyTask: () => null,
        recoverableChatGptTask: () => waiting,
        setRecoverableChatGptTask: (task) => {
          waiting = task;
        },
        configurationFailure: (code) => ({ ok: false, code }) as never,
      }),
    );
    await handler.configureAdmittedChatgpt({
      kind: "chatgpt.reset-conversation",
    });
    expect(waiting).toBeNull();
    expect(owner.view()).toBe("new");
    expect(done(await ledger.read(null))?.phase).toBe("delivery_acknowledged");
  });
}, 60_000);
