import { describe, expect, it, vi } from "vitest";
import type { ChatComputerAdmissionResponse } from "../bridge/wire";
import type {
  PendingChatGptAttachmentTask,
  PendingChatGptReadonlyTask,
} from "../configuration/chatgpt";
import { createReadonlyHost, type ReadonlyDiscard } from "./readonly";

// The read-only and attachment pending-task helpers over scripted owners. The
// pending task is a field the getter reads afresh and the setter clears, the
// confirmations are one real WeakMap shared by reference, the Go core and the
// legacy journal are fakes, and every effect appends to one ordered log.
// No window, provider, helper process or installed profile runs.

const admission: ChatComputerAdmissionResponse = {
  ownerId: "owner",
  sessionId: "session",
  taskId: "task",
  taskEpoch: "1",
  participantId: "participant",
  turnId: "turn",
  generation: "1",
  admissionOperationId: "admission",
  storeRevision: "1",
};

const expiresAt = "2026-11-24T10:00:00.000Z";

function readonlyTask(
  extra: Partial<PendingChatGptReadonlyTask> = {},
): PendingChatGptReadonlyTask {
  return {
    goAdmission: admission,
    operationId: "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11",
    workspaceId: "workspace-1",
    workspaceLabel: "Project",
    relativePath: "README.md",
    bytes: 120,
    contextCharacters: 100,
    contextTruncated: false,
    excludedPaths: ["/work/project/.env"],
    prompt: "prompt text",
    expiresAt,
    conversationMark: 0,
    ...extra,
  };
}

function attachmentTask(): PendingChatGptAttachmentTask {
  return {
    operationId: "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a12",
    attachments: {
      operationId: "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a12",
      attachments: [
        {
          name: "a.png",
          mimeType: "image/png",
          bytes: 10,
          sha256: "a".repeat(64),
          stagedPath: "/staging/a.png",
        },
        {
          name: "b.png",
          mimeType: "image/png",
          bytes: 32,
          sha256: "b".repeat(64),
          stagedPath: "/staging/b.png",
        },
      ],
    },
    prompt: "prompt text",
    expiresAt,
    conversationMark: 0,
  };
}

type Confirmation = Readonly<{
  projection: () => {
    confirmationId: string;
    state: "observed" | "approved";
  } | null;
}>;

const done = { status: "done" as const };

function build(
  options: Readonly<{
    pending?: PendingChatGptReadonlyTask | null;
    profile?: object | null;
    core?: {
      withdrawReadIntent: (
        value: ChatComputerAdmissionResponse,
      ) => Promise<void>;
    } | null;
    forget?: (operationId: string) => Promise<void>;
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
    preparedTasks: {
      forget: vi.fn(
        options.forget ??
          (async (operationId: string) => {
            events.push(`go.forget ${operationId}`);
          }),
      ),
    },
  };
  // The port types are the real classes', so a mismatch fails to compile.
  const host = createReadonlyHost(ports);
  return { host, ports, state, events, confirmations, attempts };
}

function core(events: string[], failure?: Error) {
  return {
    withdrawReadIntent: vi.fn((value: ChatComputerAdmissionResponse) => {
      events.push(`core.withdraw ${value.admissionOperationId}`);
      return failure ? Promise.reject(failure) : Promise.resolve();
    }),
  };
}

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
    const withAdmission = readonlyTask({ goAdmission: admission });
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
    const pending = readonlyTask({ goAdmission: admission });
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
    const pending = readonlyTask({ goAdmission: admission });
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
    const pending = readonlyTask({ goAdmission: admission });
    expect(live.chatGptReadonlyTaskPreview(pending).sendAvailable).toBe(false);
    profile = {};
    expect(live.chatGptReadonlyTaskPreview(pending).sendAvailable).toBe(true);
  });
});

describe("chatGptAttachmentTaskPreview", () => {
  it("lists each attachment without its staged path and totals the bytes", () => {
    const { host } = build();
    const pending = attachmentTask();
    const preview = host.chatGptAttachmentTaskPreview(pending);
    expect(preview).toEqual({
      kind: "chatgpt.attachment-task-preview",
      operationId: pending.operationId,
      attachments: [
        {
          name: "a.png",
          mimeType: "image/png",
          bytes: 10,
          sha256: "a".repeat(64),
        },
        {
          name: "b.png",
          mimeType: "image/png",
          bytes: 32,
          sha256: "b".repeat(64),
        },
      ],
      totalBytes: 42,
      expiresAt: "2026-11-24T10:00:00.000Z",
    });
    expect(JSON.stringify(preview)).not.toContain("/staging/");
  });

  it("totals nothing for an empty attachment list", () => {
    const { host } = build();
    const pending = attachmentTask();
    const preview = host.chatGptAttachmentTaskPreview({
      ...pending,
      attachments: { ...pending.attachments, attachments: [] },
    });
    expect(preview).toMatchObject({ attachments: [], totalBytes: 0 });
  });
});

describe("withdrawGoReadonlyAdmission", () => {
  it("has nothing to withdraw without an admission, and does not touch the core", async () => {
    const events: string[] = [];
    const fake = core(events);
    const { host } = build({ core: fake });
    await expect(host.withdrawGoReadonlyAdmission(undefined)).resolves.toBe(
      true,
    );
    expect(fake.withdrawReadIntent).not.toHaveBeenCalled();
  });

  it("is not withdrawn while no Go core runs", async () => {
    const { host } = build({ core: null });
    await expect(host.withdrawGoReadonlyAdmission(admission)).resolves.toBe(
      false,
    );
  });

  it("withdraws the exact admission through the core", async () => {
    const events: string[] = [];
    const fake = core(events);
    const { host } = build({ core: fake });
    await expect(host.withdrawGoReadonlyAdmission(admission)).resolves.toBe(
      true,
    );
    expect(fake.withdrawReadIntent).toHaveBeenCalledExactlyOnceWith(admission);
  });

  it("answers false when the core refuses, and does not repeat", async () => {
    const events: string[] = [];
    const fake = core(events, new Error("refused"));
    const { host } = build({ core: fake });
    await expect(host.withdrawGoReadonlyAdmission(admission)).resolves.toBe(
      false,
    );
    expect(fake.withdrawReadIntent).toHaveBeenCalledTimes(1);
  });
});

describe("discardPreparedReadonlyTask", () => {
  // A preview over a running core whose withdrawal answers.
  function live(options: Parameters<typeof build>[0] = {}, failure?: Error) {
    const s = build(options);
    const fake = core(s.events, failure);
    return {
      ...s,
      host: createReadonlyHost({ ...s.ports, desktopGoCore: () => fake }),
    };
  }

  it("withdraws the admission, has Go forget the task and clears it", async () => {
    const pending = readonlyTask();
    const s = live({ pending });
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
      done,
    );
    expect(s.events).toEqual([
      "core.withdraw admission",
      `go.forget ${pending.operationId}`,
      "set null",
    ]);
    expect(s.state.pending).toBeNull();
  });

  it("keeps the task when the Go withdrawal fails, and never asks for the task", async () => {
    const pending = readonlyTask();
    const s = live({ pending }, new Error("refused"));
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual({
      status: "kept",
    });
    expect(s.state.pending).toBe(pending);
    expect(s.ports.preparedTasks.forget).not.toHaveBeenCalled();
    expect(s.events).toEqual(["core.withdraw admission"]);
  });

  it("is already gone when no task is pending, and clears nothing", async () => {
    const pending = readonlyTask();
    const s = live({ pending: null });
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual(
      done,
    );
    expect(s.ports.setPendingChatGptReadonlyTask).not.toHaveBeenCalled();
    expect(s.state.pending).toBeNull();
  });

  it("does not clear a different task that took the place while Go was asked", async () => {
    const pending = readonlyTask();
    const replacement = readonlyTask({ operationId: "replacement" });
    let release: () => void = () => undefined;
    const s = live({
      pending,
      forget: () =>
        new Promise<void>((resolve) => {
          release = resolve;
        }),
    });
    const result = s.host.discardPreparedReadonlyTask(pending);
    await vi.waitFor(() =>
      expect(s.ports.preparedTasks.forget).toHaveBeenCalledTimes(1),
    );
    s.state.pending = replacement;
    release();
    await expect(result).resolves.toEqual(done);
    expect(s.state.pending).toBe(replacement);
    expect(s.ports.setPendingChatGptReadonlyTask).not.toHaveBeenCalled();
  });

  it("answers a repeated request with the first attempt, never a second try", async () => {
    const pending = readonlyTask();
    const s = live({ pending }, new Error("refused"));
    const first = s.host.discardPreparedReadonlyTask(pending);
    const second = s.host.discardPreparedReadonlyTask(pending);
    expect(second).toBe(first);
    await expect(first).resolves.toEqual({ status: "kept" });
    // A retained failure stays retained: the owner's repetition is not a retry.
    await expect(s.host.discardPreparedReadonlyTask(pending)).resolves.toEqual({
      status: "kept",
    });
    expect(s.events).toEqual(["core.withdraw admission"]);
  });

  it("remembers the attempt in main's own WeakMap, keyed by the task", async () => {
    const pending = readonlyTask();
    const s = live({ pending });
    const result = s.host.discardPreparedReadonlyTask(pending);
    expect(s.attempts.get(pending)).toBe(result);
    await result;
  });

  it("answers from an attempt main's WeakMap already holds, without a new one", async () => {
    const pending = readonlyTask();
    const s = live({ pending });
    const held = Promise.resolve({ status: "kept" as const });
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
    expect(s.ports.preparedTasks.forget).toHaveBeenCalledTimes(2);
  });
});
