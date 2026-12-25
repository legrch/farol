import { afterEach, describe, expect, it, vi, type Mock } from "vitest";
import { confirmSeparateAppVerificationAttempt } from "./attempt";
import { connectorVerificationProof } from "./proof";
import { appVerificationBegun } from "../../../tests/support/app-verification";
import type { ComputerCustodyBegin } from "../bridge/wire";
import { channels } from "../../../src/pkg/ipc/channels";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import { createConnectorVerify, type ConnectorVerifyPorts } from "./verify";
import {
  openAdmission,
  openFacts,
} from "../../../tests/support/desktop-admission";

// The verification sequence over scripted owners. Every port reads `state` when
// it is called, so a test changes one field and the next read sees it. One
// ordered log records each effect, so a test can assert refusal order and call
// order together. No window, Go core, ChatGPT page, settings store or file runs.
// The single ChatGPT message is `send`: every refusal test asserts it was never
// called.
const challengeSha256 = "c".repeat(64);
const runtimeGeneration = "b".repeat(64);
const connectorMessages = [
  "CHATGPT_APP_SELECTION_MISSING",
  "CHATGPT_APP_SELECTION_AMBIGUOUS",
  "CHATGPT_APP_SELECTION_CONFLICT",
  "CHATGPT_APP_SELECTION_LOST",
  "CHATGPT_COMPOSER_DRAFT_PRESENT",
  "CHATGPT_TEMPORARY_CHAT_REQUIRED",
  "CHATGPT_INSTANT_MODEL_REQUIRED",
] as const;

afterEach(() => vi.restoreAllMocks());

type Options = Readonly<{ attached?: boolean }>;

function build(options: Options = {}) {
  const settings = guidedSettingsFixture();
  const connector = settings.connectors.secureMcp;
  const attachment = connector.attachment;
  connector.attachment = null;
  connector.appVerificationPending = true;
  connector.chatgptApp = {
    name: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: 1,
  };
  connector.challenge = {
    value: "00000000-0000-4000-8000-000000000003",
    challengeSha256,
    runtimeGeneration,
    computerGeneration: 1,
    buildId: fixtureBuildId,
    preparedAt: "2026-01-01T00:00:00.000Z",
  };
  settings.setup.connect.outcomeUnknown = true;
  if (options.attached) {
    connector.attachment = attachment;
    connector.challenge = null;
    connector.appVerificationPending = false;
    settings.setup.connect.outcomeUnknown = false;
  }
  const expected = {
    ownerAuthorized: true as const,
    appName: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: 1,
    computerGeneration: 1,
    runtimeGeneration,
    buildId: fixtureBuildId,
    workspaceId: fixtureWorkspaceId,
    challengeSha256,
  };
  const binding = {
    buildId: fixtureBuildId,
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  const events: string[] = [];
  const state = {
    settings,
    status: "ready" as "ready" | "error",
    sent: false,
    observeError: null as unknown,
    preflight: { ready: true } as
      { ready: true } | { ready: false; stage: string; signedOut?: true },
    routeResult: { state: "receipt_confirmed" } as {
      state: string;
      code?: string;
    },
    confirm: 1,
    waitResult: "read" as "read" | "throw" | "null",
    checked: { ok: true, evidence: "checked" } as unknown,
    uuid: "00000000-0000-4000-8000-0000000000aa",
    taskId: "",
    embedded: true,
    ready: true,
  };
  const snapshot = () =>
    state.status === "ready"
      ? { status: "ready" as const, settings: state.settings }
      : { status: "error" as const, error: "SETTINGS_READ_FAILED" };
  // Go's owner of the app check, as the settings service asks it.
  const answered = (
    more: { code?: string; begun?: object } = {},
    status = "done",
  ) => ({
    result: { ok: status === "done", error: more.code },
    answer: { status, ...more },
  });
  const makeConfiguration = () => {
    const commands = {
      begin: vi.fn(async (body: object) => {
        events.push("begin");
        const { status, ...said } = appVerificationBegun(
          state.settings,
          fixtureBuildId,
          body as ComputerCustodyBegin,
        );
        return answered(said, status);
      }),
      claim: vi.fn(async (_body: object) => {
        events.push("claim");
        return answered();
      }),
      clear: vi.fn(async (_body: object) => {
        events.push("clear-pending");
        return answered();
      }),
    };
    return {
      snapshot: vi.fn(snapshot),
      ...commands,
      custody: vi.fn((call: keyof typeof commands, body: object) =>
        commands[call](body),
      ),
    };
  };
  const owner = {
    configuration: makeConfiguration() as ReturnType<
      typeof makeConfiguration
    > | null,
  };
  const send = vi.fn();
  const makeRoute = () => ({
    loadState: vi.fn(() => "loaded" as const),
    runReadonlyTask: vi.fn(
      async (
        prompt: string,
        files: unknown[],
        hooks: {
          onDispatchIntent?: () => Promise<void>;
          readConnectorReceipt?: () => Promise<boolean>;
        },
        profile: string,
        target: { name: string },
      ) => {
        events.push(`route:${profile}:${target.name}`);
        expect(files).toEqual([]);
        void prompt;
        try {
          await hooks.onDispatchIntent?.();
        } catch {
          // The route reports a refused dispatch as a failure before submit.
          return { state: "failed_before_submit", code: "DISPATCH_REFUSED" };
        }
        if (state.routeResult.state === "receipt_confirmed") {
          send();
          state.sent = true;
        }
        return state.routeResult;
      },
    ),
  });
  const live = {
    route: makeRoute() as ReturnType<typeof makeRoute> | null,
    core: {
      observeComputerConnectorVerification: vi.fn(async () => {
        events.push("observe");
        if (state.observeError) throw state.observeError;
        return state.sent
          ? {
              binding,
              receipt: {
                challengeSha256,
                workspaceId: fixtureWorkspaceId,
                binding,
              },
            }
          : { binding };
      }),
    } as {
      observeComputerConnectorVerification: ReturnType<typeof vi.fn>;
    } | null,
    runtime: {} as object | null,
    window: {
      isDestroyed: vi.fn(() => false),
      webContents: {
        isDestroyed: vi.fn(() => false),
        send: vi.fn(),
      },
    } as {
      isDestroyed: Mock<() => boolean>;
      webContents: {
        isDestroyed: Mock<() => boolean>;
        send: ReturnType<typeof vi.fn>;
      };
    } | null,
  };
  const facts = openFacts();
  const admission = openAdmission(
    {
      chatGptReadonlyTask: () => false,
      directChatStart: () => false,
      workspaceEdit: () => false,
      codexAgent: () => false,
      hostCheck: () => false,
      connectorStart: () => false,
      engineRestart: () => false,
      engineDown: () => false,
    },
    facts,
  );
  const reserved: string[] = [];
  const reserveAdmitted = admission.reserveAdmitted.bind(admission);
  vi.spyOn(admission, "reserveAdmitted").mockImplementation((kind, purpose) => {
    reserved.push(kind);
    return reserveAdmitted(kind, purpose);
  });
  const showMessageBox = vi.fn(async (_owner: unknown, _options: unknown) => {
    events.push("dialog");
    return { response: state.confirm };
  });
  const check = {
    testConnectionCommand: vi.fn(async (..._args: unknown[]) => state.checked),
    checkSecureMcpAttachment: vi.fn(async (..._args: unknown[]) => {
      events.push("attachment-check");
      return state.checked;
    }),
  };
  const sample = vi.fn(async () => ({ sampled: true }));
  const status = vi.fn();
  const ports = {
    configuration: () => owner.configuration,
    chatGptRoute: () => live.route,
    secureMcpConnectorRuntime: () => live.runtime,
    desktopGoCore: () => live.core,
    window: () => live.window,
    selectedTaskId: () => state.taskId,
    desktopAdmission: admission,
    buildIdentity: { buildId: fixtureBuildId },
    runtimeEnvironment: "test",
    randomUUID: () => state.uuid,
    configurationFailure: (error: string) => ({ ok: false, error }),
    embeddedBrowserEnabled: () => state.embedded,
    chatGptTaskAdmissionReady: () => state.ready,
    showMessageBox,
    connectorCheck: () => check,
    connectorConnection: { sample },
    currentConnectionStatus: status,
    connectorVerificationProof,
    confirmSeparateAppVerificationAttempt,
    prepareConnectorCheckDocument: vi.fn(
      async (_route: unknown, current: () => boolean) => {
        events.push(`document:${current()}`);
        return state.preflight;
      },
    ),
    waitForConnectorAppReceipt: vi.fn(
      async (
        read: () => Promise<unknown>,
        matches: (probe: never) => boolean,
      ) => {
        events.push("wait");
        if (state.waitResult === "throw") throw new Error("unreadable");
        if (state.waitResult === "null") return null;
        const probe = await read();
        return probe !== null && matches(probe as never) ? probe : probe;
      },
    ),
  };
  const verify = createConnectorVerify(
    ports as unknown as ConnectorVerifyPorts,
  );
  return {
    ...verify,
    ports,
    state,
    settings,
    connector,
    expected,
    binding,
    events,
    owner,
    live,
    admission,
    facts,
    reserved,
    send,
    check,
    sample,
    status,
    showMessageBox,
    claim: owner.configuration!.claim,
    answered,
    makeRoute,
    makeConfiguration,
    snapshot,
  };
}

type Built = ReturnType<typeof build>;
// What Go answers once the settings moved from under a check, and where the
// connector holds no proof.
const moved = {
  ok: false,
  error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
};
const unknown = {
  ok: false,
  error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
};
const unsaved = { ok: false, error: "SETTINGS_WRITE_FAILED" };
const unproven = { ok: false, error: "CONNECTOR_ATTACHMENT_NOT_FOUND" };
const clearsMoved = (f: Built, service = f.owner.configuration!) =>
  service.clear.mockImplementation(async () =>
    f.answered({ code: moved.error }, "refused"),
  );
const free = (f: Built) =>
  expect([
    f.admission.occupied("chatgpt-task"),
    f.admission.occupied("connector-task"),
  ]).toEqual([false, false]);

describe("refusals before any ChatGPT message", () => {
  const refusals: ReadonlyArray<readonly [string, string, (f: Built) => void]> =
    [
      [
        "the embedded browser is unavailable",
        "CONNECTOR_APP_VERIFICATION_UNAVAILABLE",
        (f) => {
          f.state.embedded = false;
        },
      ],
      [
        "settings are not built",
        "SETTINGS_UNAVAILABLE",
        (f) => {
          f.owner.configuration = null;
        },
      ],
      [
        "the ChatGPT route is not built",
        "SETTINGS_UNAVAILABLE",
        (f) => {
          f.live.route = null;
        },
      ],
      [
        "the connector runtime is not built",
        "SETTINGS_UNAVAILABLE",
        (f) => {
          f.live.runtime = null;
        },
      ],
      [
        "a ChatGPT task is running",
        "CHATGPT_TASK_IN_PROGRESS",
        (f) => {
          f.admission.reserveAdmitted("chatgpt-task");
        },
      ],
      [
        "a connector task is running",
        "CHATGPT_TASK_IN_PROGRESS",
        (f) => {
          f.admission.reserveAdmitted("connector-task");
        },
      ],
      [
        "the Go core is not built",
        "CONNECTOR_APP_VERIFICATION_NOT_READY",
        (f) => {
          f.live.core = null;
        },
      ],
      [
        "task admission is not ready",
        "CONNECTOR_APP_VERIFICATION_NOT_READY",
        (f) => {
          f.state.ready = false;
          f.settings.setup.connect.outcomeUnknown = false;
        },
      ],
      [
        "the browser document is not ready",
        "CHATGPT_ROUTE_UNAVAILABLE",
        (f) => {
          f.state.preflight = { ready: false, stage: "initial-readiness" };
          f.settings.setup.connect.outcomeUnknown = false;
        },
      ],
      [
        "ChatGPT is signed out",
        "CHATGPT_SIGN_IN_REQUIRED",
        (f) => {
          f.state.preflight = {
            ready: false,
            stage: "initial-readiness",
            signedOut: true,
          };
          f.settings.setup.connect.outcomeUnknown = false;
        },
      ],
    ];

  it.each(refusals)(
    "refuses when %s with %s, sends nothing and releases both routes",
    async (_name, code, arrange) => {
      const f = build();
      vi.spyOn(console, "warn").mockImplementation(() => {});
      const service = f.owner.configuration!;
      const route = f.live.route!;
      arrange(f);
      const result = await f.verifySecureMcpApp();
      expect(result).toMatchObject({ ok: false, error: code });
      expect(f.send).not.toHaveBeenCalled();
      expect(route.runReadonlyTask).not.toHaveBeenCalled();
      expect(f.showMessageBox).not.toHaveBeenCalled();
      expect(service.claim).not.toHaveBeenCalled();
      if (code !== "CHATGPT_TASK_IN_PROGRESS") free(f);
    },
  );

  // Go names the cause, whatever the settings shown here say.
  it.each([
    "SETTINGS_UNAVAILABLE",
    "CONNECTOR_APP_TARGET_REQUIRED",
    "CONNECTOR_APP_VERIFICATION_NOT_READY",
    "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
    "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED",
  ])("prepares and sends nothing where Go refuses with %s", async (code) => {
    const f = build();
    f.settings.setup.connect.outcomeUnknown = false;
    f.owner.configuration!.begin.mockImplementation(async () =>
      f.answered({ code }, "refused"),
    );
    expect(await f.verifySecureMcpApp()).toEqual({ ok: false, error: code });
    expect(f.owner.configuration!.begin).toHaveBeenCalledExactlyOnceWith({});
    expect(f.ports.prepareConnectorCheckDocument).not.toHaveBeenCalled();
    expect(f.showMessageBox).not.toHaveBeenCalled();
    expect(f.claim).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
    free(f);
  });

  // The question is asked twice here, and neither time may a missing answer
  // stand for a yes.
  const unanswered: ReadonlyArray<
    readonly [string, (f: Built) => Promise<ReturnType<Built["answered"]>>]
  > = [
    [
      "unknown",
      async (f) =>
        f.answered(
          { code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE" },
          "unknown",
        ),
    ],
    ["done without a scope", async (f) => f.answered()],
    [
      "done without an app",
      async (f) => f.answered({ begun: { scope: {}, prompt: "text" } }),
    ],
    [
      "lost",
      async () => {
        throw new Error("lost");
      },
    ],
  ];
  it.each(
    unanswered.flatMap(([name, answer]) =>
      ([1, 2] as const).map((time) => [name, time, answer] as const),
    ),
  )(
    "never takes an answer that is %s (question %s) for permission",
    async (_name, time, answer) => {
      const f = build();
      f.settings.setup.connect.outcomeUnknown = false;
      const { begin } = f.owner.configuration!;
      const said = begin.getMockImplementation()!;
      begin.mockImplementation((body) =>
        begin.mock.calls.length === time ? answer(f) : said(body),
      );
      expect(await f.verifySecureMcpApp()).toEqual({
        ok: false,
        error: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
      });
      expect(begin).toHaveBeenCalledTimes(time);
      expect(f.live.route!.runReadonlyTask).not.toHaveBeenCalled();
      expect(f.claim).not.toHaveBeenCalled();
      expect(f.send).not.toHaveBeenCalled();
      free(f);
    },
  );

  it("never touches the composer when the settings moved while the page was prepared", async () => {
    const f = build();
    f.settings.setup.connect.outcomeUnknown = false;
    f.ports.prepareConnectorCheckDocument.mockImplementation(async () => {
      f.connector.generation++;
      return { ready: true };
    });
    expect(await f.verifySecureMcpApp()).toEqual(moved);
    // Go is asked over what the check began with.
    expect(f.owner.configuration!.begin).toHaveBeenLastCalledWith({
      scope: expect.objectContaining({
        connectorGeneration: "1",
        challengeSha256,
      }),
    });
    expect(f.live.route!.runReadonlyTask).not.toHaveBeenCalled();
    expect(f.claim).not.toHaveBeenCalled();
    free(f);
  });

  it("warns with the preflight stage and nothing else when the document is not ready", async () => {
    const f = build();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    f.settings.setup.connect.outcomeUnknown = false;
    f.state.preflight = { ready: false, stage: "temporary-navigation" };
    await f.verifySecureMcpApp();
    expect(warn).toHaveBeenCalledExactlyOnceWith(
      `FAROL_CONNECTOR_CHECK_PREFLIGHT:${JSON.stringify({ schema: 1, stage: "temporary-navigation" })}`,
    );
  });

  it("refuses a closed desktop only after both routes are reserved", async () => {
    const f = build();
    f.settings.setup.connect.outcomeUnknown = false;
    f.admission.beginQuit();
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_NOT_READY",
    });
    expect(f.reserved).toEqual(["chatgpt-task", "connector-task"]);
    expect(f.send).not.toHaveBeenCalled();
    free(f);
  });

  it("asks and sends nothing while Go holds tasks off", async () => {
    const f = build();
    vi.spyOn(f.facts, "enter").mockResolvedValue({
      entered: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(await f.verifySecureMcpApp()).toEqual({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(f.events).toEqual([]);
    expect(f.send).not.toHaveBeenCalled();
    free(f);
  });

  it("reserves the two routes in order, before the first await", async () => {
    const f = build();
    f.settings.setup.connect.outcomeUnknown = false;
    const pending = f.verifySecureMcpApp();
    // Both are held by the time the first await (Go's own admission) starts.
    expect(f.reserved).toEqual(["chatgpt-task", "connector-task"]);
    expect(f.events).toEqual([]);
    await pending;
    expect(f.events[0]).toBe("begin");
  });
});

describe("the separate-app check", () => {
  it("refuses what Go says is not current before it observes or asks the owner", async () => {
    const f = build();
    expect(
      await f.verifySecureMcpApp({ ...f.expected, connectorGeneration: 9 }),
    ).toMatchObject({ error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" });
    const { ownerAuthorized: _authorized, ...scope } = f.expected;
    expect(f.owner.configuration!.begin).toHaveBeenCalledExactlyOnceWith({
      separate: {
        ...scope,
        connectorGeneration: "9",
        computerGeneration: "1",
      },
    });
    expect(f.events).toEqual(["begin"]);
    expect(f.send).not.toHaveBeenCalled();
  });

  it.each([
    ["a receipt", { receipt: {} }],
    ["a catalogue receipt", { catalogueReceipt: {} }],
    ["a receipt digest", { receiptSha256: "d".repeat(64) }],
  ])("refuses when Go already holds %s", async (_name, extra) => {
    const f = build();
    f.live.core!.observeComputerConnectorVerification.mockResolvedValue({
      binding: f.binding,
      ...extra,
    });
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED",
    });
    expect(f.showMessageBox).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses without a window to ask the owner in", async () => {
    const f = build();
    f.live.window = null;
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses a destroyed window the same way", async () => {
    const f = build();
    f.live.window!.isDestroyed.mockReturnValue(true);
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
    });
  });

  it("asks the owner in the native dialog, which defaults to Cancel, and refuses a Cancel", async () => {
    const f = build();
    f.state.confirm = 0;
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
    });
    expect(f.showMessageBox).toHaveBeenCalledTimes(1);
    expect(f.showMessageBox.mock.calls[0]?.[0]).toBe(f.live.window);
    expect(f.showMessageBox.mock.calls[0]?.[1]).toMatchObject({
      type: "question",
      buttons: ["Cancel", "Test in ChatGPT"],
      defaultId: 0,
      cancelId: 0,
      message: "Test this connection in ChatGPT?",
      detail: expect.stringContaining("Farol Dev"),
    });
    expect(f.send).not.toHaveBeenCalled();
    free(f);
  });

  it("maps an unreadable Go observation to unavailable state", async () => {
    const f = build();
    f.state.observeError = new Error("closed");
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("claims, sends once and publishes the attachment check after owner consent", async () => {
    const f = build();
    expect(await f.verifySecureMcpApp(f.expected)).toEqual(f.state.checked);
    expect(f.events).toEqual([
      "begin",
      "observe",
      "dialog",
      "observe",
      "begin",
      "document:true",
      "begin",
      "route:temporary-instant:Farol Dev",
      "claim",
      "wait",
      "observe",
      "attachment-check",
    ]);
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.check.checkSecureMcpAttachment).toHaveBeenCalledExactlyOnceWith(
      fixtureWorkspaceId,
      expect.objectContaining({
        challengeSha256,
        workspaceId: fixtureWorkspaceId,
        appName: "Farol Dev",
        buildId: fixtureBuildId,
      }),
    );
    free(f);
  });

  it("leaves the earlier mark when it was claimed and then not submitted", async () => {
    const f = build();
    f.state.routeResult = {
      state: "failed_before_submit",
      code: "CHATGPT_APP_SELECTION_LOST",
    };
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CHATGPT_APP_SELECTION_LOST",
    });
    expect(f.claim).toHaveBeenCalledTimes(1);
    expect(f.send).not.toHaveBeenCalled();
    // The mark is the earlier check's: withdrawing it would lose its outcome.
    expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ separate: true }),
    );
  });

  it("keeps the earlier unknown outcome for a legacy Test, with no dialog", async () => {
    const f = build();
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
    expect(f.showMessageBox).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });
});

describe("a check that is already attached", () => {
  it("goes to the explicit connection check with the selected task read at the call", async () => {
    const f = build({ attached: true });
    f.state.taskId = "task-7";
    expect(await f.verifySecureMcpApp()).toEqual(f.state.checked);
    expect(f.check.testConnectionCommand).toHaveBeenCalledExactlyOnceWith(
      {
        kind: "connector.test-connection",
        operationId: f.state.uuid,
        taskId: "task-7",
      },
      "setup",
    );
    expect(f.reserved).toEqual([]);
    expect(f.send).not.toHaveBeenCalled();
    expect(f.claim).not.toHaveBeenCalled();
  });

  it("is not taken for a separate check", async () => {
    const f = build({ attached: true });
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_NOT_READY",
    });
    expect(f.check.testConnectionCommand).not.toHaveBeenCalled();
  });
});

describe("the claim and the single message", () => {
  const fresh = () => {
    const f = build();
    f.settings.setup.connect.outcomeUnknown = false;
    return f;
  };

  it("sends one message with the text Go gave last, to the app Go named", async () => {
    const f = fresh();
    const { begin } = f.owner.configuration!;
    const said = begin.getMockImplementation()!;
    begin.mockImplementation(async (body) => {
      const { answer } = await said(body);
      const { scope } = (answer as { begun: { scope: object } }).begun;
      return f.answered({
        begun: { scope, prompt: `text ${begin.mock.calls.length}` },
      });
    });
    await f.verifySecureMcpApp();
    const route = f.live.route!.runReadonlyTask;
    expect(route).toHaveBeenCalledTimes(1);
    expect(route.mock.calls[0]![0]).toBe("text 2");
    expect(route.mock.calls[0]![4]).toEqual({ name: "Farol Dev" });
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it("claims and records a check without a folder", async () => {
    const f = fresh();
    f.settings.computer.workspaces = [];
    f.live.core!.observeComputerConnectorVerification.mockImplementation(
      async () =>
        f.state.sent
          ? {
              binding: f.binding,
              catalogueReceipt: {
                challengeSha256,
                workspaceCount: 0,
                binding: f.binding,
              },
            }
          : { binding: f.binding },
    );
    expect(await f.verifySecureMcpApp()).toEqual(f.state.checked);
    expect(f.claim).toHaveBeenCalledExactlyOnceWith({
      scope: expect.not.objectContaining({ workspaceId: expect.anything() }),
    });
    expect(f.check.checkSecureMcpAttachment).toHaveBeenCalledExactlyOnceWith(
      null,
      expect.objectContaining({ workspaceId: null, challengeSha256 }),
    );
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it("claims the checked binding once, before the message", async () => {
    const f = fresh();
    await f.verifySecureMcpApp();
    expect(f.claim).toHaveBeenCalledExactlyOnceWith({
      scope: {
        tunnelId: f.expected.tunnelId,
        connectorGeneration: "1",
        computerGeneration: "1",
        runtimeGeneration,
        challengeSha256,
        buildId: fixtureBuildId,
        workspaceId: fixtureWorkspaceId,
        appName: "Farol Dev",
      },
    });
    expect(f.claim.mock.invocationCallOrder[0]).toBeLessThan(
      f.send.mock.invocationCallOrder[0]!,
    );
  });

  it.each([
    ["refused", true],
    ["unknown", false],
  ] as const)(
    "sends nothing over a claim answered %s",
    async (status, leavesMark) => {
      const f = fresh();
      f.claim.mockImplementation(async () => f.answered({}, status));
      expect(await f.verifySecureMcpApp()).toMatchObject({ ok: false });
      expect(f.send).not.toHaveBeenCalled();
      // A refused claim marked nothing; an unknown one may have.
      expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ separate: leavesMark }),
      );
    },
  );

  it("sends nothing when Go refuses the claim of a binding that moved before dispatch", async () => {
    const f = fresh();
    f.claim.mockImplementation(async () =>
      f.answered(
        { code: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" },
        "refused",
      ),
    );
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        f.connector.generation++;
        await expect(hooks.onDispatchIntent?.()).rejects.toThrow(
          "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
        );
        return { state: "failed_before_submit", code: "SOMETHING" };
      },
    );
    clearsMoved(f);
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.claim).toHaveBeenCalledTimes(1);
    // Go is asked about the settings alone: a refused claim marked nothing.
    expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ separate: true }),
    );
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses to dispatch once the desktop is closed", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        f.admission.beginQuit();
        await expect(hooks.onDispatchIntent?.()).rejects.toThrow(
          "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
        );
        return { state: "failed_before_submit", code: "X" };
      },
    );
    await f.verifySecureMcpApp();
    expect(f.claim).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });

  it("claims only once however many times dispatch is announced", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        await hooks.onDispatchIntent?.();
        f.send();
        f.state.sent = true;
        return { state: "receipt_confirmed" };
      },
    );
    await f.verifySecureMcpApp();
    expect(f.claim).toHaveBeenCalledTimes(1);
  });

  it.each(connectorMessages)(
    "passes the pre-submit refusal %s through",
    async (code) => {
      const f = fresh();
      f.state.routeResult = { state: "failed_before_submit", code };
      expect(await f.verifySecureMcpApp()).toMatchObject({ error: code });
      expect(f.send).not.toHaveBeenCalled();
    },
  );

  it.each([
    [
      "not_authenticated",
      "CHATGPT_SIGN_IN_REQUIRED",
      "CHATGPT_SIGN_IN_REQUIRED",
    ],
    [
      "failed_before_submit",
      "CHATGPT_PAGE_UNREACHABLE",
      "CHATGPT_ROUTE_UNAVAILABLE",
    ],
    [
      "failed_before_submit",
      "CHATGPT_TASK_IN_PROGRESS",
      "CHATGPT_TASK_IN_PROGRESS",
    ],
  ])("says what a %s page (%s) is: %s", async (state, code, said) => {
    const f = fresh();
    f.state.routeResult = { state, code };
    expect(await f.verifySecureMcpApp()).toMatchObject({ error: said });
    expect(f.send).not.toHaveBeenCalled();
  });

  it.each(["failed_before_submit", "not_authenticated"])(
    "names any other %s refusal as before-submit and withdraws the mark",
    async (kind) => {
      const f = fresh();
      f.state.routeResult = { state: kind, code: "CHATGPT_SOMETHING_ELSE" };
      expect(await f.verifySecureMcpApp()).toMatchObject({
        error: "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
      });
      expect(f.send).not.toHaveBeenCalled();
      expect(f.owner.configuration!.clear).toHaveBeenCalledOnce();
    },
  );

  it("withdraws its own pending evidence after a refusal before submit", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        f.settings.setup.connect.outcomeUnknown = true;
        return { state: "failed_before_submit", code: "X" };
      },
    );
    await f.verifySecureMcpApp();
    expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith({
      scope: expect.objectContaining({
        challengeSha256,
        workspaceId: fixtureWorkspaceId,
      }),
      separate: false,
    });
  });

  it("keeps the unknown outcome when that withdrawal is refused", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        f.settings.setup.connect.outcomeUnknown = true;
        return { state: "failed_before_submit", code: "X" };
      },
    );
    f.owner.configuration!.clear.mockImplementation(async () =>
      f.answered({}, "unknown"),
    );
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
  });

  it("answers a pre-submit refusal after the binding moved with changed state", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => {
      f.connector.generation++;
      return { state: "failed_before_submit", code: "X" };
    });
    clearsMoved(f);
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    // It asks over what the check began with, not over what is saved now.
    expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith({
      scope: expect.objectContaining({
        connectorGeneration: "1",
        challengeSha256,
      }),
      separate: true,
    });
  });

  it("names the page's refusal when nothing was claimed and Go's answer is lost", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: "failed_before_submit",
      code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    }));
    f.owner.configuration!.clear.mockImplementation(async () =>
      f.answered({}, "unknown"),
    );
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it.each([
    ["outcome_unknown", "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"],
    ["completed", "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE"],
  ])("answers an unclaimed %s with %s", async (kind, code) => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: kind,
    }));
    expect(await f.verifySecureMcpApp()).toMatchObject({ error: code });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("never says a refusal when the binding moves after the claim", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        f.send();
        f.connector.generation++;
        return { state: "receipt_confirmed" };
      },
    );
    f.state.checked = moved;
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(f.send).toHaveBeenCalledTimes(1);
    // Go judges the binding the message was sent for, once.
    expect(f.check.checkSecureMcpAttachment).toHaveBeenCalledExactlyOnceWith(
      fixtureWorkspaceId,
      expect.objectContaining({ connectorGeneration: 1, challengeSha256 }),
    );
  });

  it("never sends a second message while it waits for the receipt", async () => {
    const f = fresh();
    f.state.waitResult = "null";
    f.state.checked = unproven;
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.live.route!.runReadonlyTask).toHaveBeenCalledTimes(1);
  });

  it("answers an unreadable receipt wait as an unknown outcome", async () => {
    const f = fresh();
    f.state.waitResult = "throw";
    f.state.checked = unproven;
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    });
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it("never records or refuses a receipt over a binding that moved while it was awaited", async () => {
    const f = fresh();
    f.ports.waitForConnectorAppReceipt.mockImplementation(async (read) => {
      f.connector.generation++;
      return read();
    });
    f.state.checked = moved;
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(f.check.checkSecureMcpAttachment).toHaveBeenCalledExactlyOnceWith(
      fixtureWorkspaceId,
      expect.objectContaining({ connectorGeneration: 1, challengeSha256 }),
    );
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it.each(["read", "null", "throw"] as const)(
    "says a recorded proof, a write that may have landed, or an unknown outcome (%s)",
    async (waited) => {
      const recorded = { ok: true, evidence: "recorded" };
      const refused = { ok: false, error: "CONNECTOR_ATTACHMENT_INVALID" };
      for (const [answer, said] of [
        [recorded, recorded],
        [unsaved, unsaved],
        [moved, unknown],
        [unproven, unknown],
        [refused, unknown],
      ]) {
        const f = fresh();
        f.state.waitResult = waited;
        f.state.checked = answer;
        expect(await f.verifySecureMcpApp()).toEqual(said);
        expect(f.send).toHaveBeenCalledTimes(1);
      }
    },
  );

  // A wait of so many polls that see no receipt, unless one ends it.
  const pollsWithoutReceipt = (f: Built, count: number) => {
    const probes: unknown[] = [];
    f.live.core!.observeComputerConnectorVerification.mockResolvedValue({
      binding: f.binding,
    });
    f.ports.waitForConnectorAppReceipt.mockImplementation(async (read) => {
      for (let n = 0; n < count; n += 1) {
        const probe = await read();
        probes.push(probe);
        if (probe !== null) return probe;
        await new Promise((resolve) => setImmediate(resolve));
      }
      return null;
    });
    return probes;
  };

  it("ends the wait at the poll after Go says that the settings moved", async () => {
    const f = fresh();
    const probes = pollsWithoutReceipt(f, 45);
    clearsMoved(f);
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(probes).toEqual([null, { state: "changed" }]);
    expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith({
      scope: expect.objectContaining({ challengeSha256 }),
      separate: true,
    });
    expect(f.check.checkSecureMcpAttachment).not.toHaveBeenCalled();
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["done", async (f: Built) => f.answered()],
    [
      "unknown",
      async (f: Built) => f.answered({ code: moved.error }, "unknown"),
    ],
    [
      "refused for another cause",
      async (f: Built) =>
        f.answered({ code: "SETTINGS_UNAVAILABLE" }, "refused"),
    ],
    [
      "lost",
      async () => {
        throw new Error("lost");
      },
    ],
  ])(
    "waits on over a question answered %s, and asks few",
    async (_name, answer) => {
      const f = fresh();
      const probes = pollsWithoutReceipt(f, 11);
      f.owner.configuration!.clear.mockImplementation(() => answer(f));
      f.state.checked = unproven;
      expect(await f.verifySecureMcpApp()).toEqual(unknown);
      expect(probes).toEqual(Array(11).fill(null));
      expect(f.owner.configuration!.clear).toHaveBeenCalledTimes(3);
    },
  );

  it("neither delays a poll nor asks again while a question is open", async () => {
    const f = fresh();
    const probes = pollsWithoutReceipt(f, 11);
    f.owner.configuration!.clear.mockImplementation(
      () => new Promise<never>(() => {}),
    );
    f.state.checked = unproven;
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(probes).toHaveLength(11);
    expect(f.owner.configuration!.clear).toHaveBeenCalledOnce();
  });

  it("holds neither route for long over a question that is never answered", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: "failed_before_submit",
      code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    }));
    f.owner.configuration!.clear.mockImplementation(
      () => new Promise<never>(() => {}),
    );
    vi.useFakeTimers();
    try {
      const pending = f.verifySecureMcpApp();
      await vi.advanceTimersByTimeAsync(1_999);
      expect(f.admission.occupied("chatgpt-task")).toBe(true);
      await vi.advanceTimersByTimeAsync(1);
      expect(await pending).toMatchObject({
        error: "CHATGPT_COMPOSER_DRAFT_PRESENT",
      });
      free(f);
    } finally {
      vi.useRealTimers();
    }
  });

  it("is only read as the receipt of this challenge and workspace", async () => {
    const f = fresh();
    let matches!: (probe: never) => boolean;
    f.ports.waitForConnectorAppReceipt.mockImplementation(async (read, m) => {
      matches = m;
      return read();
    });
    await f.verifySecureMcpApp();
    expect(
      matches({
        state: "receipt",
        challengeSha256,
        workspaceId: fixtureWorkspaceId,
      } as never),
    ).toBe(true);
    expect(
      matches({
        state: "receipt",
        challengeSha256: "e".repeat(64),
        workspaceId: fixtureWorkspaceId,
      } as never),
    ).toBe(false);
    expect(
      matches({
        state: "receipt",
        challengeSha256,
        workspaceId: null,
      } as never),
    ).toBe(false);
    expect(matches({ state: "changed" } as never)).toBe(true);
  });

  it("releases both routes, samples twice and tells the renderer the route state", async () => {
    const f = fresh();
    await f.verifySecureMcpApp();
    free(f);
    await vi.waitFor(() => expect(f.status).toHaveBeenCalledTimes(1));
    expect(f.sample).toHaveBeenCalledTimes(2);
    expect(f.live.window!.webContents.send).toHaveBeenCalledExactlyOnceWith(
      channels.browserRouteState,
      { state: "loaded" },
    );
  });

  it("reports the check timing only in the dev profile", async () => {
    const f = fresh();
    expect(f.live.route!.runReadonlyTask.mock.calls.length).toBe(0);
    await f.verifySecureMcpApp();
    expect(f.live.route!.runReadonlyTask.mock.calls[0]?.[2]).not.toHaveProperty(
      "onConnectorTiming",
    );
    const dev = createConnectorVerify({
      ...f.ports,
      runtimeEnvironment: "dev",
    } as unknown as ConnectorVerifyPorts);
    const g = f;
    g.state.sent = false;
    g.live.route = g.makeRoute();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    g.live.route.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        (
          hooks as { onConnectorTiming?: (e: object) => void }
        ).onConnectorTiming?.({
          phase: "x",
        });
        return { state: "failed_before_submit", code: "X" };
      },
    );
    await dev.verifySecureMcpApp();
    expect(warn).toHaveBeenCalledExactlyOnceWith(
      expect.stringMatching(
        /^FAROL_CONNECTOR_CHECK_TIMING:\{"schema":1,"id":"[0-9a-f-]{36}"[^}]*"phase":"x"\}$/,
      ),
    );
  });
});

describe("owners are read at the moment of use, after every await", () => {
  const fresh = () => {
    const f = build();
    f.settings.setup.connect.outcomeUnknown = false;
    return f;
  };

  it("refuses when Go is replaced while it is observed during the separate check", async () => {
    const f = build();
    const other = {
      observeComputerConnectorVerification: vi.fn(async () => ({
        binding: f.binding,
      })),
    };
    f.live.core!.observeComputerConnectorVerification.mockImplementation(
      async () => {
        f.live.core = other;
        return { binding: f.binding };
      },
    );
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.showMessageBox).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses when Go is replaced while the owner decides", async () => {
    const f = build();
    f.showMessageBox.mockImplementation(async () => {
      f.live.core = {
        observeComputerConnectorVerification: vi.fn(async () => ({
          binding: f.binding,
        })),
      };
      return { response: 1 };
    });
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses when Go reports another binding after the owner decides", async () => {
    const f = build();
    f.live
      .core!.observeComputerConnectorVerification.mockResolvedValueOnce({
        binding: f.binding,
      })
      .mockResolvedValueOnce({
        binding: { ...f.binding, backendGeneration: "changed" },
      });
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses when the window is replaced while the owner decides", async () => {
    const f = build();
    f.showMessageBox.mockImplementation(async () => {
      f.live.window = {
        isDestroyed: vi.fn(() => false),
        webContents: { isDestroyed: vi.fn(() => false), send: vi.fn() },
      };
      return { response: 1 };
    });
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("refuses when settings drift while the owner decides", async () => {
    const f = build();
    f.showMessageBox.mockImplementation(async () => {
      f.connector.generation++;
      return { response: 1 };
    });
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.send).not.toHaveBeenCalled();
  });

  it("reads the settings service afresh after the document check and in dispatch", async () => {
    const f = fresh();
    const later = f.makeConfiguration();
    later.claim.mockImplementation(async () =>
      f.answered(
        { code: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" },
        "refused",
      ),
    );
    clearsMoved(f, later);
    f.ports.prepareConnectorCheckDocument.mockImplementation(
      async (_route, current) => {
        // The service is replaced while the readiness check awaits.
        f.owner.configuration = later;
        expect(current()).toBe(true);
        return { ready: true };
      },
    );
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    });
    expect(f.owner.configuration).toBe(later);
    expect(later.begin).toHaveBeenCalledTimes(1);
    // Dispatch asked the replacement too, which refuses the stale binding.
    expect(later.claim).toHaveBeenCalledTimes(1);
    expect(f.claim).not.toHaveBeenCalled();
    expect(f.send).not.toHaveBeenCalled();
  });

  it("lets the page know once Go is replaced or the desktop closes", async () => {
    for (const leave of [
      (f: Built) => {
        f.live.core = null;
      },
      (f: Built) => {
        f.admission.beginQuit();
      },
    ]) {
      const f = fresh();
      vi.spyOn(console, "warn").mockImplementation(() => {});
      f.ports.prepareConnectorCheckDocument.mockImplementation(
        async (_route, current) => {
          expect(current()).toBe(true);
          leave(f);
          expect(current()).toBe(false);
          return { ready: false, stage: "binding-invalidated" };
        },
      );
      expect(await f.verifySecureMcpApp()).toMatchObject({
        error: "CONNECTOR_APP_VERIFICATION_NOT_READY",
      });
      expect(f.claim).not.toHaveBeenCalled();
      expect(f.send).not.toHaveBeenCalled();
    }
  });

  it("reads the ChatGPT route after Go's answer, not before", async () => {
    const f = fresh();
    const second = f.makeRoute();
    const first = f.live.route!;
    const { begin } = f.owner.configuration!;
    const said = begin.getMockImplementation()!;
    begin.mockImplementation(async (body) => {
      f.live.route = second;
      return said(body);
    });
    await f.verifySecureMcpApp();
    expect(first.runReadonlyTask).not.toHaveBeenCalled();
    expect(second.runReadonlyTask).toHaveBeenCalledTimes(1);
  });

  it("tells the window that is current when the check ends, not the one it began with", async () => {
    const f = fresh();
    const first = f.live.window!;
    const second = {
      isDestroyed: vi.fn(() => false),
      webContents: { isDestroyed: vi.fn(() => false), send: vi.fn() },
    };
    f.live.route!.runReadonlyTask.mockImplementation(async () => {
      f.live.window = second;
      return { state: "failed_before_submit", code: "X" };
    });
    await f.verifySecureMcpApp();
    expect(first.webContents.send).not.toHaveBeenCalled();
    expect(second.webContents.send).toHaveBeenCalledTimes(1);
  });

  it("stays silent toward a window that closed meanwhile", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => {
      f.live.window!.webContents.isDestroyed.mockReturnValue(true);
      return { state: "failed_before_submit", code: "X" };
    });
    await expect(f.verifySecureMcpApp()).resolves.toMatchObject({ ok: false });
    expect(f.live.window!.webContents.send).not.toHaveBeenCalled();
  });

  it("does not let a failed renderer notice change the result", async () => {
    const f = fresh();
    f.live.window!.webContents.send.mockImplementation(() => {
      throw new Error("renderer gone");
    });
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: "failed_before_submit",
      code: "CHATGPT_APP_SELECTION_MISSING",
    }));
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CHATGPT_APP_SELECTION_MISSING",
    });
  });

  it("does not read a receipt for a Go owner that was replaced while it ran", async () => {
    const f = fresh();
    let received: boolean | null = null;
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        f.state.sent = true;
        f.live.core = {
          observeComputerConnectorVerification: vi.fn(async () => ({
            binding: f.binding,
            receipt: {
              challengeSha256,
              workspaceId: fixtureWorkspaceId,
              binding: f.binding,
            },
          })),
        };
        received = (await hooks.readConnectorReceipt?.()) ?? null;
        return { state: "receipt_confirmed" };
      },
    );
    await f.verifySecureMcpApp();
    expect(received).toBe(false);
  });

  it("reads the receipt it was sent for, through the live Go owner", async () => {
    const f = fresh();
    let received: boolean | null = null;
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        expect(await hooks.readConnectorReceipt?.()).toBe(false);
        await hooks.onDispatchIntent?.();
        f.state.sent = true;
        // A receipt is evidence of the Send, whatever the settings say now.
        f.connector.generation++;
        received = (await hooks.readConnectorReceipt?.()) ?? null;
        return { state: "receipt_confirmed" };
      },
    );
    f.state.checked = moved;
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(received).toBe(true);
  });

  it("does not wait on a receipt once Go is replaced after the claim", async () => {
    const f = fresh();
    f.ports.waitForConnectorAppReceipt.mockImplementation(async (read) => {
      f.live.core = {
        observeComputerConnectorVerification: vi.fn(async () => ({
          binding: f.binding,
        })),
      };
      return read();
    });
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(f.check.checkSecureMcpAttachment).not.toHaveBeenCalled();
  });
});
