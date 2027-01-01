import { describe, expect, it, vi } from "vitest";
import type { LedgerAnswer } from "../engine/bridge/chat/operation";
import type { ChatReadonlyDiscarded } from "../engine/bridge/wire";
import type { PendingChatGptReadonlyTask } from "../settings/chatgpt";
import { createReadonlyHost, type ReadonlyDiscard } from "./readonly";

// The read-only and attachment pending-task helpers over scripted owners. The
// pending task is a field the getter reads afresh and the setter clears, the
// confirmations are one real WeakMap shared by reference, the Go core and the
// legacy journal are fakes, and every effect appends to one ordered log.
// No window, provider, helper process or installed profile runs.

const expiresAt = "2026-11-24T10:00:00.000Z";

function readonlyTask(
  extra: Partial<PendingChatGptReadonlyTask> = {},
): PendingChatGptReadonlyTask {
  return {
    operationId: "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11",
    workspaceId: "workspace-1",
    workspaceLabel: "Project",
    relativePath: "README.md",
    bytes: 120,
    contextCharacters: 100,
    excludedPaths: ["/work/project/.env"],
    expiresAt,
    conversationMark: 0,
    ...extra,
  };
}

type Confirmation = Readonly<{
  projection: () => {
    confirmationId: string;
    state: "observed" | "approved";
  } | null;
}>;

const done = { status: "done" as const };
const review = {
  status: "kept" as const,
  next: "again" as const,
  code: "CHATGPT_TASK_REQUIRES_REVIEW" as const,
};

function build(
  options: Readonly<{
    pending?: PendingChatGptReadonlyTask | null;
    profile?: object | null;
    core?: ReturnType<typeof core> | null;
    confirmations?: WeakMap<PendingChatGptReadonlyTask, Confirmation>;
  }> = {},
) {
  const events: string[] = [];
  const state = {
    pending: options.pending === undefined ? null : options.pending,
  };
  const confirmations =
    options.confirmations ??
    new WeakMap<PendingChatGptReadonlyTask, Confirmation>();
  const attempts = new WeakMap<
    PendingChatGptReadonlyTask,
    Promise<ReadonlyDiscard>
  >();
  const ports = {
    goChatStartupProfile: () =>
      options.profile === undefined ? {} : options.profile,
    desktopGoCore: () => (options.core === undefined ? null : options.core),
    readonlyAccountConfirmations: confirmations,
    readonlyDiscardAttempts: attempts,
    pendingChatGptReadonlyTask: () => state.pending,
    setPendingChatGptReadonlyTask: vi.fn(
      (value: PendingChatGptReadonlyTask | null) => {
        events.push(`set ${value === null ? "null" : "task"}`);
        state.pending = value;
      },
    ),
  };
  // The port types are the real classes', so a mismatch fails to compile.
  const host = createReadonlyHost(ports);
  return { host, ports, state, events, confirmations, attempts };
}

function core(
  events: string[],
  answer: (
    operationId: string,
  ) => Promise<LedgerAnswer<ChatReadonlyDiscarded>> = async (operationId) => ({
    status: "done",
    value: { operationId, next: "discarded" },
  }),
) {
  return {
    readonlyTask: {
      discard: vi.fn((operationId: string) => {
        events.push(`go.discard ${operationId}`);
        return answer(operationId);
      }),
    },
  };
}
const answers = (status: "refused" | "unknown", code: string) => async () => ({
  status,
  code,
});

describe("chatGptReadonlyTaskPreview", () => {
  it("shows the pending task without an account while no confirmation exists", () => {
    const { host } = build();
    const pending = readonlyTask();
    expect(host.chatGptReadonlyTaskPreview(pending)).toEqual({
      kind: "chatgpt.readonly-task-preview",
      sendAvailable: true,
      operationId: pending.operationId,
      workspaceId: "workspace-1",
      workspaceLabel: "Project",
      relativePath: "README.md",
      bytes: 120,
      contextCharacters: 100,
      contextLimit: 24_000,
      contextTruncated: false,
      excludedPaths: ["/work/project/.env"],
      expiresAt: "2026-11-24T10:00:00.000Z",
    });
  });

  it("offers send only when the startup profile exists", () => {
    const withAdmission = readonlyTask();
    expect(
      build({ profile: {} }).host.chatGptReadonlyTaskPreview(withAdmission)
        .sendAvailable,
    ).toBe(true);
    expect(
      build({ profile: null }).host.chatGptReadonlyTaskPreview(withAdmission)
        .sendAvailable,
    ).toBe(false);
  });

  it("projects a pending then a confirmed account for the task that owns the confirmation", () => {
    const { host, confirmations } = build();
    const pending = readonlyTask();
    let state: "observed" | "approved" = "observed";
    confirmations.set(pending, {
      projection: () => ({ confirmationId: "confirmation-1", state }),
    });
    expect(host.chatGptReadonlyTaskPreview(pending).account).toEqual({
      confirmationId: "confirmation-1",
      state: "observed",
    });
    state = "approved";
    expect(host.chatGptReadonlyTaskPreview(pending).account).toEqual({
      confirmationId: "confirmation-1",
      state: "approved",
    });
  });

  it("omits the account when the confirmation has nothing to project", () => {
    const { host, confirmations } = build();
    const pending = readonlyTask();
    confirmations.set(pending, { projection: () => null });
    expect(host.chatGptReadonlyTaskPreview(pending)).not.toHaveProperty(
      "account",
    );
  });

  it("finds the confirmation by the task's identity, never by its content", () => {
    const { host, confirmations } = build();
    const pending = readonlyTask();
    confirmations.set(pending, {
      projection: () => ({
        confirmationId: "confirmation-1",
        state: "observed",
      }),
    });
    const twin = { ...pending };
    expect(twin).toEqual(pending);
    expect(host.chatGptReadonlyTaskPreview(twin)).not.toHaveProperty("account");
    expect(host.chatGptReadonlyTaskPreview(pending)).toHaveProperty("account");
  });

  it("reads main's own WeakMap by reference, so an entry added after creation is seen", () => {
    const confirmations = new WeakMap<
      PendingChatGptReadonlyTask,
      Confirmation
    >();
    const { host } = build({ confirmations });
    const pending = readonlyTask();
    expect(host.chatGptReadonlyTaskPreview(pending)).not.toHaveProperty(
      "account",
    );
    confirmations.set(pending, {
      projection: () => ({ confirmationId: "late", state: "observed" }),
    });
    expect(host.chatGptReadonlyTaskPreview(pending).account).toEqual({
      confirmationId: "late",
      state: "observed",
    });
  });

  it("reads the startup profile afresh at every call", () => {
    let profile: object | null = null;
    const live = createReadonlyHost({
      ...build().ports,
      goChatStartupProfile: () => profile,
    });
    const pending = readonlyTask();
    expect(live.chatGptReadonlyTaskPreview(pending).sendAvailable).toBe(false);
    profile = {};
    expect(live.chatGptReadonlyTaskPreview(pending).sendAvailable).toBe(true);
  });
});

describe("what Go answers to a discard", () => {
  it("is for review while no Go core runs", async () => {
    const { host } = build({ core: null });
    await expect(
      host.discardPreparedReadonlyTask(readonlyTask()),
    ).resolves.toEqual(review);
  });

  it("keeps a preview already given to Send blocked", async () => {
    const pending = readonlyTask();
    const code = "CHATGPT_CONVERSATION_REFUSED";
    const fake = core([], async (operationId) => ({
      status: "done",
      value: { operationId, next: "blocked", code },
    }));
    const { host } = build({ core: fake });
    const result = host.discardPreparedReadonlyTask(pending);
    await expect(result).resolves.toEqual({
      status: "kept",
      next: "blocked",
      code,
    });
    expect(host.discardPreparedReadonlyTask(pending)).toBe(result);
    expect(fake.readonlyTask.discard).toHaveBeenCalledExactlyOnceWith(
      pending.operationId,
    );
  });

  it("is for review after an envelope refusal, a lost reply or a throw, and asks again", async () => {
    for (const answer of [
      answers("refused", "CHATGPT_TASK_IN_PROGRESS"),
      answers("unknown", "CHATGPT_CONVERSATION_REFUSED"),
      async () => ({
        status: "done" as const,
        value: { operationId: "foreign", next: "discarded" as const },
      }),
      async () => Promise.reject(new Error("lost")),
    ]) {
      const fake = core([], answer);
      const { host } = build({ core: fake });
      const pending = readonlyTask();
      await expect(host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
        review,
      );
      await expect(host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
        review,
      );
      expect(fake.readonlyTask.discard).toHaveBeenCalledTimes(2);
    }
  });
});

describe("discardPreparedReadonlyTask", () => {
  // A preview over a running core that answers its discard.
  function live(
    options: Parameters<typeof build>[0] = {},
    answer?: (
      operationId: string,
    ) => Promise<LedgerAnswer<ChatReadonlyDiscarded>>,
  ) {
    const s = build(options);
    const fake = core(s.events, answer);
    return {
      ...s,
      fake,
      host: createReadonlyHost({ ...s.ports, desktopGoCore: () => fake }),
    };
  }

  it("has Go give the preview up and only then clears it", async () => {
    const pending = readonlyTask();
    const s = live({ pending });
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
      done,
    );
    expect(s.events).toEqual([`go.discard ${pending.operationId}`, "set null"]);
    expect(s.state.pending).toBeNull();
  });

  it("is already gone when no task is pending, and clears nothing", async () => {
    const pending = readonlyTask();
    const s = live({ pending: null });
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
      done,
    );
    expect(s.ports.setPendingChatGptReadonlyTask).not.toHaveBeenCalled();
  });

  it("does not clear a different task that took the place while Go was asked", async () => {
    const pending = readonlyTask();
    const replacement = readonlyTask({ operationId: "replacement" });
    let release: () => void = () => undefined;
    const s = live(
      { pending },
      () =>
        new Promise((resolve) => {
          release = () =>
            resolve({
              status: "done",
              value: { operationId: pending.operationId, next: "discarded" },
            });
        }),
    );
    const result = s.host.discardPreparedReadonlyTask(pending);
    await vi.waitFor(() =>
      expect(s.fake.readonlyTask.discard).toHaveBeenCalledTimes(1),
    );
    s.state.pending = replacement;
    release();
    await expect(result).resolves.toEqual(done);
    expect(s.state.pending).toBe(replacement);
  });

  it("shares an attempt under way, keeps the task after an unknown answer and asks again", async () => {
    const pending = readonlyTask();
    let known = false;
    const s = live({ pending }, async (operationId) =>
      known
        ? { status: "done", value: { operationId, next: "discarded" } }
        : { status: "unknown", code: "lost" },
    );
    const first = s.host.discardPreparedReadonlyTask(pending);
    expect(s.host.discardPreparedReadonlyTask(pending)).toBe(first);
    await expect(first).resolves.toEqual(review);
    expect(s.fake.readonlyTask.discard).toHaveBeenCalledTimes(1);
    expect(s.state.pending).toBe(pending);
    known = true;
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
      done,
    );
    expect(s.fake.readonlyTask.discard).toHaveBeenCalledTimes(2);
    expect(s.state.pending).toBeNull();
  });

  it("asks again after a refusal that is known to have changed nothing", async () => {
    const pending = readonlyTask();
    let busy = true;
    const s = live({ pending }, async () =>
      busy
        ? {
            status: "done",
            value: {
              operationId: pending.operationId,
              next: "again",
              code: "CHATGPT_TASK_IN_PROGRESS",
            },
          }
        : {
            status: "done",
            value: { operationId: pending.operationId, next: "discarded" },
          },
    );
    await expect(
      s.host.discardPreparedReadonlyTask(pending),
    ).resolves.toMatchObject({
      next: "again",
      code: "CHATGPT_TASK_IN_PROGRESS",
    });
    expect(s.state.pending).toBe(pending);
    busy = false;
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
      done,
    );
  });

  it("answers from an attempt main's WeakMap already holds, without a new one", async () => {
    const pending = readonlyTask();
    const s = live({ pending });
    const held = Promise.resolve(review);
    s.attempts.set(pending, held);
    expect(s.host.discardPreparedReadonlyTask(pending)).toBe(held);
    expect(s.events).toEqual([]);
  });

  it("keeps each task's attempt apart", async () => {
    const one = readonlyTask({ operationId: "one" });
    const two = readonlyTask({ operationId: "two" });
    const s = live({ pending: one });
    await s.host.discardPreparedReadonlyTask(one);
    await s.host.discardPreparedReadonlyTask(two);
    expect(s.fake.readonlyTask.discard).toHaveBeenCalledTimes(2);
  });
});
