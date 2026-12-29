import { afterEach, describe, expect, it, vi, type Mock } from "vitest";
import { confirmSeparateAppVerificationAttempt } from "./attempt";
import { connectorVerificationProof } from "./proof";
import { appVerificationBegun } from "../../../tests/support/app-verification";
import type { ComputerCustodyBegin } from "../bridge/wire";
import { channels } from "../ipc/channels";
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
    reportCode: undefined as string | undefined,
    routeResult: { state: "receipt_confirmed" } as {
      state: string;
      code?: string;
    },
    confirm: 1,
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
  const confirmed = () => ({
    result: { ok: true, snapshot: snapshot() },
    answer: { status: "done", evidence },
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
      clear: vi.fn(async (body: object) => {
        events.push("report");
        const { page, claim } = body as {
          page: { state: string; code?: string };
          claim: string;
        };
        if (page.state === "preflight") {
          const facts = page as { stage?: string; signedOut?: boolean };
          return answered(
            {
              code:
                facts.stage === "binding-invalidated"
                  ? "CONNECTOR_APP_VERIFICATION_NOT_READY"
                  : facts.signedOut
                    ? "CHATGPT_SIGN_IN_REQUIRED"
                    : "CHATGPT_ROUTE_UNAVAILABLE",
            },
            "refused",
          );
        }
        if (
          claim === "unknown" ||
          (claim !== "done" && page.state === "outcome_unknown")
        )
          return answered(
            { code: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" },
            "unknown",
          );
        if (
          page.state === "failed_before_submit" ||
          page.state === "not_authenticated"
        )
          return answered(
            {
              code:
                state.reportCode ??
                page.code ??
                "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
            },
            "refused",
          );
        if (claim !== "done")
          return answered(
            { code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE" },
            "refused",
          );
        return answered();
      }),
    };
    return {
      snapshot: vi.fn(snapshot),
      ...commands,
      // Go waits for the proof and records it.
      confirm: vi.fn(async (_body: object): Promise<unknown> => {
        events.push("confirm");
        return confirmed();
      }),
      custody: vi.fn(async (call: keyof typeof commands, body: object) => {
        const reply = await commands[call](body);
        return call === "clear"
          ? { ...reply, answer: { ...reply.answer, withdrawn: false } }
          : reply;
      }),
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
          beforeSend?: () => boolean;
          onSendDispatched?: () => void;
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
    confirm: owner.configuration!.confirm,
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
// What Go recorded, as it says it and as the window is told of it.
const evidence = {
  runtimeGeneration,
  computerGeneration: "1",
  workspaceId: fixtureWorkspaceId,
  challengeSha256,
  receiptSha256: "d".repeat(64),
};
const recorded = {
  ok: true,
  evidence: {
    ...evidence,
    kind: "connector.attachment",
    computerGeneration: 1,
  },
};
// Go's answer that a check which was sent is not confirmed.
const lost = (f: Built, error: string) => ({
  result: { ok: false, error, snapshot: f.snapshot() },
  answer: { status: "unknown", code: error },
});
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

  it("claims, sends once and has Go confirm it after owner consent", async () => {
    const f = build();
    expect(await f.verifySecureMcpApp(f.expected)).toMatchObject(recorded);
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
      "report",
      "confirm",
    ]);
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.confirm).toHaveBeenCalledExactlyOnceWith({
      scope: expect.objectContaining({
        challengeSha256,
        workspaceId: fixtureWorkspaceId,
        appName: "Farol Dev",
        buildId: fixtureBuildId,
      }),
    });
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
      expect.objectContaining({ claim: "done" }),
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
    const { workspaceId: _none, ...overNone } = evidence;
    f.confirm.mockImplementation(async () => ({
      result: { ok: true, snapshot: f.snapshot() },
      answer: { status: "done", evidence: overNone },
    }));
    expect(await f.verifySecureMcpApp()).toMatchObject({
      ok: true,
      evidence: { workspaceId: null, challengeSha256 },
    });
    for (const asked of [f.claim, f.confirm])
      expect(asked).toHaveBeenCalledExactlyOnceWith({
        ...(asked === f.claim ? { attempt: expect.any(String) } : {}),
        scope: expect.not.objectContaining({ workspaceId: expect.anything() }),
      });
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it("claims the checked binding once, before the message", async () => {
    const f = fresh();
    await f.verifySecureMcpApp();
    expect(f.claim).toHaveBeenCalledExactlyOnceWith({
      attempt: expect.any(String),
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

  it.each([["refused"], ["unknown"]] as const)(
    "sends nothing over a claim answered %s",
    async (status) => {
      const f = fresh();
      f.claim.mockImplementation(async () => f.answered({}, status));
      expect(await f.verifySecureMcpApp()).toMatchObject({ ok: false });
      expect(f.send).not.toHaveBeenCalled();
      // The claim reply is forwarded without inferring who owns the mark.
      expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ claim: status }),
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
      expect.objectContaining({ claim: "refused" }),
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

  it.each([false, true])(
    "reports the actual hand-off after permission (dispatched %s)",
    async (dispatched) => {
      const f = fresh();
      f.live.route!.runReadonlyTask.mockImplementation(
        async (_prompt, _files, hooks) => {
          await hooks.onDispatchIntent?.();
          expect(hooks.beforeSend?.()).toBe(true);
          if (dispatched) {
            hooks.onSendDispatched?.();
            throw new Error("lost acknowledgement");
          }
          return {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
          };
        },
      );
      await f.verifySecureMcpApp();
      expect(f.owner.configuration!.clear).toHaveBeenCalledWith(
        expect.objectContaining({
          claim: "done",
          page: expect.objectContaining({ dispatched, acknowledged: false }),
        }),
      );
    },
  );

  it.each(["none", "done", "unknown"] as const)(
    "classifies a lost report with claim %s",
    async (claim) => {
      const f = fresh();
      f.connector.appVerificationPending = false;
      if (claim === "unknown")
        f.claim.mockRejectedValueOnce(new Error("lost claim"));
      f.live.route!.runReadonlyTask.mockImplementation(
        async (_prompt, _files, hooks) => {
          if (claim !== "none") await hooks.onDispatchIntent?.();
          return { state: "failed_before_submit", code: "X" };
        },
      );
      f.owner.configuration!.clear.mockRejectedValueOnce(
        new Error("lost report"),
      );
      expect(await f.verifySecureMcpApp()).toEqual(
        claim === "none"
          ? {
              ok: false,
              error: "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
            }
          : unknown,
      );
      expect(f.send).not.toHaveBeenCalled();
    },
  );

  it("claims only once however many times dispatch is announced", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        await hooks.onDispatchIntent?.();
        expect(hooks.beforeSend?.()).toBe(true);
        expect(hooks.beforeSend?.()).toBe(false);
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
    f.state.reportCode = said;
    f.state.routeResult = { state, code };
    expect(await f.verifySecureMcpApp()).toMatchObject({ error: said });
    expect(f.send).not.toHaveBeenCalled();
  });

  it.each(["failed_before_submit", "not_authenticated"])(
    "names any other %s refusal as before-submit and withdraws the mark",
    async (kind) => {
      const f = fresh();
      f.state.reportCode = "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED";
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
      claim: "done",
      attempt: expect.any(String),
      page: expect.objectContaining({ state: "failed_before_submit" }),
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
      f.answered({ code: unknown.error }, "unknown"),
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
      claim: "none",
      attempt: expect.any(String),
      page: expect.objectContaining({ state: "failed_before_submit" }),
    });
  });

  it("refuses a pre-claim report answered by a replaced engine", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: "failed_before_submit",
    }));
    f.owner.configuration!.clear.mockImplementation(async () => {
      f.live.core = { ...f.live.core! };
      return f.answered({ code: unknown.error }, "unknown");
    });
    expect(await f.verifySecureMcpApp()).toEqual({
      ok: false,
      error: "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
    });
  });

  it("recognizes a lost bridge reply without the withdrawal answer before claim", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: "failed_before_submit",
    }));
    const service = f.owner.configuration!;
    const custody = service.custody.getMockImplementation()!;
    service.custody.mockImplementation(async (call, body) =>
      call === "clear"
        ? f.answered({ code: unknown.error }, "unknown")
        : custody(call, body),
    );
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
    });
  });

  it("keeps an explicit settings uncertainty unknown even before claim", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(async () => ({
      state: "failed_before_submit",
      code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
    }));
    f.owner.configuration!.clear.mockImplementation(async () =>
      f.answered({ code: unknown.error }, "unknown"),
    );
    expect(await f.verifySecureMcpApp()).toMatchObject({
      error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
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

  it("sends one message and has Go confirm it once, with both routes free", async () => {
    const f = fresh();
    f.confirm.mockImplementation(async () => {
      free(f);
      return {
        result: { ok: true, snapshot: f.snapshot() },
        answer: { status: "done", evidence },
      };
    });
    expect(await f.verifySecureMcpApp()).toMatchObject(recorded);
    expect(f.send).toHaveBeenCalledTimes(1);
    expect(f.live.route!.runReadonlyTask).toHaveBeenCalledTimes(1);
    // Go is asked over the very scope whose Send it granted.
    expect(f.confirm).toHaveBeenCalledExactlyOnceWith({
      scope: (f.claim.mock.calls[0]![0] as { scope: object }).scope,
    });
    // Nothing is asked beside it: Go looks at the settings itself.
    expect(f.owner.configuration!.clear).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        claim: "done",
        page: expect.objectContaining({ state: "receipt_confirmed" }),
      }),
    );
  });

  it("confirms the binding the message was sent for when the settings move after the claim", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        f.send();
        f.connector.generation++;
        return { state: "receipt_confirmed" };
      },
    );
    f.confirm.mockImplementation(async () => lost(f, unknown.error));
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(f.confirm).toHaveBeenCalledExactlyOnceWith({
      scope: expect.objectContaining({
        connectorGeneration: "1",
        challengeSha256,
      }),
    });
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it.each<readonly [string, string, (f: Built) => Promise<unknown>]>([
    ["no proof came", unknown.error, async (f) => lost(f, unknown.error)],
    [
      "the write may have landed",
      "SETTINGS_WRITE_FAILED",
      async (f) => lost(f, "SETTINGS_WRITE_FAILED"),
    ],
    [
      "done names no evidence",
      unknown.error,
      async (f) => ({
        result: { ok: true, snapshot: f.snapshot() },
        answer: { status: "done" },
      }),
    ],
    [
      "the answer is lost",
      unknown.error,
      async () => {
        throw new Error("lost");
      },
    ],
  ])(
    "never sends or asks again where %s, and says %s",
    async (_name, error, answer) => {
      const f = fresh();
      f.confirm.mockImplementation(() => answer(f));
      expect(await f.verifySecureMcpApp()).toEqual({ ok: false, error });
      expect(f.confirm).toHaveBeenCalledTimes(1);
      expect(f.send).toHaveBeenCalledTimes(1);
      free(f);
    },
  );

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
        error: "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
      });
      free(f);
    } finally {
      vi.useRealTimers();
    }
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
        error: f.live.core
          ? "CONNECTOR_APP_VERIFICATION_NOT_READY"
          : "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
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
    f.confirm.mockImplementation(async () => lost(f, unknown.error));
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(received).toBe(true);
  });

  it("asks no other Go for the proof once Go is replaced after the claim", async () => {
    const f = fresh();
    f.live.route!.runReadonlyTask.mockImplementation(
      async (_prompt, _files, hooks) => {
        await hooks.onDispatchIntent?.();
        f.send();
        f.live.core = {
          observeComputerConnectorVerification: vi.fn(async () => ({
            binding: f.binding,
          })),
        };
        return { state: "receipt_confirmed" };
      },
    );
    expect(await f.verifySecureMcpApp()).toEqual(unknown);
    expect(f.confirm).not.toHaveBeenCalled();
    expect(f.send).toHaveBeenCalledTimes(1);
  });
});
