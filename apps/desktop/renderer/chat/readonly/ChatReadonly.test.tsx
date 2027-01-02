import { published } from "../../../../../tests/fixtures/steps";
import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatReadonly } from "./ChatReadonly";
import { WindowController } from "../../window/controller";
import { projectReadConversation } from "../../../chat/history/projection";
import type { ReadConversationProjection } from "../../../engine/bridge/chat/conversation";
import type { ProductConfigurationEvidence } from "../../../ipc/configuration/contract";
import { ProductSettingsSchema } from "../../../ipc/configuration/contract";
import {
  bootstrap,
  deferred,
  fixture,
  settings,
} from "../../../../../tests/renderer/fixture";

// Component/controller fixtures only. No native picker, file read, provider,
// installed application, or visible browser verification is performed here.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const roots: Root[] = [];
const controllers: WindowController[] = [];
afterEach(async () => {
  await act(async () => {
    for (const root of roots.splice(0)) root.unmount();
  });
  for (const controller of controllers.splice(0)) controller.dispose();
  document.body.replaceChildren();
  vi.useRealTimers();
  vi.restoreAllMocks();
});
const workspaceId = "22222222-2222-4222-8222-222222222222";
const operationId = "44444444-4444-4444-8444-444444444444";
const otherWorkspaceId = "55555555-5555-4555-8555-555555555555";
const otherOperationId = "66666666-6666-4666-8666-666666666666";
function configured(revision = 1) {
  const value = settings(revision);
  value.computer.workspaces = [
    {
      workspaceId,
      root: "/approved/project",
      label: "Project",
      access: "read",
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "2" },
    },
  ];
  return {
    ...published(ProductSettingsSchema.parse(value)),
    sequence: String(revision),
    engineGeneration: 1,
    assessment: {
      buildId: "3".repeat(64),
      runtimeCurrent: false,
      confirmed: false,
      connectorUncertain: false,
      taskReady: true,
      holds: {
        ordinary: false,
        recovering: false,
        checking: false,
        chat: false,
      },
      folders: [{ workspaceId, checked: true, readCandidate: true }],
    },
  };
}
function preview(
  overrides: Partial<
    Extract<
      ProductConfigurationEvidence,
      { kind: "chatgpt.readonly-task-preview" }
    >
  > = {},
) {
  return {
    kind: "chatgpt.readonly-task-preview" as const,
    operationId,
    workspaceId,
    workspaceLabel: "Project",
    relativePath: "docs/readme.txt",
    bytes: 321,
    contextCharacters: 24000,
    contextLimit: 24000 as const,
    contextTruncated: true,
    excludedPaths: ["private"],
    expiresAt: "2026-10-04T23:59:00.000Z",
    ...overrides,
  };
}
async function mount(configuration = configured(), metadata = preview()) {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue({
    ...bootstrap(),
    configuration,
  });
  vi.mocked(f.api.configure).mockImplementation(async (command) => ({
    ok: true,
    snapshot: configuration,
    ...(command.kind === "chatgpt.prepare-readonly-task"
      ? { evidence: metadata }
      : {}),
    ...(command.kind === "chatgpt.cancel-readonly-task"
      ? { discarded: command.operationId }
      : {}),
  }));
  const c = new WindowController(f.api);
  await c.start();
  controllers.push(c);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  function View() {
    const snapshot = useSyncExternalStore(c.subscribe, c.getSnapshot);
    return <ChatReadonly snapshot={snapshot} facade={c} />;
  }
  const render = async (key = "initial") => {
    await act(async () =>
      root.render(
        <StrictMode>
          <View key={key} />
        </StrictMode>,
      ),
    );
  };
  await render();
  const button = (text: string) => {
    const found = [...host.querySelectorAll("button")].find(
      (item) => item.textContent === text,
    );
    if (!found) throw new Error(`Button not found: ${text}`);
    return found;
  };
  const click = async (text: string) => {
    await act(async () => button(text).click());
  };
  const select = async (id = workspaceId) => {
    await act(async () => {
      const field = host.querySelector("select")!;
      Object.getOwnPropertyDescriptor(
        HTMLSelectElement.prototype,
        "value",
      )?.set?.call(field, id);
      field.dispatchEvent(new Event("change", { bubbles: true }));
    });
  };
  const calls = () =>
    vi.mocked(f.api.configure).mock.calls.map(([command]) => command);
  return {
    f,
    c,
    host,
    root,
    render,
    button,
    click,
    select,
    calls,
    configuration,
  };
}
describe("ChatReadonly bounded component", () => {
  it("says that a running connection has to end first and allows another try", async () => {
    const h = await mount();
    await h.select();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "CONNECTOR_STOP_REQUIRED",
      snapshot: h.configuration,
    });
    await h.click("Choose file…");
    expect(h.host.textContent).toContain(
      "Press Disconnect on Connect this Mac first",
    );
    expect(h.button("Choose file…").disabled).toBe(false);
    expect(h.c.getSnapshot().readPreview).toBeNull();
  });

  it("says that the chosen file is under an excluded path", async () => {
    const h = await mount();
    await h.select();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "WORKSPACE_PATH_EXCLUDED",
      snapshot: h.configuration,
    });
    await h.click("Choose file…");
    expect(h.host.textContent).toContain(
      "This path is excluded from the folder",
    );
    expect(h.button("Choose file…").disabled).toBe(false);
  });

  it("explains a known complete-prompt byte refusal and allows another file choice", async () => {
    const h = await mount();
    await h.select();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "CHATGPT_PROMPT_TOO_LARGE",
      snapshot: h.configuration,
    });
    await h.click("Choose file…");
    expect(h.host.textContent).toContain(
      "file and its context exceed the 8192-byte message limit",
    );
    expect(h.button("Choose file…").disabled).toBe(false);
    expect(h.c.getSnapshot().readPreview).toBeNull();
    expect(
      h.calls().some((c) => c.kind === "chatgpt.submit-readonly-task"),
    ).toBe(false);
  });
  it("sends only the exact approved preview once and retains early output across remount", async () => {
    vi.useFakeTimers();
    const metadata = preview({ sendAvailable: true });
    const h = await mount(configured(), metadata);
    await h.select();
    await h.click("Choose file…");
    const confirmationId = "77777777-7777-4777-8777-777777777777";
    for (const [state, button] of [
      ["observed", "Inspect current account"],
      ["approved", "Use this account"],
    ] as const) {
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: true,
        snapshot: h.configuration,
        evidence: { ...metadata, account: { confirmationId, state } },
      });
      await h.click(button);
    }
    const binding = {
      profileId: "profile",
      backendGeneration: "backend",
      ownerId: "owner",
      sessionId: "session",
      taskId: operationId,
      taskEpoch: "1",
      participantId: "participant",
      turnId: "turn",
      operationId: "55555555-5555-4555-8555-555555555555",
      turnGeneration: "1",
    };
    const handle = { handleId: "handle", binding };
    const state: ReadConversationProjection["state"] = {
      handle,
      conversationId: "conversation",
      phase: "running",
      hasResult: false,
      deliveryAcknowledged: false,
      lifecycleSettled: false,
      released: false,
      followReady: false,
    };
    const projection = (
      cursor: string,
      frames: ReadConversationProjection["frames"],
    ) =>
      projectReadConversation(operationId, { handle, state, cursor, frames });
    const view = projection("0", []);
    const first = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(first.promise);
    await act(async () => {
      h.button("Send to ChatGPT").click();
      h.button("Send to ChatGPT").click();
    });
    expect(
      h.calls().filter((c) => c.kind === "chatgpt.submit-readonly-task"),
    ).toEqual([
      {
        kind: "chatgpt.submit-readonly-task",
        operationId,
        attemptId: expect.any(String),
      },
    ]);
    expect(h.host.textContent).toContain("Submission is pending");
    expect(h.host.textContent).not.toContain("Nothing has been sent");
    await act(async () =>
      first.resolve({ ok: true, snapshot: h.configuration, evidence: view }),
    );
    expect(
      h.host
        .querySelector('[aria-label="Current Chat turn"]')
        ?.getAttribute("data-handle-id"),
    ).toBe("handle");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: projection("1", [
        { sequence: "1", kind: "response.created", data: {} },
      ]),
    });
    await act(async () => vi.advanceTimersByTimeAsync(250));
    expect(
      h.host
        .querySelector('[aria-label="Current Chat turn"]')
        ?.getAttribute("data-cursor"),
    ).toBe("1");
    expect(
      h.host.querySelector('[aria-label="Chat answer"]')?.textContent,
    ).toBe("");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: projection("4", [
        { sequence: "2", kind: "response.output_item.added", data: {} },
        { sequence: "3", kind: "response.content_part.added", data: {} },
        {
          sequence: "4",
          kind: "response.output_text.delta",
          data: { delta: "Visible before completion." },
        },
      ]),
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(
      h.host.querySelector('[aria-label="Chat answer"]')?.textContent,
    ).toBe("Visible before completion.");
    expect(
      h.host
        .querySelector('[aria-label="Current Chat turn"]')
        ?.getAttribute("data-cursor"),
    ).toBe("4");
    expect(
      h.host
        .querySelector('[aria-label="Current Chat turn"]')
        ?.getAttribute("data-phase"),
    ).toBe("running");
    expect(
      h
        .calls()
        .filter((c) => c.kind === "chatgpt.observe-readonly-conversation"),
    ).toEqual([
      {
        kind: "chatgpt.observe-readonly-conversation",
        operationId,
        handleId: "handle",
        cursor: "0",
      },
      {
        kind: "chatgpt.observe-readonly-conversation",
        operationId,
        handleId: "handle",
        cursor: "1",
      },
    ]);
    expect(h.button("Acknowledge result").disabled).toBe(true);
    expect(h.button("Send follow-up").disabled).toBe(true);
    const draft = h.host.querySelector("textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLTextAreaElement.prototype,
        "value",
      )!.set!.call(draft, "Next question 日本語.");
      draft.dispatchEvent(new Event("input", { bubbles: true }));
    });
    draft.focus();
    draft.setSelectionRange(2, 7);
    await h.render("conversation-remount");
    const restored = h.host.querySelector("textarea")!;
    expect(restored.value).toBe("Next question 日本語.");
    expect([restored.selectionStart, restored.selectionEnd]).toEqual([2, 7]);
    expect(document.activeElement).not.toBe(restored);
    expect(
      h.host.querySelector('[aria-label="Chat answer"]')?.textContent,
    ).toBe("Visible before completion.");
    expect(
      h.calls().filter((c) => c.kind === "chatgpt.submit-readonly-task"),
    ).toHaveLength(1);
    expect(
      h
        .calls()
        .some(
          (c) =>
            c.kind === "chatgpt.ack-readonly-conversation" ||
            c.kind === "chatgpt.follow-readonly-conversation",
        ),
    ).toBe(false);
  });
  it("never claims nothing was sent after a lost submission reply, including remount", async () => {
    const metadata = preview({ sendAvailable: true });
    const h = await mount(configured(), metadata);
    await h.select();
    await h.click("Choose file…");
    const confirmationId = "77777777-7777-4777-8777-777777777777";
    for (const [state, button] of [
      ["observed", "Inspect current account"],
      ["approved", "Use this account"],
    ] as const) {
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: true,
        snapshot: h.configuration,
        evidence: { ...metadata, account: { confirmationId, state } },
      });
      await h.click(button);
    }
    expect(h.host.textContent).toContain("Nothing has been sent");
    vi.mocked(h.f.api.configure).mockRejectedValueOnce(new Error("reply lost"));
    await h.click("Send to ChatGPT");
    expect(h.host.textContent).toContain("Submission was attempted");
    expect(h.host.textContent).not.toContain("Nothing has been sent");
    await h.render("lost-submit-remount");
    expect(h.host.textContent).toContain("Submission was attempted");
    expect(h.host.textContent).not.toContain("Nothing has been sent");
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    expect(
      h.calls().filter((c) => c.kind === "chatgpt.submit-readonly-task"),
    ).toHaveLength(1);
  });
  async function approvedPreview() {
    const metadata = preview({ sendAvailable: true });
    const h = await mount(configured(), metadata);
    await h.select();
    await h.click("Choose file…");
    const confirmationId = "77777777-7777-4777-8777-777777777777";
    for (const [state, button] of [
      ["observed", "Inspect current account"],
      ["approved", "Use this account"],
    ] as const) {
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: true,
        snapshot: h.configuration,
        evidence: { ...metadata, account: { confirmationId, state } },
      });
      await h.click(button);
    }
    const attempts = () =>
      h
        .calls()
        .flatMap((c) =>
          c.kind === "chatgpt.submit-readonly-task" ? [c.attemptId] : [],
        );
    const answer = (error: string) =>
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: false,
        error,
        snapshot: h.configuration,
      });
    function decision(
      error: string,
      next: string,
      id = operationId,
      previous?: string,
    ) {
      vi.mocked(h.f.api.configure).mockImplementationOnce(async (command) => {
        if (command.kind !== "chatgpt.submit-readonly-task")
          throw new Error("expected submit");
        return {
          ok: false,
          error,
          snapshot: h.configuration,
          readPreview: {
            operationId: id,
            attemptId: previous ?? command.attemptId,
            next,
          },
        };
      });
    }
    return { ...h, attempts, answer, decision };
  }
  it("allows one new click for a proven pre-queue refusal across remount", async () => {
    const h = await approvedPreview();
    h.decision("CHATGPT_CONVERSATION_REFUSED", "send");
    await h.click("Send to ChatGPT");
    await h.render("preserved");
    expect(h.host.textContent).toContain("Nothing was queued.");
    expect(h.attempts()).toHaveLength(1);
    expect(h.button("Send to ChatGPT").disabled).toBe(false);
    vi.mocked(h.f.api.configure).mockRejectedValueOnce(new Error("lost"));
    await h.click("Send to ChatGPT");
    await h.render("lost");
    await h.click("Send to ChatGPT");
    expect(h.attempts()).toHaveLength(2);
    expect(new Set(h.attempts()).size).toBe(2);
  });

  it.each([
    ["preserved", "CHATGPT_CONVERSATION_BUSY", operationId],
    ["given", "CHATGPT_CONVERSATION_UNCONFIRMED", operationId],
    ["review", "CHATGPT_TASK_REQUIRES_REVIEW", operationId],
    ["send", "CHATGPT_CONVERSATION_REFUSED", otherOperationId],
    ["send", "CHATGPT_CONVERSATION_UNCONFIRMED", operationId],
    ["busy", "CHATGPT_CONVERSATION_REFUSED", operationId],
  ])("holds %s with %s on %s", async (next, error, id) => {
    const h = await approvedPreview();
    h.decision(error, next, id);
    await h.click("Send to ChatGPT");
    await h.render("held");
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    await h.click("Send to ChatGPT");
    expect(h.attempts()).toHaveLength(1);
    if (next === "given") {
      expect(h.button("Discard preview").disabled).toBe(true);
      expect(h.host.textContent).toContain("The result is unknown");
      expect(h.host.textContent).not.toContain("has not been resent");
    }
  });

  it("retires the exact dropped preparation without asking for Discard", async () => {
    const h = await approvedPreview();
    h.decision("CHATGPT_TASK_REQUIRES_REVIEW", "dropped");
    await h.click("Send to ChatGPT");
    expect(h.c.getSnapshot().readPreview).toBeNull();
    expect(h.host.textContent).not.toContain(operationId);
    expect(h.button("Choose file…").disabled).toBe(false);
    await h.render("dropped");
    expect(h.host.textContent).not.toContain(operationId);
    expect(h.attempts()).toHaveLength(1);
    expect(
      h.calls().filter((c) => c.kind === "chatgpt.cancel-readonly-task"),
    ).toHaveLength(0);
  });

  it("never revives Send after a discard under review", async () => {
    const h = await approvedPreview();
    h.answer("CHATGPT_TASK_REQUIRES_REVIEW");
    await h.click("Discard preview");
    await h.render("withdrawal");
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    await h.click("Send to ChatGPT");
    expect(h.attempts()).toHaveLength(0);
  });

  it("rejects a first-click receipt returned to the next click", async () => {
    const h = await approvedPreview();
    h.decision("CHATGPT_CONVERSATION_REFUSED", "send");
    await h.click("Send to ChatGPT");
    h.decision(
      "CHATGPT_CONVERSATION_REFUSED",
      "send",
      operationId,
      h.attempts()[0],
    );
    await h.click("Send to ChatGPT");
    await h.render("late");
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    expect(h.host.textContent).toContain("The result is unknown");
    await h.click("Send to ChatGPT");
    expect(new Set(h.attempts()).size).toBe(2);
  });

  it("holds a bare busy refusal across remount", async () => {
    const h = await approvedPreview();
    h.answer("CHATGPT_CONVERSATION_BUSY");
    await h.click("Send to ChatGPT");
    await h.render("bare");
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    expect(h.host.textContent).not.toContain("send this preview again");
  });

  it("allows another Discard only for a correlated busy refusal across remount", async () => {
    const h = await approvedPreview();
    h.decision("CHATGPT_CONVERSATION_BUSY", "busy");
    await h.click("Send to ChatGPT");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "CHATGPT_TASK_IN_PROGRESS",
      discard: { operationId, next: "again" },
      snapshot: h.configuration,
    });
    await h.click("Discard preview");
    await h.render("restored");
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    expect(h.button("Discard preview").disabled).toBe(false);
    await h.click("Discard preview");
    expect(h.c.getSnapshot().readPreview).toBeNull();
    expect(h.attempts()).toHaveLength(1);
  });

  it.each([
    [
      "given",
      {
        error: "CHATGPT_CONVERSATION_REFUSED",
        discard: { operationId, next: "blocked" },
      },
    ],
    [
      "foreign",
      {
        error: "CHATGPT_TASK_IN_PROGRESS",
        discard: { operationId: otherOperationId, next: "again" },
      },
    ],
    ["nameless success", { ok: true }],
    ["foreign success", { ok: true, discarded: otherOperationId }],
    ["bare busy", { error: "CHATGPT_TASK_IN_PROGRESS" }],
  ] as const)("holds a %s reply across remount", async (_reason, refusal) => {
    const h = await approvedPreview();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      ...refusal,
      snapshot: h.configuration,
    });
    await h.click("Discard preview");
    await h.render("held");
    expect(h.button("Discard preview").disabled).toBe(true);
    await h.click("Discard preview");
    expect(
      h.calls().filter((c) => c.kind === "chatgpt.cancel-readonly-task"),
    ).toHaveLength(1);
    expect(h.c.getSnapshot().readPreview?.value.operationId).toBe(operationId);
  });

  it("keeps only Discard after a same-build engine restart", async () => {
    const h = await approvedPreview();
    h.decision("CHATGPT_CONVERSATION_BUSY", "busy");
    await h.click("Send to ChatGPT");
    expect(h.button("Send to ChatGPT").disabled).toBe(false);
    vi.mocked(h.f.api.bootstrap).mockResolvedValueOnce({
      ...bootstrap(),
      configuration: h.configuration,
      engine: "running",
      engineRestarts: 1,
    });
    await act(async () => h.c.refresh());
    await h.render("restart");
    expect(h.c.getSnapshot().engineRestarts).toBe(1);
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    expect(h.host.textContent).not.toContain("send this preview again");
    await h.click("Discard preview");
    expect(h.c.getSnapshot().readPreview).toBeNull();
    expect(h.attempts()).toHaveLength(1);
  });

  const BUSY =
    "ChatGPT is busy with another request. Nothing was sent. You can send this preview again.";
  it("offers the same preview again after a confirmed busy Chat, including remount", async () => {
    const h = await approvedPreview();
    h.decision("CHATGPT_CONVERSATION_BUSY", "busy");
    await h.click("Send to ChatGPT");
    expect(h.host.textContent?.split(BUSY)).toHaveLength(2);
    expect(h.button("Send to ChatGPT").disabled).toBe(false);
    await h.render("busy-remount");
    expect(h.host.textContent).toContain(BUSY);
    expect(h.host.textContent).not.toContain("Submission was attempted");
    expect(h.button("Send to ChatGPT").disabled).toBe(false);
    expect(h.attempts()).toHaveLength(1);
    const reply = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(reply.promise);
    await act(async () => {
      h.button("Send to ChatGPT").click();
      h.button("Send to ChatGPT").click();
    });
    expect(h.attempts()).toHaveLength(2);
    expect(h.attempts()[1]).not.toBe(h.attempts()[0]);
    expect(h.host.textContent).toContain("Submission is pending");
    expect(h.host.textContent).not.toContain(BUSY);
    await act(async () => reply.reject(new Error("reply lost")));
    await h.render("lost-second-remount");
    expect(h.host.textContent).toContain("Submission was attempted");
    expect(h.host.textContent).not.toContain(BUSY);
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    await h.click("Send to ChatGPT");
    expect(h.attempts()).toHaveLength(2);
  });
  it.each([
    "CHATGPT_CONVERSATION_REFUSED",
    "CHATGPT_CONVERSATION_UNCONFIRMED",
    "CHATGPT_TASK_IN_PROGRESS",
  ])("keeps Send disabled after %s, including remount", async (error) => {
    const h = await approvedPreview();
    h.answer(error);
    await h.click("Send to ChatGPT");
    await h.render("refused-remount");
    expect(h.host.textContent).not.toContain(BUSY);
    expect(h.button("Send to ChatGPT").disabled).toBe(true);
    await h.click("Send to ChatGPT");
    expect(h.attempts()).toHaveLength(1);
  });
  it("does not dispatch on StrictMode mount, rerender or remount; requires explicit folder selection", async () => {
    const h = await mount();
    expect(h.button("Choose file…").disabled).toBe(true);
    await h.render();
    await h.render("remounted");
    expect(h.calls()).toEqual([]);
    expect(h.f.api.task).not.toHaveBeenCalled();
    expect(h.host.textContent).not.toMatch(/sign.in|Open ChatGPT/iu);
    expect(
      [...h.host.querySelectorAll("button")].some((button) =>
        /send/iu.test(button.textContent ?? ""),
      ),
    ).toBe(false);
    await h.select();
    expect(h.button("Choose file…").disabled).toBe(false);
    expect(h.calls()).toEqual([]);
  });
  it("prepares one selected file, shows safe metadata, and discards exactly that operation", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    expect(h.calls()).toEqual([
      { kind: "chatgpt.prepare-readonly-task", workspaceId },
    ]);
    expect(h.host.textContent).toContain("Project / docs/readme.txt");
    expect(h.host.textContent).toContain("321 bytes");
    expect(h.host.textContent).toContain("24000 of 24000 context characters");
    expect(h.host.textContent).toContain("Context is truncated");
    expect(h.host.textContent).toContain(operationId);
    expect(h.host.textContent).toContain("Configuration revision: 1");
    expect(h.host.textContent).toContain("Excluded: private");
    expect(h.host.querySelector("time")?.dateTime).toBe(preview().expiresAt);
    expect(h.button("Choose file…").disabled).toBe(true);
    await h.click("Discard preview");
    expect(h.calls()[1]).toEqual({
      kind: "chatgpt.cancel-readonly-task",
      operationId,
    });
    expect(h.host.textContent).toContain("The exact preview was discarded.");
    expect(h.host.textContent).not.toContain(operationId);
    expect(h.button("Choose file…").disabled).toBe(false);
    const first = Object.keys(h.c.getSnapshot().intents).find((id) =>
      id.startsWith("chat-readonly:prepare:"),
    );
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({ operationId: otherOperationId }),
    });
    await h.click("Choose file…");
    const next = Object.keys(h.c.getSnapshot().intents).filter((id) =>
      id.startsWith("chat-readonly:prepare:"),
    );
    expect(next).toHaveLength(2);
    expect(next[1]).not.toBe(first);
    expect(h.button("Discard preview").disabled).toBe(false);
    expect(h.f.api.task).not.toHaveBeenCalled();
  });
  it("latches double clicks before React disables Prepare and Discard", async () => {
    const h = await mount();
    const prepare = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(prepare.promise);
    await h.select();
    await act(async () => {
      const button = h.button("Choose file…");
      button.click();
      button.click();
    });
    expect(h.calls()).toHaveLength(1);
    await act(async () =>
      prepare.resolve({
        ok: true,
        snapshot: h.configuration,
        evidence: preview(),
      }),
    );
    const discard = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(discard.promise);
    await act(async () => {
      const button = h.button("Discard preview");
      button.click();
      button.click();
    });
    expect(h.calls()).toHaveLength(2);
    await act(async () =>
      discard.resolve({
        ok: true,
        discarded: operationId,
        snapshot: h.configuration,
      }),
    );
  });
  it("retires exactly a confirmed Discard even when a newer refresh retains its old evidence", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const retainedEvidence = h.c.getSnapshot().evidence;
    const discard = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(discard.promise);
    await h.click("Discard preview");
    // Begin a newer request without accepting its snapshot. The real controller
    // ignores the older Discard snapshot but still confirms its exact command.
    const refreshReply = deferred<unknown>();
    vi.mocked(h.f.api.bootstrap).mockReturnValueOnce(refreshReply.promise);
    let refresh!: Promise<void>;
    await act(async () => {
      refresh = h.c.refresh();
    });
    await act(async () =>
      discard.resolve({
        ok: true,
        discarded: operationId,
        snapshot: h.configuration,
      }),
    );
    expect(h.c.getSnapshot().evidence).toBe(retainedEvidence);
    expect(h.button("Choose file…").disabled).toBe(false);
    expect(h.host.textContent).not.toContain(operationId);
    expect(h.host.querySelectorAll("button")).toHaveLength(1);
    await h.render("confirmed-discard-remount");
    expect(h.calls()).toHaveLength(2);
    await h.select();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({
        operationId: otherOperationId,
        relativePath: "docs/second.txt",
      }),
    });
    await h.click("Choose file…");
    expect(h.calls()).toEqual([
      { kind: "chatgpt.prepare-readonly-task", workspaceId },
      { kind: "chatgpt.cancel-readonly-task", operationId },
      { kind: "chatgpt.prepare-readonly-task", workspaceId },
    ]);
    expect(h.host.textContent).toContain("docs/second.txt");
    expect(h.button("Discard preview").disabled).toBe(false);
    await act(async () => {
      refreshReply.resolve({ ...bootstrap(), configuration: h.configuration });
      await refresh;
    });
    expect(h.host.textContent).toContain(otherOperationId);
    expect(h.calls()).toHaveLength(3);
  });
  it("does not project a different retained operation away after a confirmed Discard", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const discard = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(discard.promise);
    await h.click("Discard preview");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({ operationId: otherOperationId }),
    });
    await act(async () =>
      h.c.configure(
        { kind: "chatgpt.prepare-readonly-task", workspaceId },
        "foreign-prepare",
      ),
    );
    await act(async () =>
      discard.resolve({
        ok: true,
        discarded: operationId,
        snapshot: h.configuration,
      }),
    );
    expect(h.c.getSnapshot().evidence?.value).toMatchObject({
      operationId: otherOperationId,
    });
    expect(h.host.textContent).toContain(otherOperationId);
    expect(h.host.textContent).not.toContain(operationId);
    expect(h.button("Choose file…").disabled).toBe(true);
    expect(h.button("Discard preview").disabled).toBe(true);
    await h.click("Choose file…");
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(3);
  });
  it("keeps operation and revision in optional Details and explains the preview in user terms", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const details = h.host.querySelector("details")!;
    expect(details.open).toBe(false);
    expect(details.textContent).toContain(operationId);
    expect(details.textContent).toContain("Configuration revision: 1");
    const defaultView = h.host.cloneNode(true) as HTMLElement;
    defaultView.querySelectorAll("details").forEach((node) => node.remove());
    expect(defaultView.textContent).toContain("Nothing is sent to ChatGPT");
    expect(defaultView.textContent).not.toMatch(
      /existing preview owner|revision|operation|request correlation|interface/iu,
    );
    await act(async () => details.querySelector("summary")!.click());
    expect(h.calls()).toHaveLength(1);
  });
  it.each(["wrong build", "no read candidate"])(
    "offers no folder with %s",
    async (condition) => {
      const configuration = configured();
      if (condition === "wrong build")
        configuration.assessment.buildId = "9".repeat(64);
      else configuration.assessment.folders[0]!.readCandidate = false;
      const h = await mount(configuration);
      expect(h.host.querySelectorAll("option")).toHaveLength(1);
      await h.click("Choose file…");
      expect(h.calls()).toEqual([]);
    },
  );
  it("rechecks live state if a click races a stale render", async () => {
    const h = await mount();
    await h.select();
    await act(async () => {
      h.f.emit("tasks", {});
      h.button("Choose file…").click();
    });
    expect(h.calls()).toEqual([]);
    expect(h.button("Choose file…").disabled).toBe(true);
  });
  it("never cancels or acknowledges during remount, including while Prepare is in flight", async () => {
    const h = await mount();
    const reply = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(reply.promise);
    await h.select();
    await h.click("Choose file…");
    await h.render("while-pending");
    await act(async () =>
      reply.resolve({
        ok: true,
        snapshot: h.configuration,
        evidence: preview(),
      }),
    );
    expect(h.host.textContent).toContain(operationId);
    expect(h.button("Discard preview").disabled).toBe(false);
    await h.render("again");
    expect(h.calls()).toHaveLength(1);
    expect(h.f.api.task).not.toHaveBeenCalled();
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(2);
  });
  it("retains exact window correlation through remount and a same-revision refresh", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const retained = h.c.getSnapshot().readPreview;
    await h.render("remounted");
    expect(h.button("Discard preview").disabled).toBe(false);
    await act(async () => h.c.refresh());
    expect(h.c.getSnapshot().evidence).toBeNull();
    expect(h.c.getSnapshot().readPreview).toBe(retained);
    expect(h.button("Choose file…").disabled).toBe(true);
    expect(h.button("Discard preview").disabled).toBe(false);
    expect(h.calls()).toHaveLength(1);
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(2);
    expect(h.c.getSnapshot().readPreview).toBeNull();
  });
  it("withdraws Discard after a configuration revision changes, without losing metadata", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    vi.mocked(h.f.api.bootstrap).mockResolvedValue({
      ...bootstrap(),
      configuration: configured(2),
    });
    await act(async () => h.c.refresh());
    expect(h.host.textContent).toContain(operationId);
    expect(h.host.textContent).toContain("Configuration revision: 1");
    expect(h.button("Discard preview").disabled).toBe(true);
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(1);
  });
  it("does not bind preview evidence returned at a different revision", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: configured(2),
      evidence: preview(),
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(h.host.textContent).toContain("current state is unavailable");
  });
  it("does not bind evidence for another workspace", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({ workspaceId: otherWorkspaceId }),
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(h.host.textContent).toContain("current state is unavailable");
  });
  it("rejects a late preview when a newer same-revision configure crossed it", async () => {
    const h = await mount();
    const reply = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(reply.promise);
    await h.select();
    await h.click("Choose file…");
    await act(async () =>
      h.c.configure(
        { kind: "computer.rename", name: "New name" },
        "other-action",
      ),
    );
    await act(async () =>
      reply.resolve({
        ok: true,
        snapshot: h.configuration,
        evidence: preview(),
      }),
    );
    expect(h.c.getSnapshot().evidence).toBeNull();
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(h.host.textContent).toContain("current state is unavailable");
    expect(h.calls()).toHaveLength(2);
  });
  it("rejects foreign same-revision evidence arriving after our preview but before its continuation", async () => {
    const h = await mount();
    const configure = h.c.configure.bind(h.c);
    vi.spyOn(h.c, "configure").mockImplementationOnce(async (command, id) => {
      const result = await configure(command, id);
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: true,
        snapshot: h.configuration,
        evidence: preview({ operationId: otherOperationId }),
      });
      await configure(
        { kind: "chatgpt.prepare-readonly-task", workspaceId },
        "foreign-prepare",
      );
      return result;
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.host.textContent).toContain(operationId);
    expect(h.c.getSnapshot().intents["foreign-prepare"]?.state).toBe("unknown");
    expect(h.c.getSnapshot().readPreview?.value.operationId).toBe(operationId);
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(
      h
        .calls()
        .every((command) => command.kind !== "chatgpt.cancel-readonly-task"),
    ).toBe(true);
  });
  it("does not cancel replacement evidence if its rendered Discard button is clicked before rerender", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({ operationId: otherOperationId }),
    });
    await act(async () => {
      await h.c.configure(
        { kind: "chatgpt.prepare-readonly-task", workspaceId },
        "foreign-prepare",
      );
      h.button("Discard preview").click();
    });
    expect(h.calls()).toHaveLength(2);
    expect(h.button("Discard preview").disabled).toBe(true);
  });
  it.each(["prepare", "discard"])(
    "keeps unknown %s nonretryable through remount and refresh",
    async (action) => {
      const h = await mount();
      await h.select();
      if (action === "discard") await h.click("Choose file…");
      vi.mocked(h.f.api.configure).mockRejectedValueOnce(
        new Error("lost reply"),
      );
      await h.click(action === "prepare" ? "Choose file…" : "Discard preview");
      expect(h.host.textContent).toContain("The result is unknown");
      if (action === "discard") {
        expect(h.host.textContent).toContain(operationId);
        expect(h.c.getSnapshot().evidence?.value).toMatchObject({
          operationId,
        });
        expect(h.button("Discard preview").disabled).toBe(true);
      }
      const count = h.calls().length;
      await h.render("unknown-remount");
      expect(h.host.textContent).toContain("The result is unknown");
      await act(async () => h.c.refresh());
      await h.click("Choose file…");
      await h.click("Discard preview");
      expect(h.calls()).toHaveLength(count);
      expect(
        Object.values(h.c.getSnapshot().intents).some(
          (intent) => intent.state === "unknown",
        ),
      ).toBe(true);
    },
  );
  it("allows a fresh explicit picker after a confirmed picker cancellation", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "WORKSPACE_FILE_PICKER_CANCELLED",
      snapshot: h.configuration,
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.button("Choose file…").disabled).toBe(false);
    expect(h.host.textContent).toContain("Cancelled.");
    expect(h.host.textContent).not.toContain("refused");
    await h.click("Choose file…");
    expect(h.calls()).toHaveLength(2);
    expect(h.button("Discard preview").disabled).toBe(false);
  });
  it("lets the file be chosen again after a preparation whose outcome is unknown", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "CHATGPT_TASK_REQUIRES_REVIEW",
      snapshot: h.configuration,
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.host.textContent).toContain(
      "It is not known whether the file was prepared.",
    );
    expect(h.host.textContent).not.toContain("refused");
    await h.click("Choose file…");
    expect(h.calls()).toHaveLength(2);
    expect(h.button("Discard preview").disabled).toBe(false);
  });
  it("shows a discard whose outcome is unknown as unknown and asks again until it is confirmed", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "CHATGPT_TASK_REQUIRES_REVIEW",
      discard: { operationId, next: "again" },
      snapshot: h.configuration,
    });
    await h.click("Discard preview");
    expect(h.host.textContent).toContain(operationId);
    expect(h.host.textContent).toContain(
      "It is not known yet whether this preview was discarded.",
    );
    expect(h.host.textContent).not.toContain("refused");
    expect(h.button("Choose file…").disabled).toBe(true);
    await h.render("remounted");
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(3);
    expect(h.calls()[2]).toEqual(h.calls()[1]);
    expect(h.host.textContent).not.toContain(operationId);
    expect(h.button("Choose file…").disabled).toBe(true);
  });
  it("does not retry a refused Discard or interpret expiry as confirmed retirement", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({
        expiresAt: "2020-01-01T00:00:00.000Z",
        contextTruncated: false,
      }),
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.host.textContent).not.toContain("Context is truncated");
    expect(h.host.textContent).toContain(
      "An expired preview may still need to be discarded",
    );
    expect(h.button("Discard preview").disabled).toBe(false);
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      error: "CHATGPT_TASK_PREVIEW_NOT_FOUND",
      discard: { operationId, next: "blocked" },
      snapshot: h.configuration,
    });
    await h.click("Discard preview");
    expect(h.host.textContent).toContain(operationId);
    expect(h.host.textContent).toContain("Discard was refused");
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(2);
  });
  it("cannot prepare while another facade action is pending or unknown", async () => {
    const h = await mount();
    await h.select();
    const reply = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(reply.promise);
    let action!: ReturnType<WindowController["configure"]>;
    await act(async () => {
      action = h.c.configure(
        { kind: "computer.rename", name: "New name" },
        "other-action",
      );
      h.button("Choose file…").click();
    });
    expect(h.calls()).toHaveLength(1);
    expect(h.button("Choose file…").disabled).toBe(true);
    await act(async () => {
      reply.reject(new Error("lost reply"));
      await action;
    });
    await h.click("Choose file…");
    expect(h.calls()).toHaveLength(1);
    expect(h.button("Choose file…").disabled).toBe(true);
  });
  it("keeps an applied Prepare without evidence blocked, including after remount", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.host.textContent).toContain("current state is unavailable");
    expect(h.button("Discard preview").disabled).toBe(true);
    await h.render("no-evidence");
    await h.click("Choose file…");
    expect(h.calls()).toHaveLength(1);
  });
  it("remounts during Discard without repeating it and observes its confirmed completion", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const reply = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(reply.promise);
    await h.click("Discard preview");
    await h.render("discard-pending");
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(2);
    await act(async () =>
      reply.resolve({
        ok: true,
        discarded: operationId,
        snapshot: h.configuration,
      }),
    );
    expect(h.host.textContent).not.toContain(operationId);
    await h.select();
    expect(h.button("Choose file…").disabled).toBe(false);
    expect(h.calls()).toHaveLength(2);
  });
  it("checks Discard against live stale state even before React rerenders", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    await act(async () => {
      h.f.emit("tasks", { malformed: true });
      h.button("Discard preview").click();
    });
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(h.calls()).toHaveLength(1);
    expect(h.host.textContent).toContain(operationId);
  });
  it("uses explicit inspect then confirmation, retains account state across remount, and never sends", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const original = h.c.getSnapshot().readPreview!;
    const confirmationId = "77777777-7777-4777-8777-777777777777";
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({ account: { confirmationId, state: "observed" } }),
    });
    await h.click("Inspect current account");
    expect(h.calls()[1]).toEqual({
      kind: "chatgpt.inspect-readonly-account",
      operationId,
    });
    expect(h.c.getSnapshot().readPreview?.prepareIntention).toBe(
      original.prepareIntention,
    );
    await h.render("observed-remount");
    expect(h.button("Use this account").disabled).toBe(false);
    expect(h.calls()).toHaveLength(2);
    const approval = deferred<unknown>();
    vi.mocked(h.f.api.configure).mockReturnValueOnce(approval.promise);
    await act(async () => {
      h.button("Use this account").click();
      h.button("Use this account").click();
    });
    expect(h.calls()[2]).toEqual({
      kind: "chatgpt.approve-readonly-account",
      operationId,
      confirmationId,
    });
    await h.render("confirmation-pending");
    expect(h.button("Use this account").disabled).toBe(true);
    await act(async () =>
      approval.resolve({
        ok: true,
        snapshot: h.configuration,
        evidence: preview({ account: { confirmationId, state: "approved" } }),
      }),
    );
    await h.render("approved-remount");
    expect(h.host.textContent).toContain(
      "Account confirmed for this preview. Nothing has been sent.",
    );
    expect(h.c.getSnapshot().readPreview?.value.account?.state).toBe(
      "approved",
    );
    expect(h.calls()).toHaveLength(3);
    expect(h.f.api.task).not.toHaveBeenCalled();
    await h.click("Discard preview");
    expect(h.calls()[3]).toEqual({
      kind: "chatgpt.cancel-readonly-task",
      operationId,
    });
    expect(h.c.getSnapshot().readPreview).toBeNull();
  });
  it.each([
    "unknown",
    "wrong-operation",
    "wrong-confirmation",
    "wrong-metadata",
    "not-approved",
  ])(
    "keeps %s account confirmation unconfirmed across remount without another effect",
    async (variant) => {
      const h = await mount();
      await h.select();
      await h.click("Choose file…");
      const confirmationId = "77777777-7777-4777-8777-777777777777";
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: true,
        snapshot: h.configuration,
        evidence: preview({ account: { confirmationId, state: "observed" } }),
      });
      await h.click("Inspect current account");
      vi.mocked(h.f.api.configure).mockResolvedValueOnce(
        variant === "unknown"
          ? {
              ok: false,
              snapshot: h.configuration,
              error: "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED",
            }
          : {
              ok: true,
              snapshot: h.configuration,
              evidence: preview({
                operationId:
                  variant === "wrong-operation"
                    ? otherOperationId
                    : operationId,
                relativePath:
                  variant === "wrong-metadata"
                    ? "different.txt"
                    : "docs/readme.txt",
                account: {
                  confirmationId:
                    variant === "wrong-confirmation"
                      ? otherOperationId
                      : confirmationId,
                  state: variant === "not-approved" ? "observed" : "approved",
                },
              }),
            },
      );
      await h.click("Use this account");
      expect(h.c.getSnapshot().readPreview?.value.account?.state).toBe(
        "observed",
      );
      await h.render("unknown-approval");
      expect(h.host.textContent).toContain("result is unknown");
      expect(h.button("Use this account").disabled).toBe(true);
      expect(h.button("Discard preview").disabled).toBe(true);
      await h.click("Use this account");
      expect(h.calls()).toHaveLength(3);
    },
  );
  it("keeps a known refused account inspection one-shot but permits exact Discard", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: false,
      snapshot: h.configuration,
      error: "CHATGPT_ACCOUNT_UNAVAILABLE",
    });
    await h.click("Inspect current account");
    await h.render("inspection-refused");
    expect(h.button("Inspect current account").disabled).toBe(true);
    expect(h.button("Discard preview").disabled).toBe(false);
    await h.click("Inspect current account");
    expect(h.calls()).toHaveLength(2);
    await h.click("Discard preview");
    expect(h.calls()).toHaveLength(3);
  });
  it("never upgrades inspection to approval without explicit confirmation", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({
        account: { confirmationId: otherOperationId, state: "approved" },
      }),
    });
    await h.click("Inspect current account");
    expect(Object.values(h.c.getSnapshot().intents)).toContainEqual(
      expect.objectContaining({
        state: "unknown",
        code: "READ_ACCOUNT_UNCONFIRMED",
      }),
    );
    expect(h.c.getSnapshot().readPreview?.value.account).toBeUndefined();
    expect(h.host.textContent).not.toContain("Account confirmed");
    await h.render("unexpected-approved-inspection");
    expect(h.host.textContent).not.toContain("Account confirmed");
    expect(h.calls()).toHaveLength(2);
  });
  it("does not show approval from rejected wrong-workspace metadata", async () => {
    const h = await mount();
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({
        workspaceId: otherWorkspaceId,
        account: { confirmationId: otherOperationId, state: "approved" },
      }),
    });
    await h.select();
    await h.click("Choose file…");
    expect(h.c.getSnapshot().readPreview).toBeNull();
    expect(h.host.textContent).not.toContain("Account confirmed");
    await h.render("uncorrelated-approved");
    expect(h.host.textContent).not.toContain("Account confirmed");
    expect(h.host.textContent).toContain("result is unknown");
  });
  it("does not display approval until its evidence intention is settled applied", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    const retained = h.c.getSnapshot().readPreview!;
    const intention = "pending-approval";
    const snapshot = {
      ...h.c.getSnapshot(),
      intents: {
        ...h.c.getSnapshot().intents,
        [intention]: { id: intention, state: "pending" as const, code: null },
      },
      readPreview: {
        ...retained,
        evidenceIntention: intention,
        value: preview({
          account: { confirmationId: otherOperationId, state: "approved" },
        }),
      },
    };
    await act(async () =>
      h.root.render(<ChatReadonly snapshot={snapshot} facade={h.c} />),
    );
    expect(h.host.textContent).not.toContain("Account confirmed");
    expect(h.button("Discard preview").disabled).toBe(true);
    expect(h.calls()).toHaveLength(1);
  });
  it.each(["observed", "approved"] as const)(
    "does not import unsolicited %s account from initial Prepare",
    async (state) => {
      const h = await mount();
      vi.mocked(h.f.api.configure).mockResolvedValueOnce({
        ok: true,
        snapshot: h.configuration,
        evidence: preview({
          account: { confirmationId: otherOperationId, state },
        }),
      });
      await h.select();
      await h.click("Choose file…");
      expect(Object.values(h.c.getSnapshot().intents)).toContainEqual(
        expect.objectContaining({
          state: "unknown",
          code: "READ_PREVIEW_UNCONFIRMED",
        }),
      );
      expect(h.c.getSnapshot().readPreview).toBeNull();
      expect(h.host.textContent).not.toContain("Account confirmed");
      await h.render("unsolicited-account");
      expect(h.host.textContent).not.toContain("Account confirmed");
      expect(h.button("Inspect current account").disabled).toBe(true);
      expect(h.calls()).toHaveLength(1);
    },
  );

  it("does not bind approval without the previously observed confirmation", async () => {
    const h = await mount();
    await h.select();
    await h.click("Choose file…");
    vi.mocked(h.f.api.configure).mockResolvedValueOnce({
      ok: true,
      snapshot: h.configuration,
      evidence: preview({
        account: { confirmationId: otherOperationId, state: "approved" },
      }),
    });
    let result;
    await act(async () => {
      result = await h.c.configure(
        {
          kind: "chatgpt.approve-readonly-account",
          operationId,
          confirmationId: otherOperationId,
        },
        "uncorrelated-approval",
      );
    });
    expect(result).toMatchObject({
      state: "unknown",
      code: "READ_ACCOUNT_UNCONFIRMED",
    });
    expect(h.c.getSnapshot().readPreview?.value.account).toBeUndefined();
    expect(h.host.textContent).not.toContain("Account confirmed");
    expect(h.calls()).toHaveLength(2);
  });
});
