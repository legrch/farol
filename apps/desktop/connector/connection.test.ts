import { afterEach, expect, it, vi } from "vitest";
import { BridgeError } from "../bridge/errors.ts";
import {
  runExplicitConnectionCheck,
  ConnectionCheckRefusal,
  connectionCheckDigest,
  CONNECTION_CHECK_RECEIPT_WAIT_MS,
  type ConnectionCheckBrowser,
  type ConnectionCheckTiming,
} from "./connection.ts";
import type {
  ComputerCheckPrepareRequest,
  ComputerCheckPrepareResponse,
  ComputerCheckObserveResponse,
  ComputerCheckAdvanceRequest,
  ComputerCheckAdvanceResponse,
} from "../bridge/wire.ts";

// Real Desktop coordinator, scripted Go/browser ports. These tests qualify the
// caller's ordering and single dispatch, not native storage or provider behavior.
const id = "a12abb83-21d5-4535-9bef-ddf9a67ec4ad";
const nonce = "49a0cb44-5c67-4aae-9b56-41db024507d3";
const digest = "a".repeat(64);
const command = {
  kind: "connector.test-connection" as const,
  operationId: id,
  taskId: "",
};
function fixture(mode: "bootstrap" | "status" = "bootstrap") {
  const events: string[] = [];
  let phase: ComputerCheckObserveResponse["phase"] = "claimed";
  let fingerprint: string | null = null;
  let proof = false;
  let sends = 0;
  let lost = false;
  const prepared: ComputerCheckPrepareResponse = {
    operationId: id,
    phase: "prepared",
    mode,
    ...(mode === "status" ? { checkId: nonce } : {}),
    prompt:
      mode === "status"
        ? `computer_connection_status {"checkId":"${nonce}"}`
        : "farol_connector_verify original-challenge",
    promptDigest: "",
    scopeDigest: digest,
    documentDigest: digest,
  };
  const prompt = {
    ...prepared,
    promptDigest: connectionCheckDigest(prepared.prompt),
  };
  const go = {
    lost: () => lost,
    claim: vi.fn(
      async (input: { operationId: string; fingerprint: string }) => {
        events.push("claim");
        if (
          input.operationId !== id ||
          (fingerprint !== null && fingerprint !== input.fingerprint)
        )
          throw new BridgeError("refused", "computer_connection_check_refused");
        const first = fingerprint === null;
        fingerprint = input.fingerprint;
        return { operationId: id, first, phase };
      },
    ),
    prepare: vi.fn(async (input: ComputerCheckPrepareRequest) => {
      events.push("prepare");
      expect(input.operationId).toBe(id);
      expect(input.documentDigest).toBe(digest);
      if (phase !== "claimed")
        throw new BridgeError("refused", "computer_connection_check_refused");
      phase = "prepared";
      return prompt;
    }),
    advance: vi.fn(
      async (
        input: ComputerCheckAdvanceRequest,
      ): Promise<ComputerCheckAdvanceResponse> => {
        events.push(input.stage);
        expect(input.operationId).toBe(id);
        if (input.stage === "dispatch") {
          if (phase !== "prepared")
            throw new BridgeError(
              "unknown",
              "computer_connection_check_unknown",
            );
          phase = "dispatch_intent";
        } else if (input.stage === "sent") phase = "send_acknowledged";
        else if (input.stage === "unknown") phase = "outcome_unknown";
        else if (input.stage === "refuse") phase = "refused_before_send";
        else {
          if (!proof)
            throw new BridgeError(
              "unknown",
              "computer_connection_check_unknown",
            );
          phase = "verified";
        }
        return {
          operationId: id,
          phase,
          sendAuthorized: input.stage === "dispatch",
          ...(phase === "verified" ? { receiptDigest: digest } : {}),
          ...(input.stage === "confirm"
            ? { attachment: "recorded" as const }
            : {}),
        };
      },
    ),
    observe: vi.fn(
      async (_operationId: string): Promise<ComputerCheckObserveResponse> => {
        events.push("observe");
        return {
          operationId: id,
          phase,
          ...(phase === "claimed"
            ? {}
            : { mode, ...(mode === "status" ? { checkId: nonce } : {}) }),
          ...(phase === "verified" ? { receiptDigest: digest } : {}),
          delivery: "not_recorded",
          receiptAvailable: proof,
        };
      },
    ),
  };
  const browser: ConnectionCheckBrowser = {
    selection: {
      mode,
      appName: "Farol Dev",
      model: "temporary-instant",
      tunnelId: "tunnel",
      challengeDigest: digest,
      computerGeneration: "1",
      ...(mode === "bootstrap" ? { challenge: "original-challenge" } : {}),
    },
    prepareDocument: vi.fn(async () => {
      events.push("document");
      return { documentDigest: digest };
    }),
    send: vi.fn(async (_text, observer) => {
      events.push("browser");
      await observer.onDispatchIntent!();
      events.push("send");
      sends++;
      await observer.onSendAcknowledged!();
      proof = true;
      expect(await observer.readConnectorReceipt()).toBe(true);
      return { state: "receipt_confirmed", code: null };
    }),
  };
  const capture = vi.fn(async () => {
    events.push("capture");
    return browser;
  });
  // The ordinary tests end the moment the browser's wait does; the window that
  // keeps reading the receipt has its own tests below.
  const run = (timing: Partial<ConnectionCheckTiming> = { receiptWaitMs: 0 }) =>
    runExplicitConnectionCheck(command, go, capture, timing);
  return {
    go,
    browser,
    capture,
    run,
    events,
    sends: () => sends,
    markSend: () => {
      sends++;
    },
    proof: (value: boolean) => {
      proof = value;
    },
    lose: () => {
      lost = true;
    },
  };
}

it("carries what the check did at each best-effort step into its verified result", async () => {
  const f = fixture("bootstrap");
  const steps = {
    temporary: "not_temporary",
    model: "other_model",
    personalization: "unavailable",
  } as const;
  const wrapped: ConnectionCheckBrowser = {
    ...f.browser,
    send: async (text, observer) => {
      observer.onProfileSteps?.(steps);
      return f.browser.send(text, observer);
    },
  };
  expect(
    await runExplicitConnectionCheck(command, f.go, async () => wrapped),
  ).toEqual({
    state: "verified",
    operationId: id,
    receiptDigest: digest,
    retained: false,
    attachment: "recorded",
    steps,
  });
  expect(f.sends()).toBe(1);
});

it.each(["bootstrap", "status"] as const)(
  "%s uses original identity, durable permit, one Send and original receipt",
  async (mode) => {
    const f = fixture(mode);
    expect(await f.run()).toEqual({
      state: "verified",
      operationId: id,
      receiptDigest: digest,
      retained: false,
      attachment: "recorded",
    });
    expect(f.sends()).toBe(1);
    expect(f.events).toEqual([
      "claim",
      "capture",
      "document",
      "prepare",
      "browser",
      "dispatch",
      "send",
      "sent",
      "observe",
      "observe",
      "confirm",
    ]);
    expect(vi.mocked(f.browser.send).mock.calls[0]![0]).toContain(
      mode === "status" ? nonce : "original-challenge",
    );
    expect(await f.run()).toMatchObject({ state: "verified", retained: true });
    expect(f.capture).toHaveBeenCalledTimes(1);
    expect(f.sends()).toBe(1);
  },
);
// Go refuses before it records an attempt, so nothing is left to refuse or read.
it.each([
  ["CONNECTION_CHECK_HOST_NOT_READY", "CONNECTION_CHECK_HOST_NOT_READY"],
  ["CONNECTION_CHECK_SETUP_UNRESOLVED", "CONNECTION_CHECK_SETUP_UNRESOLVED"],
  [
    "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
    "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
  ],
  [
    "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
    "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
  ],
  ["CONNECTOR_APP_TARGET_REQUIRED", "CONNECTOR_APP_TARGET_REQUIRED"],
  ["CONNECTION_CHECK_OWNER_CHANGED", "CONNECTION_CHECK_OWNER_CHANGED"],
  ["CONNECTION_CHECK_ALREADY_ATTEMPTED", "CONNECTION_CHECK_ALREADY_ATTEMPTED"],
  ["CHATGPT_TASK_IN_PROGRESS", "CONNECTION_CHECK_BLOCKED"],
  ["computer_connection_check_refused", "CONNECTION_CHECK_BLOCKED"],
])("a claim refused with %s ends as %s", async (cause, code) => {
  const f = fixture();
  f.go.claim.mockRejectedValueOnce(new BridgeError("refused", cause));
  expect(await f.run()).toEqual({ state: "refused", operationId: id, code });
  expect(f.events).toEqual([]);
  expect(f.sends()).toBe(0);
  // The same click may begin later, and is then sent once.
  expect(await f.run()).toMatchObject({ state: "verified", retained: false });
  expect(f.sends()).toBe(1);
});
it.each(["unknown", "unavailable"] as const)(
  "an %s claim is no refusal, whatever cause it names",
  async (state) => {
    const f = fixture();
    f.go.claim.mockRejectedValueOnce(
      new BridgeError(state, "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"),
    );
    expect((await f.run()).state).toBe("unknown");
    expect(f.events).toEqual([]);
  },
);
it("a claim this process refuses names its own cause", async () => {
  const f = fixture();
  f.go.claim.mockRejectedValueOnce(
    new ConnectionCheckRefusal("CONNECTION_CHECK_PREREQUISITES_REQUIRED"),
  );
  expect(await f.run()).toMatchObject({
    state: "refused",
    code: "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
  });
  expect(f.events).toEqual([]);
});
it("same UUID with changed caller input cannot select a new route", async () => {
  const f = fixture();
  await f.run();
  const changed = await runExplicitConnectionCheck(
    { ...command, taskId: "other-route" },
    f.go,
    f.capture,
  );
  expect(changed.state).toBe("refused");
  expect(f.capture).toHaveBeenCalledTimes(1);
  expect(f.sends()).toBe(1);
});
it.each(["claim", "prepare", "dispatch", "sent", "confirm"] as const)(
  "lost %s RPC reply is never retried",
  async (stage) => {
    const f = fixture("status");
    if (stage === "claim")
      f.go.claim.mockRejectedValueOnce(new BridgeError("unknown", "lost"));
    else if (stage === "prepare")
      f.go.prepare.mockRejectedValueOnce(new BridgeError("unknown", "lost"));
    else {
      const original = f.go.advance.getMockImplementation()!;
      f.go.advance.mockImplementation(async (input) => {
        const result = await original(input);
        if (input.stage === stage) throw new BridgeError("unknown", "lost");
        return result;
      });
    }
    expect((await f.run()).state).toBe("unknown");
    expect(f.sends()).toBe(stage === "sent" || stage === "confirm" ? 1 : 0);
    if (stage !== "claim" && stage !== "prepare")
      expect(
        f.go.advance.mock.calls.filter(([input]) => input.stage === stage),
      ).toHaveLength(1);
    // A lost acknowledgement after an authorized dispatch still waits out the
    // window, so with no receipt it ends with the one unknown publication.
    expect(
      f.go.advance.mock.calls.filter(([input]) => input.stage === "unknown"),
    ).toHaveLength(stage === "sent" ? 1 : 0);
  },
);
it("a lost browser Send ACK can be confirmed only by the exact original Go receipt", async () => {
  const f = fixture("status");
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    f.proof(true);
    return { state: "outcome_unknown", code: "CHATGPT_SUBMIT_UNAVAILABLE" };
  });
  expect((await f.run()).state).toBe("verified");
  expect(f.sends()).toBe(1);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "confirm",
  ]);
});
it.each(["missing-id", "wrong-id", "no-proof"])(
  "status %s cannot settle the original and never resends",
  async (kind) => {
    const f = fixture("status");
    vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
      await observer.onDispatchIntent!();
      f.markSend();
      return { state: "outcome_unknown", code: null };
    });
    const original = f.go.observe.getMockImplementation()!;
    f.go.observe.mockImplementation(async (operationId) => {
      const value = await original(operationId);
      const { checkId: _priorCheckId, ...withoutId } = value;
      return {
        ...withoutId,
        receiptAvailable: kind !== "no-proof",
        ...(kind === "missing-id"
          ? {}
          : { checkId: kind === "wrong-id" ? id : nonce }),
      };
    });
    expect((await f.run()).state).toBe("unknown");
    expect(f.sends()).toBe(1);
    expect(f.go.advance.mock.calls.some(([x]) => x.stage === "confirm")).toBe(
      false,
    );
  },
);
it.each(["draft", "attachments", "active-generation", "unrecognized-layout"])(
  "%s refuses before navigation/Send and retains the original claim",
  async () => {
    const f = fixture();
    vi.mocked(f.browser.prepareDocument).mockRejectedValueOnce(
      new ConnectionCheckRefusal("CONNECTION_CHECK_PREREQUISITES_REQUIRED"),
    );
    expect((await f.run()).state).toBe("refused");
    expect(f.sends()).toBe(0);
    expect(f.go.prepare).not.toHaveBeenCalled();
    expect(f.browser.send).not.toHaveBeenCalled();
    expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual(["refuse"]);
  },
);
// Ping is Farol's own best-effort check: no document, owner or page identity
// is bound to its Send, so nothing about the page can stop it, and the callbacks
// that used to fence it no longer exist.
it("offers no preparation or Send fence to the browser", async () => {
  const f = fixture();
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    expect(observer).not.toHaveProperty("beforePrepare");
    expect(observer).not.toHaveProperty("beforeSend");
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return { state: "completed", code: null };
  });
  await f.run();
  expect(f.sends()).toBe(1);
});
it.each([
  "CHATGPT_COMPOSER_UNAVAILABLE",
  "CHATGPT_UI_UNRECOGNIZED",
  "CHATGPT_COMPOSER_DRAFT_PRESENT",
] as const)(
  "reports a send that could not happen with its own reason (%s)",
  async (code) => {
    const f = fixture();
    vi.mocked(f.browser.send).mockResolvedValue({
      state: "failed_before_submit",
      code,
    });
    expect(await f.run()).toEqual({ state: "refused", operationId: id, code });
    expect(f.sends()).toBe(0);
  },
);
it("reports a draft found before navigation and sends nothing", async () => {
  const f = fixture();
  vi.mocked(f.browser.prepareDocument).mockRejectedValueOnce(
    new ConnectionCheckRefusal("CHATGPT_COMPOSER_DRAFT_PRESENT"),
  );
  expect(await f.run()).toEqual({
    state: "refused",
    operationId: id,
    code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
  });
  expect(f.sends()).toBe(0);
  expect(f.browser.send).not.toHaveBeenCalled();
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual(["refuse"]);
});
it("repeated browser dispatch callbacks do not obtain a second Go permit", async () => {
  const f = fixture();
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onDispatchIntent!();
    f.markSend();
    return { state: "completed", code: null };
  });
  expect((await f.run()).state).toBe("unknown");
  expect(f.sends()).toBe(1);
  // The Send rejected after a permit: the window closes with one unknown, and
  // no second permit was ever taken.
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "unknown",
  ]);
});
it("an unconfirmed original is observation-only after caller remount/recreation", async () => {
  const f = fixture();
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    return { state: "outcome_unknown", code: null };
  });
  expect((await f.run()).state).toBe("unknown");
  const afterRestart = vi.fn(async () => {
    throw Error("must not resolve new runtime");
  });
  expect(
    (await runExplicitConnectionCheck(command, f.go, afterRestart)).state,
  ).toBe("unknown");
  expect(afterRestart).not.toHaveBeenCalled();
  expect(f.sends()).toBe(1);
});

// Ping keeps reading the connector receipt after the browser's own wait ends:
// the model calls the connector some seconds after the prompt went out, and a
// check that gave up when the page-side wait did reported "could not confirm"
// for a connection that was working (0.5.32, 4.6 s after the send).
afterEach(() => {
  vi.useRealTimers();
});
it.each(["bootstrap", "status"] as const)(
  "%s: a receipt that arrives after the browser's wait ended still verifies",
  async (mode) => {
    vi.useFakeTimers();
    const f = fixture(mode);
    vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
      await observer.onDispatchIntent!();
      f.markSend();
      await observer.onSendAcknowledged!();
      // The route gave up with no receipt yet, as the 0.5.32 Ping did.
      return { state: "outcome_unknown", code: "CHATGPT_TASK_PAGE_LOST" };
    });
    let settled: unknown;
    const pending = f.run({}).then((value) => (settled = value));
    await vi.advanceTimersByTimeAsync(4_000);
    expect(settled).toBeUndefined();
    f.proof(true);
    await vi.advanceTimersByTimeAsync(1_000);
    await pending;
    expect(settled).toEqual({
      state: "verified",
      operationId: id,
      receiptDigest: digest,
      retained: false,
      attachment: "recorded",
    });
    expect(f.sends()).toBe(1);
    expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
      "dispatch",
      "sent",
      "confirm",
    ]);
  },
);
it("ends not confirmed, with one unknown publication, once the window closes without a receipt", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return { state: "outcome_unknown", code: "CHATGPT_TASK_PAGE_LOST" };
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(CONNECTION_CHECK_RECEIPT_WAIT_MS - 1_000);
  expect(settled).toBeUndefined();
  await vi.advanceTimersByTimeAsync(2_000);
  await pending;
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  expect(f.sends()).toBe(1);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "unknown",
  ]);
});

// A failed read of the receipt is "not yet", never the end of the wait: only the
// final state decides.
it("keeps polling when a receipt read is rejected, and verifies on the next one", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return { state: "outcome_unknown", code: "CHATGPT_TASK_PAGE_LOST" };
  });
  f.proof(true);
  f.go.observe.mockRejectedValueOnce(new BridgeError("unknown", "lost"));
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(100);
  expect(settled).toBeUndefined();
  await vi.advanceTimersByTimeAsync(1_000);
  await pending;
  expect(settled).toMatchObject({ state: "verified", retained: false });
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "confirm",
  ]);
});
it("ends not confirmed at once, and asks nothing more, where its engine was lost", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    throw new BridgeError("unknown", "lost");
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(2_000);
  expect(settled).toBeUndefined();
  f.lose();
  const reads = f.go.observe.mock.calls.length;
  await vi.advanceTimersByTimeAsync(1_000);
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  await pending;
  expect(f.go.observe).toHaveBeenCalledTimes(reads);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
  ]);
  expect(f.sends()).toBe(1);
});
it.each(["confirm", "unknown"] as const)(
  "ends the Send too where its engine was lost in %s",
  async (stage) => {
    vi.useFakeTimers();
    const f = fixture("status");
    f.proof(stage === "confirm");
    const advance = f.go.advance.getMockImplementation()!;
    f.go.advance.mockImplementation(async (input) => {
      if (input.stage !== stage) return advance(input);
      f.lose();
      throw new BridgeError("unknown", "lost");
    });
    const ended = vi.fn();
    vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
      await observer.onDispatchIntent!();
      f.markSend();
      await observer.onSendAcknowledged!();
      try {
        // The page asks later than the check itself, and until it has an answer.
        do await new Promise((resolve) => setTimeout(resolve, 1_000));
        while (!(await observer.readConnectorReceipt()));
      } finally {
        ended();
      }
      return { state: "receipt_confirmed", code: null };
    });
    const pending = f.run({ receiptWaitMs: 600 });
    await vi.advanceTimersByTimeAsync(3_000);
    expect(await pending).toMatchObject({ state: "unknown" });
    expect(ended).toHaveBeenCalledOnce();
    expect(f.sends()).toBe(1);
  },
);
it("verifies as soon as the receipt exists while the Send is still pending, and never cancels or repeats it", async () => {
  vi.useFakeTimers();
  const f = fixture("bootstrap");
  let finishSend!: () => void;
  let sendSettled = false;
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    // ChatGPT is still "Thinking" when it calls the connector.
    await new Promise<void>((resolve) => (finishSend = resolve));
    sendSettled = true;
    return { state: "completed", code: null };
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(20_000);
  expect(settled).toBeUndefined();
  f.proof(true);
  await vi.advanceTimersByTimeAsync(1_000);
  await pending;
  // Published before the Send settled.
  expect(settled).toMatchObject({ state: "verified", retained: false });
  expect(sendSettled).toBe(false);
  finishSend();
  await vi.advanceTimersByTimeAsync(10);
  expect(sendSettled).toBe(true);
  expect(f.sends()).toBe(1);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "confirm",
  ]);
});
it("publishes one unknown 90 s after the dispatch with the Send still pending, then ignores a late receipt", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  let sendSettled = false;
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    await new Promise<void>(() => {});
    sendSettled = true;
    return { state: "completed", code: null };
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(CONNECTION_CHECK_RECEIPT_WAIT_MS - 1_000);
  expect(settled).toBeUndefined();
  await vi.advanceTimersByTimeAsync(2_000);
  await pending;
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  expect(sendSettled).toBe(false);
  // The window bounds the waiting; a receipt after the one terminal
  // publication publishes nothing further.
  f.proof(true);
  await vi.advanceTimersByTimeAsync(10_000);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "unknown",
  ]);
  expect(f.sends()).toBe(1);
});

// A Send that rejects after an authorized dispatch has settled; it does not end
// the wait for the connector receipt.
it("keeps reading the receipt after the Send rejected, and verifies when it appears", async () => {
  vi.useFakeTimers();
  const f = fixture("bootstrap");
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    await new Promise((resolve) => setTimeout(resolve, 1_000));
    throw new Error("PAGE_GONE");
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(3_000);
  expect(settled).toBeUndefined();
  f.proof(true);
  await vi.advanceTimersByTimeAsync(2_000);
  await pending;
  expect(settled).toMatchObject({ state: "verified", retained: false });
  expect(f.sends()).toBe(1);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "confirm",
  ]);
});
it("publishes one unknown 90 s after the dispatch when the Send rejected and no receipt came", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    throw new Error("PAGE_GONE");
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(CONNECTION_CHECK_RECEIPT_WAIT_MS - 1_000);
  expect(settled).toBeUndefined();
  await vi.advanceTimersByTimeAsync(2_000);
  await pending;
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "unknown",
  ]);
});

// A lost Send acknowledgement is not the end of the wait either.
function lostAcknowledgementFixture() {
  const f = fixture("status");
  const original = f.go.advance.getMockImplementation()!;
  f.go.advance.mockImplementation(async (input) => {
    const result = await original(input);
    if (input.stage === "sent") throw new BridgeError("unknown", "lost");
    return result;
  });
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return { state: "completed", code: null };
  });
  return f;
}
it("keeps reading the receipt after a lost Send acknowledgement, never re-advancing it, and verifies at 5 s", async () => {
  vi.useFakeTimers();
  const f = lostAcknowledgementFixture();
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(4_000);
  expect(settled).toBeUndefined();
  f.proof(true);
  await vi.advanceTimersByTimeAsync(2_000);
  await pending;
  expect(settled).toMatchObject({ state: "verified", retained: false });
  expect(f.sends()).toBe(1);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "confirm",
  ]);
});
it("publishes one unknown 90 s after the dispatch when the Send acknowledgement was lost and no receipt came", async () => {
  vi.useFakeTimers();
  const f = lostAcknowledgementFixture();
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(CONNECTION_CHECK_RECEIPT_WAIT_MS - 1_000);
  expect(settled).toBeUndefined();
  await vi.advanceTimersByTimeAsync(2_000);
  await pending;
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  expect(f.sends()).toBe(1);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
    "unknown",
  ]);
});

it("ends at once, with no further publication, on Go's classified send_unrecorded answer to the acknowledgement", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  const original = f.go.advance.getMockImplementation()!;
  f.go.advance.mockImplementation(async (input) => {
    const result = await original(input);
    if (input.stage === "sent")
      throw new BridgeError(
        "unknown",
        "computer_connection_check_send_unrecorded",
      );
    return result;
  });
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return { state: "completed", code: null };
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(10);
  await pending;
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  // A receipt after that, or the window closing, publishes nothing further.
  f.proof(true);
  await vi.advanceTimersByTimeAsync(CONNECTION_CHECK_RECEIPT_WAIT_MS);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
  ]);
  expect(f.sends()).toBe(1);
});

it("lets a classified send_unrecorded win over a receipt read that was already in flight", async () => {
  vi.useFakeTimers();
  const f = fixture("status");
  const originalObserve = f.go.observe.getMockImplementation()!;
  let releaseAnswer!: () => void;
  const answer = new Promise<void>((resolve) => (releaseAnswer = resolve));
  let releaseRead!: () => void;
  const read = new Promise<void>((resolve) => (releaseRead = resolve));
  f.go.advance.mockImplementation(async (input) => {
    if (input.stage === "dispatch")
      return {
        operationId: id,
        phase: "dispatch_intent" as const,
        sendAuthorized: true,
      };
    // The "sent" answer is held until a receipt read is already in flight.
    await answer;
    throw new BridgeError(
      "unknown",
      "computer_connection_check_send_unrecorded",
    );
  });
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return { state: "completed", code: null };
  });
  let phaseObserved = false;
  f.go.observe.mockImplementation(async (operationId) => {
    // Phase is dispatch_intent here; the receipt exists but the read is held.
    f.proof(true);
    const value = await originalObserve(operationId);
    phaseObserved = true;
    await read;
    return { ...value, phase: "dispatch_intent" as const };
  });
  let settled: unknown;
  const pending = f.run({}).then((value) => (settled = value));
  await vi.advanceTimersByTimeAsync(700);
  expect(phaseObserved).toBe(true);
  // Go answers the acknowledgement with the classified failure, then the held
  // read resolves with a receipt.
  releaseAnswer();
  await vi.advanceTimersByTimeAsync(10);
  releaseRead();
  await vi.advanceTimersByTimeAsync(10);
  await pending;
  expect(settled).toEqual({
    state: "unknown",
    operationId: id,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual([
    "dispatch",
    "sent",
  ]);
});

// What the owner's page says before any Send keeps its own reason, so the
// check ends with the one thing to do about it.
it.each([
  ["not_authenticated", "CHATGPT_SIGN_IN_REQUIRED", "CHATGPT_SIGN_IN_REQUIRED"],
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
] as const)("a %s page (%s) refuses as %s", async (state, code, said) => {
  const f = fixture();
  vi.mocked(f.browser.send).mockResolvedValue({ state, code });
  expect(await f.run()).toEqual({
    state: "refused",
    operationId: id,
    code: said,
  });
  expect(f.sends()).toBe(0);
  expect(f.go.advance.mock.calls.map(([x]) => x.stage)).toEqual(["refuse"]);
});
