import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { afterAll, beforeAll, expect, it, vi } from "vitest";
import type { LedgerAnswer } from "../../apps/desktop/bridge/operation";
import {
  createOperationLedger,
  type LedgerBridge,
  type OperationLedger,
} from "../../apps/desktop/chat/ledger";
import { createPreparedTasks } from "../../apps/desktop/chat/prepared";
import {
  recoverChatGptTask,
  recoveredOperations,
} from "../../apps/desktop/chat/recover";
import { createRetainedConversation } from "../../apps/desktop/chat/retained";
import { createConfigurationChatgpt } from "../../apps/desktop/configuration/chatgpt";
import {
  startDesktopGoCore,
  type DesktopGoCore,
} from "../../apps/desktop/core/host";
import type { ChatTaskPage } from "../../apps/desktop/bridge/wire";
import { createCleanups } from "../../apps/desktop/host/cleanups";
import {
  ProductConfigurationService,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import type {
  ChatGptTaskJournalRecord,
  ChatGptTaskJournalResult,
} from "../../src/apps/desktop/chatgpt/record";
import type { BuildIdentity } from "../../src/pkg/build-info/identity";
import { scriptedChatgptPorts } from "../support/chatgpt-configuration-ports";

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
      `-X github.com/legrch/farol/boot.BuildID=${build.buildId}`,
      "-o",
      executable,
      "./cmd/farol",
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
  ) => Promise<T>,
  // How a Go build starts: nothing of an earlier process is taken as drained.
  fresh = false,
): Promise<T> {
  // A core retires only with its settings store connected, as at a real start.
  const configuration: ProductConfigurationService =
    new ProductConfigurationService(
      new ProductSettingsStore({ root: at.state }),
      { homeDirectory: at.home },
    );
  await configuration.initialize();
  const settings = () => {
    const snapshot = configuration.snapshot();
    if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return snapshot.settings;
  };
  const host: DesktopGoCore = await startDesktopGoCore({
    previousHostDrainConfirmed: !fresh,
    ...(fresh ? { startupPurpose: "fresh" as const } : {}),
    compiledArtifact: artifact,
    build,
    artifactRoot,
    stateRoot: at.state,
    // As the product composes it: the state directory goes to the core.
    home: at.home,
    settings,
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
      createOperationLedger(() => host.operations),
      host.operations,
      host,
    );
  } finally {
    await host.close();
  }
}

/** The recovery of a desktop start, as boot orders it. */
async function recover(ledger: OperationLedger, fresh = false) {
  const recordObservation = vi.fn(async () => ({ ok: true }));
  let retained: ChatGptTaskJournalRecord | null = null;
  await recoverChatGptTask<ChatGptTaskJournalRecord, ChatGptTaskJournalResult>({
    recover: async () =>
      (await recoveredOperations(ledger, false, fresh))[0] ?? null,
    recordObservation,
    setRecoverableTask: (task) => {
      retained = task;
    },
    setObservationPersisted: () => {},
  });
  const deep = await recoveredOperations(ledger, true, fresh);
  return {
    retained: retained as ChatGptTaskJournalRecord | null,
    deep,
    recordObservation,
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

// The shared journal's preview and intent are Go's task owner's: the desktop
// writes them only as an attachment task and its Send.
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
const ends = (
  ledger: OperationLedger,
  host: DesktopGoCore,
  operationId: string,
  page?: ChatTaskPage,
) =>
  createPreparedTasks(
    () => host.preparedTasks,
    ledger,
    createCleanups(),
  ).finish({
    operationId,
    state: "completed",
    deltaCount: String(completed.deltaCount),
    observedCharacters: String(completed.observedCharacters),
    ...(page ? { page } : {}),
  });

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
            ledger,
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

// A file the TypeScript journal wrote, one for each phase.
function oldFile(
  at: Profile,
  phase: string,
  state: string | null,
): { operationId: string; bytes: Buffer } {
  const operationId = randomUUID();
  const bytes = Buffer.from(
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
  fs.mkdirSync(path.dirname(sharedFile(at)), { mode: 0o700 });
  fs.writeFileSync(sharedFile(at), bytes, { mode: 0o600, flag: "wx" });
  return { operationId, bytes };
}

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
        expect(started.recordObservation).not.toHaveBeenCalled();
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
        expect(started.recordObservation).not.toHaveBeenCalled();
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
        done((await ends(ledger, host, next)).record);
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
        expect(started.recordObservation).toHaveBeenCalledTimes(
          delivered === null ? 0 : 1,
        );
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

// The shared journal and one deep test attempt go through the same phases.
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
      const attempt = deep ? operationId : null;
      await run(at, async (ledger, _bridge, host) => {
        await recover(ledger);
        if (deep)
          expect(
            done(await ledger.begin(operationId, "deep", "Farol")).prompt,
          ).toContain(`farol-deep-test-${operationId}.txt`);
        else done(await attach(host, at, operationId));
        if (stoppedIn === "prepared") return;
        if (deep)
          expect(await ledger.permit(operationId)).toEqual({
            status: "done",
          });
        else expect(done(await submit(host, operationId)).granted).toBe(true);
        if (stoppedIn === "dispatch_intent") return;
        if (deep) done(await ledger.finish(operationId, completed));
        else done((await ends(ledger, host, operationId)).record);
        if (stoppedIn === "result_retained") return;
        done(await ledger.acknowledge(attempt, operationId));
      });
      await run(at, async (ledger, _bridge, host) => {
        const started = await recover(ledger);
        const waiting = deep
          ? (started.deep[0] ?? null)
          : (started.retained ?? null);
        if (stoppedIn === "dispatch_intent")
          expect(waiting?.result).toMatchObject(interrupted);
        else if (stoppedIn === "result_retained")
          expect(waiting?.result).toMatchObject(completed);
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

it.each(["quit", "lost"])(
  "sends nothing over an intent with a %s answer and keeps it unknown",
  async (how) => {
    const at = profile();
    const operationId = randomUUID();
    await run(at, async (ledger, _bridge, host) => {
      await recover(ledger);
      done(await attach(host, at, operationId));
      const go = host.preparedTasks;
      // The owner answers, and with "lost" the answer does not arrive.
      const tasks = createPreparedTasks(
        () => ({
          recover: () => go.recover(),
          current: (query) => go.current(query),
          prepare: (command) => go.prepare(command),
          cancel: (id, keepRecord) => go.cancel(id, keepRecord),
          finish: (command) => go.finish(command),
          submit: async (command) => {
            const answer = await go.submit(command);
            return how === "lost"
              ? { status: "unknown", code: "CHATGPT_TASK_JOURNAL_FAILED" }
              : answer;
          },
        }),
        ledger,
        createCleanups(),
      );
      const permit = tasks.submit(operationId, facts, true);
      if (how === "quit") {
        ledger.stop();
        expect(await permit).toMatchObject({ status: "unknown" });
        await ledger.seal(Date.now() + 5_000, Promise.resolve());
        return;
      }
      expect(await permit).toMatchObject({ status: "unknown" });
      expect(await ledger.saved()).toBe(false);
    });
    await run(at, async (ledger, _bridge, host) => {
      expect((await recover(ledger)).retained?.result).toMatchObject(
        interrupted,
      );
      expect(await granted(ledger, host, operationId)).toBe(false);
    });
  },
);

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
    const core = host as unknown as {
      client: { child: { kill(signal: string): void; once: Function } };
    };
    const gone = new Promise((resolve) =>
      core.client.child.once("exit", resolve),
    );
    core.client.child.kill("SIGKILL");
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
    // No task is admitted, no second reset leaves, an update is not let in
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
    const kept = done((await ends(ledger, host, operationId)).record);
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
        pendingChatGptAttachmentTask: () => null,
        recoverableChatGptTask: () => waiting,
        setRecoverableChatGptTask: (task) => {
          waiting = task;
        },
        setRecoverableChatGptObservationPersisted: () => {},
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
