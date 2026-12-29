import { afterEach, expect, it, vi } from "vitest";
import { BridgeError } from "../bridge/errors.ts";
import {
  runExplicitConnectionCheck,
  ConnectionCheckRefusal,
  connectionCheckDigest,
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
  // The engine of the check: what it holds of the connector's receipt, and
  // whether it gave the receipt up.
  let proof = false;
  let gaveUp = false;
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
        else phase = "refused_before_send";
        return {
          operationId: id,
          phase,
          ...(input.stage === "report"
            ? {
                outcome: "refused" as const,
                code:
                  input.page?.code === "CHATGPT_PAGE_UNREACHABLE"
                    ? ("CHATGPT_ROUTE_UNAVAILABLE" as const)
                    : (input.page?.code ??
                      ("CONNECTION_CHECK_PREREQUISITES_REQUIRED" as const)),
              }
            : {}),
          sendAuthorized: input.stage === "dispatch",
        };
      },
    ),
    observe: vi.fn(
      async (_operationId: string): Promise<ComputerCheckObserveResponse> => {
        events.push("observe");
        const sent =
          phase === "dispatch_intent" || phase === "send_acknowledged";
        if (sent && proof) phase = "verified";
        else if (sent && gaveUp) phase = "outcome_unknown";
        return {
          operationId: id,
          phase,
          ...(phase === "claimed"
            ? {}
            : { mode, ...(mode === "status" ? { checkId: nonce } : {}) }),
          ...(phase === "verified"
            ? { receiptDigest: digest, attachment: "recorded" }
            : {}),
          delivery: "not_recorded",
          outcome:
            phase === "verified"
              ? "verified"
              : phase === "refused_before_send"
                ? "refused"
                : phase === "dispatch_intent" || phase === "send_acknowledged"
                  ? "observe"
                  : "unknown",
          ...(phase === "refused_before_send"
            ? { code: "CONNECTION_CHECK_BLOCKED" as const }
            : {}),
          settling:
            phase === "dispatch_intent" || phase === "send_acknowledged",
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
  const run = (timing: Partial<ConnectionCheckTiming> = {}) =>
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
    giveUp: () => {
      gaveUp = true;
    },
    stages: () => go.advance.mock.calls.map(([x]) => x.stage),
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
it.each(["claim", "prepare", "dispatch", "sent"] as const)(
  "lost %s RPC reply is never retried",
  async (stage) => {
    const f = fixture("status");
    f.giveUp();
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
    expect(f.sends()).toBe(stage === "sent" ? 1 : 0);
    expect(f.stages()).toEqual(
      stage === "sent"
        ? ["dispatch", "sent"]
        : stage === "dispatch"
          ? ["dispatch"]
          : [],
    );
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
  expect(f.stages()).toEqual(["dispatch"]);
});
it.each(["missing-id", "wrong-id"])(
  "a verified read with %s is no read of this check, and never resends",
  async (kind) => {
    vi.useFakeTimers();
    const f = fixture("status");
    f.proof(true);
    vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
      await observer.onDispatchIntent!();
      f.markSend();
      return { state: "outcome_unknown", code: null };
    });
    const original = f.go.observe.getMockImplementation()!;
    f.go.observe.mockImplementation(async (operationId) => {
      const { checkId: _priorCheckId, ...withoutId } =
        await original(operationId);
      return {
        ...withoutId,
        ...(kind === "missing-id" ? {} : { checkId: id }),
      };
    });
    const pending = f.run();
    await vi.advanceTimersByTimeAsync(121_000);
    expect((await pending).state).toBe("unknown");
    expect(f.sends()).toBe(1);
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
    expect(f.stages()).toEqual(["report"]);
  },
);
// Ping is Farol's own best-effort check: no document, owner or page identity
// is bound to its Send, so nothing about the page can stop it, and the callbacks
// that used to fence it no longer exist.
it("offers no preparation or Send fence to the browser", async () => {
  const f = fixture();
  f.giveUp();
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
  expect(f.stages()).toEqual(["report"]);
});
it("repeated browser dispatch callbacks do not obtain a second Go permit", async () => {
  const f = fixture();
  f.giveUp();
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onDispatchIntent!();
    f.markSend();
    return { state: "completed", code: null };
  });
  expect((await f.run()).state).toBe("unknown");
  expect(f.sends()).toBe(1);
  // No second permit was ever taken.
  expect(f.stages()).toEqual(["dispatch"]);
});
it("an unconfirmed original is observation-only after caller remount/recreation", async () => {
  const f = fixture();
  f.giveUp();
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

it("answers a replay as verified only once the engine stopped settling", async () => {
  const f = fixture();
  await f.run();
  const original = f.go.observe.getMockImplementation()!;
  f.go.observe.mockImplementationOnce(async (operationId) => ({
    ...(await original(operationId)),
    settling: true,
    outcome: "unknown",
  }));
  expect((await f.run()).state).toBe("unknown");
  expect(await f.run()).toMatchObject({ state: "verified", retained: true });
});

// The model calls the connector some seconds after the prompt went out, so the
// engine is read after the browser's own wait ends (0.5.32, 4.6 s after the
// send). The engine alone says how the check ended.
afterEach(() => {
  vi.useRealTimers();
});
const notConfirmed = {
  state: "unknown",
  operationId: id,
  code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
};
/** A Send that was acknowledged and then ends as `end` says. */
function sending(
  end: () => Promise<
    Readonly<{ state: string; code: string | null }>
  > = async () => ({
    state: "outcome_unknown",
    code: "CHATGPT_TASK_PAGE_LOST",
  }),
  mode: "bootstrap" | "status" = "status",
) {
  vi.useFakeTimers();
  const f = fixture(mode);
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    await observer.onSendAcknowledged!();
    return end();
  });
  let settled: unknown;
  return {
    ...f,
    settled: () => settled,
    start: () => void f.run().then((value) => (settled = value)),
  };
}
it.each(["bootstrap", "status"] as const)(
  "%s: a receipt that arrives after the browser's wait ended still verifies",
  async (mode) => {
    const f = sending(undefined, mode);
    f.start();
    await vi.advanceTimersByTimeAsync(4_000);
    expect(f.settled()).toBeUndefined();
    f.proof(true);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(f.settled()).toEqual({
      state: "verified",
      operationId: id,
      receiptDigest: digest,
      retained: false,
      attachment: "recorded",
    });
    expect(f.sends()).toBe(1);
    expect(f.stages()).toEqual(["dispatch", "sent"]);
  },
);
it("ends not confirmed once the engine settles the check as unknown, and publishes nothing", async () => {
  const f = sending();
  f.start();
  await vi.advanceTimersByTimeAsync(89_000);
  expect(f.settled()).toBeUndefined();
  f.giveUp();
  await vi.advanceTimersByTimeAsync(1_000);
  expect(f.settled()).toEqual(notConfirmed);
  expect(f.sends()).toBe(1);
  expect(f.stages()).toEqual(["dispatch", "sent"]);
});
it.each([
  ["changed", "CONNECTION_CHECK_OUTCOME_UNKNOWN"],
  ["unsaved", "SETTINGS_WRITE_FAILED"],
] as const)(
  "forwards Go's live %s verdict with a settings refresh",
  async (attachment, code) => {
    const f = sending();
    f.proof(true);
    const original = f.go.observe.getMockImplementation()!;
    f.go.observe.mockImplementation(async (id) => ({
      ...(await original(id)),
      attachment,
      outcome: "unknown",
      code,
    }));
    f.start();
    await vi.advanceTimersByTimeAsync(1000);
    expect(f.settled()).toMatchObject({
      state: "unknown",
      code,
      refresh: true,
    });
  },
);
it("does not take a verified phase for the answer while the engine still settles", async () => {
  const f = sending();
  f.proof(true);
  const original = f.go.observe.getMockImplementation()!;
  let settling = true;
  f.go.observe.mockImplementation(async (operationId) => {
    const { attachment, ...value } = await original(operationId);
    return settling
      ? { ...value, settling, outcome: "observe" as const }
      : { ...value, ...(attachment ? { attachment } : {}) };
  });
  f.start();
  await vi.advanceTimersByTimeAsync(2_000);
  expect(f.settled()).toBeUndefined();
  settling = false;
  await vi.advanceTimersByTimeAsync(1_000);
  expect(f.settled()).toMatchObject({
    state: "verified",
    attachment: "recorded",
  });
});
it("keeps reading for as long as the engine says it is settling", async () => {
  const f = sending();
  f.start();
  await vi.advanceTimersByTimeAsync(600_000);
  expect(f.settled()).toBeUndefined();
  f.proof(true);
  await vi.advanceTimersByTimeAsync(1_000);
  expect(f.settled()).toMatchObject({ state: "verified" });
});
it("keeps polling when reads are rejected, and verifies on the next good one", async () => {
  const f = sending();
  f.proof(true);
  f.go.observe
    .mockRejectedValueOnce(new BridgeError("unknown", "lost"))
    .mockRejectedValueOnce(new BridgeError("unknown", "lost"));
  f.start();
  await vi.advanceTimersByTimeAsync(100);
  expect(f.settled()).toBeUndefined();
  await vi.advanceTimersByTimeAsync(2_000);
  expect(f.settled()).toMatchObject({ state: "verified", retained: false });
  expect(f.stages()).toEqual(["dispatch", "sent"]);
});
it.each([0, 60_000])(
  "gives up 120 s after the last good read (%i ms after the dispatch)",
  async (answered) => {
    const f = sending();
    const original = f.go.observe.getMockImplementation()!;
    const silent = async () => {
      throw new BridgeError("unknown", "lost");
    };
    if (answered === 0) f.go.observe.mockImplementation(silent);
    f.start();
    await vi.advanceTimersByTimeAsync(answered);
    f.go.observe.mockImplementation(silent);
    await vi.advanceTimersByTimeAsync(119_000);
    expect(f.settled()).toBeUndefined();
    await vi.advanceTimersByTimeAsync(2_000);
    expect(f.settled()).toEqual(notConfirmed);
    const reads = f.go.observe.mock.calls.length;
    f.go.observe.mockImplementation(original);
    f.proof(true);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(f.go.observe).toHaveBeenCalledTimes(reads);
    expect(f.stages()).toEqual(["dispatch", "sent"]);
  },
);
it("ends not confirmed at once, and asks nothing more, where its engine was lost", async () => {
  const f = sending(async () => {
    throw new BridgeError("unknown", "lost");
  });
  f.start();
  await vi.advanceTimersByTimeAsync(2_000);
  expect(f.settled()).toBeUndefined();
  f.lose();
  const reads = f.go.observe.mock.calls.length;
  await vi.advanceTimersByTimeAsync(1_000);
  expect(f.settled()).toEqual(notConfirmed);
  expect(f.go.observe).toHaveBeenCalledTimes(reads);
  expect(f.stages()).toEqual(["dispatch", "sent"]);
  expect(f.sends()).toBe(1);
});
it("ends a Send that still waits for the receipt where its engine was lost", async () => {
  const f = sending();
  const ended = vi.fn();
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    await observer.onDispatchIntent!();
    f.markSend();
    try {
      // The page asks later than the check itself, and until it has an answer.
      do await new Promise((resolve) => setTimeout(resolve, 1_000));
      while (!(await observer.readConnectorReceipt()));
    } finally {
      ended();
    }
    return { state: "receipt_confirmed", code: null };
  });
  f.start();
  await vi.advanceTimersByTimeAsync(2_000);
  f.lose();
  await vi.advanceTimersByTimeAsync(2_000);
  expect(f.settled()).toEqual(notConfirmed);
  expect(ended).toHaveBeenCalledOnce();
  expect(f.sends()).toBe(1);
});
it("tells the page of a verified phase, settling or not, also after the check returned", async () => {
  const f = sending();
  const answers: boolean[] = [];
  let ask!: () => Promise<boolean>;
  vi.mocked(f.browser.send).mockImplementation(async (_text, observer) => {
    ask = () => observer.readConnectorReceipt();
    await observer.onDispatchIntent!();
    f.markSend();
    answers.push(await ask());
    f.proof(true);
    answers.push(await ask());
    return new Promise(() => {});
  });
  const original = f.go.observe.getMockImplementation()!;
  let settling = true;
  f.go.observe.mockImplementation(async (operationId) => ({
    ...(await original(operationId)),
    settling,
    outcome: settling ? "observe" : "verified",
  }));
  f.start();
  await vi.advanceTimersByTimeAsync(2_000);
  expect(f.settled()).toBeUndefined();
  expect(answers).toEqual([false, true]);
  settling = false;
  await vi.advanceTimersByTimeAsync(1_000);
  expect(f.settled()).toMatchObject({ state: "verified" });
  expect(await ask()).toBe(true);
});
it("verifies while the Send is still pending, and never cancels or repeats it", async () => {
  let finishSend!: () => void;
  let sendSettled = false;
  const f = sending(async () => {
    // ChatGPT is still "Thinking" when it calls the connector.
    await new Promise<void>((resolve) => (finishSend = resolve));
    sendSettled = true;
    return { state: "completed", code: null };
  }, "bootstrap");
  f.start();
  await vi.advanceTimersByTimeAsync(20_000);
  expect(f.settled()).toBeUndefined();
  f.proof(true);
  await vi.advanceTimersByTimeAsync(1_000);
  // Returned before the Send settled.
  expect(f.settled()).toMatchObject({ state: "verified", retained: false });
  expect(sendSettled).toBe(false);
  finishSend();
  await vi.advanceTimersByTimeAsync(10);
  expect(sendSettled).toBe(true);
  expect(f.sends()).toBe(1);
  expect(f.stages()).toEqual(["dispatch", "sent"]);
});

// A Send that rejects after an authorized dispatch has settled; it does not end
// the wait for the engine.
it.each([
  ["verified", "proof"],
  ["unknown", "giveUp"],
] as const)(
  "keeps reading after the Send rejected, until the engine says %s",
  async (state, end) => {
    const f = sending(async () => {
      await new Promise((resolve) => setTimeout(resolve, 1_000));
      throw new Error("PAGE_GONE");
    });
    f.start();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(f.settled()).toBeUndefined();
    if (end === "proof") f.proof(true);
    else f.giveUp();
    await vi.advanceTimersByTimeAsync(2_000);
    expect(f.settled()).toMatchObject({ state });
    expect(f.sends()).toBe(1);
    expect(f.stages()).toEqual(["dispatch", "sent"]);
  },
);

/** A check whose Send acknowledgement is answered with `code`. */
function unacknowledged(code: string) {
  const f = sending(async () => ({ state: "completed", code: null }));
  const original = f.go.advance.getMockImplementation()!;
  f.go.advance.mockImplementation(async (input) => {
    const result = await original(input);
    if (input.stage === "sent") throw new BridgeError("unknown", code);
    return result;
  });
  return f;
}
it("keeps reading after a lost Send acknowledgement, never repeating it, and verifies", async () => {
  const f = unacknowledged("lost");
  f.start();
  await vi.advanceTimersByTimeAsync(4_000);
  expect(f.settled()).toBeUndefined();
  f.proof(true);
  await vi.advanceTimersByTimeAsync(2_000);
  expect(f.settled()).toMatchObject({ state: "verified", retained: false });
  expect(f.sends()).toBe(1);
  expect(f.stages()).toEqual(["dispatch", "sent"]);
});
it("ends at once on Go's classified send_unrecorded answer to the acknowledgement", async () => {
  const f = unacknowledged("computer_connection_check_send_unrecorded");
  f.start();
  await vi.advanceTimersByTimeAsync(10);
  expect(f.settled()).toEqual(notConfirmed);
  expect(f.go.observe).not.toHaveBeenCalled();
  expect(f.stages()).toEqual(["dispatch", "sent"]);
  expect(f.sends()).toBe(1);
});
it("lets a classified send_unrecorded win over a read that was already in flight", async () => {
  const f = sending(async () => ({ state: "completed", code: null }));
  let releaseAnswer!: () => void;
  const answer = new Promise<void>((resolve) => (releaseAnswer = resolve));
  let releaseRead!: () => void;
  const read = new Promise<void>((resolve) => (releaseRead = resolve));
  const advance = f.go.advance.getMockImplementation()!;
  f.go.advance.mockImplementation(async (input) => {
    if (input.stage === "dispatch") return advance(input);
    // The "sent" answer is held until a read is already in flight.
    await answer;
    throw new BridgeError(
      "unknown",
      "computer_connection_check_send_unrecorded",
    );
  });
  const observe = f.go.observe.getMockImplementation()!;
  let reading = false;
  f.go.observe.mockImplementation(async (operationId) => {
    f.proof(true);
    const value = await observe(operationId);
    reading = true;
    await read;
    return value;
  });
  f.start();
  await vi.advanceTimersByTimeAsync(700);
  expect(reading).toBe(true);
  releaseAnswer();
  await vi.advanceTimersByTimeAsync(10);
  releaseRead();
  await vi.advanceTimersByTimeAsync(10);
  expect(f.settled()).toEqual(notConfirmed);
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
  expect(f.stages()).toEqual(["report"]);
});
