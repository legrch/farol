import { describe, expect, it, vi } from "vitest";
import {
  ProductSettingsSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../apps/desktop/ipc/configuration/contract";
import type { Intent } from "../../apps/desktop/renderer/contract/intent";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import { commandAllowed } from "../../apps/desktop/renderer/command/admission/allowed";
import { dependencyFences } from "../../apps/desktop/renderer/command/admission/fences";
import { recoverableKeyFence } from "../../apps/desktop/renderer/computer/connection/recovery";
import { setupStepCheck } from "../../apps/desktop/renderer/pages/setup/gate";
import { initial } from "../../apps/desktop/renderer/window/snapshot";
import { createConnectorCommands } from "../../apps/desktop/computer/connector/command/command";
import { openAdmission } from "../support/desktop-admission";
import { deferred } from "./fixture";
import {
  buildId,
  change,
  mount,
  published,
  readySettings,
} from "./setup-fixture";

// The form names the recovery Go offers on this publication. Scripted replies
// exercise admission and receipts in the window. Go judges the exact claim.
// Failed and refused replies are built by the real commands owner from Go's
// answer, so they carry the receipt shape the window actually receives.
const key = "synthetic-key-do-not-retain";
const generation = 3;
const revision = 5;
const tunnelId = "synthetic-tunnel";

function document(at: number, fence: boolean, runtime = false) {
  const value = readySettings();
  if (!runtime) value.connectors.secureMcp.runtime = null;
  else value.connectors.secureMcp.runtime!.connectorGeneration = generation;
  value.connectors.secureMcp.generation = generation;
  value.revision = at;
  value.setup.connect.outcomeUnknown = fence;
  return ProductSettingsSchema.parse(value);
}
const fenced = () => document(revision, true);
const open = (at = revision - 1) => document(at, false);

function snapshot(
  recovery: typeof match | null,
  intents: Record<string, Intent> = {},
  settings = fenced(),
  setupCheckOrder?: Record<string, number>,
  recoveryRetries?: Record<string, typeof match>,
): WindowSnapshot {
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId,
    configuration: ready(settings, recovery?.tunnelId),
    intents,
    ...(setupCheckOrder ? { setupCheckOrder } : {}),
    ...(recoveryRetries ? { recoveryRetries } : {}),
  };
}

const attempt = `settings:connector.save-and-connect:${"1".repeat(36)}`;
const later = `settings:connector.save-and-connect:${"2".repeat(36)}`;
const match = { generation, revision, tunnelId };

describe("save-and-connect eligibility over a recoverable credential fence", () => {
  it("allows only a new key over a bare recovery after a restart", () => {
    const current = snapshot(null);
    expect(recoverableKeyFence(current)).toEqual({
      generation,
      revision,
      tunnelId: null,
    });
    expect(commandAllowed(current, "connector.save-and-connect")).toBe(true);
    expect(commandAllowed(current, "connector.start")).toBe(false);
  });

  it("allows only save-and-connect, and the Stop as always, when Go names a recovery", () => {
    const current = snapshot(match);
    expect(commandAllowed(current, "connector.save-and-connect")).toBe(true);
    expect(commandAllowed(current, "connector.stop")).toBe(true);
    for (const kind of [
      "connector.start",
      "connector.repair",
      "connector.discover-client",
      "connector.check-health",
      "computer.choose-workspace",
    ] as const)
      expect(commandAllowed(current, kind), kind).toBe(false);
  });

  it("keeps a second saved hold over a recovery and lets Stop through", () => {
    const value = fenced();
    value.setup.computer.outcomeUnknown = true;
    const current = snapshot(match, {}, value);
    expect(recoverableKeyFence(current)).toEqual(match);
    expect(commandAllowed(current, "connector.save-and-connect")).toBe(false);
    expect(commandAllowed(current, "connector.stop")).toBe(true);
    expect(commandAllowed(current, "connector.test-connection")).toBe(true);
  });

  it("points every held step to the key, unless its own result is unknown", () => {
    const value = fenced();
    value.setup.journey.dismissed = false;
    const steps = ["signin", "folders", "connection", "attachment"] as const;
    for (const step of steps) {
      const check = setupStepCheck(snapshot(null, {}, value), step);
      expect(check.state, step).toBe("unknown");
      expect(check.cause, step).toContain("Enter the key again");
      expect(check.action, step).toBeNull();
    }
    value.setup.chatgpt.outcomeUnknown = true;
    const signIn = setupStepCheck(snapshot(null, {}, value), "signin");
    // The step that owns the fence comes first, and there the key is asked for.
    expect(signIn.cause).toBe(
      "A connection action could not be confirmed. Open Connect this Mac and refresh its status; do not repeat it.",
    );
    expect(signIn.action?.kind).toBe("refresh");
  });

  it("cannot recover a key when Go offers no recovery beside a saved runtime", () => {
    const current = snapshot(match, {}, document(revision, true, true));
    expect(recoverableKeyFence(current)).toBeNull();
    expect(commandAllowed(current, "connector.save-and-connect")).toBe(false);
    expect(commandAllowed(current, "connector.stop")).toBe(true);
  });

  it("keeps an uncertain runtime refused", () => {
    const value = fenced();
    value.connectors.secureMcp.runtime = {
      state: "outcome_unknown",
      connectorGeneration: 1,
      computerGeneration: 1,
      runtimeGeneration: "a".repeat(64),
      buildId,
      observedAt: "2026-10-02T20:00:00.000Z",
    };
    expect(
      commandAllowed(snapshot(match, {}, value), "connector.save-and-connect"),
    ).toBe(false);
  });

  it("passes the earlier failed save-and-connect attempt, and nothing else", () => {
    const failed: Intent = {
      id: attempt,
      state: "unknown",
      code: "SETTINGS_WRITE_FAILED",
    };
    expect(
      commandAllowed(
        snapshot(match, { [attempt]: failed }),
        "connector.save-and-connect",
      ),
    ).toBe(true);
    expect(
      commandAllowed(
        snapshot(null, { [attempt]: failed }),
        "connector.save-and-connect",
      ),
    ).toBe(true);
    // An unrelated uncertain write still fences the retry.
    const other: Intent = {
      id: "settings:general.update:",
      state: "unknown",
      code: "SETTINGS_WRITE_FAILED",
    };
    expect(
      commandAllowed(
        snapshot(match, { [attempt]: failed, [other.id]: other }),
        "connector.save-and-connect",
      ),
    ).toBe(false);
    // So does a retry that is already in flight.
    expect(
      commandAllowed(
        snapshot(match, {
          [attempt]: {
            id: attempt,
            state: "pending",
            code: null,
            inFlight: true,
          },
        }),
        "connector.save-and-connect",
      ),
    ).toBe(false);
  });
});

// The earlier receipt keeps its recorded outcome forever. Readiness comes from
// the current document: an uncertain attempt stops fencing only when a later
// retry that named the same fence identity saved the key, and the snapshot now
// shows the fence settled past that identity with the key stored. A refusal
// that did not save the key never outgrows it.
describe("an earlier uncertain attempt over a settled document", () => {
  const old: Intent = {
    id: attempt,
    state: "unknown",
    code: "SETTINGS_WRITE_FAILED",
  };
  const receipt = (
    credentials: "saved" | "refused" | "not-started",
    connection: "connected" | "refused" | "not-started" | "unknown",
    code: string | null,
  ) =>
    ({
      kind: "connector.save-and-connect",
      operationId: "2".repeat(8) + "-2222-4222-8222-" + "2".repeat(12),
      buildId,
      state: code === null ? "completed" : "refused",
      stoppedAt: "complete",
      credentials,
      connection,
      code,
      externalVerification: "not-proven",
    }) as NonNullable<Intent["connectorSetup"]>;
  const applied: Intent = {
    id: later,
    state: "applied",
    code: null,
    connectorSetup: receipt("saved", "connected", null),
  };
  const startRefused: Intent = {
    id: later,
    state: "refused",
    code: "CONNECTOR_START_FAILED",
    connectorSetup: receipt("saved", "refused", "CONNECTOR_START_FAILED"),
  };
  const order = { [attempt]: 1, [later]: 2 };
  const retries = { [later]: match };
  const unknown = (
    intents: Record<string, Intent>,
    options: {
      settings?: ReturnType<typeof document>;
      ordering?: Record<string, number>;
      retries?: Record<string, typeof match>;
    } = {},
  ) =>
    dependencyFences(
      snapshot(
        null,
        intents,
        options.settings ?? document(revision + 1, false),
        options.ordering ?? order,
        options.retries ?? retries,
      ),
      "computer",
    ).unknown;

  it("stops fencing after a later recovery retry that applied, and keeps its own outcome", () => {
    expect(unknown({ [attempt]: old, [later]: applied })).toBe(false);
    expect(old.state).toBe("unknown");
  });

  it("stops fencing after a recovery retry whose key was saved and whose Start was refused", () => {
    expect(unknown({ [attempt]: old, [later]: startRefused })).toBe(false);
  });

  const refused = (
    code: string,
    credentials: "refused" | "not-started",
  ): Intent => ({
    id: later,
    state: "refused",
    code,
    connectorSetup: receipt(credentials, "not-started", code),
  });
  it.each<[string, Record<string, Intent>, Parameters<typeof unknown>[1]]>([
    ["no later receipt", { [attempt]: old }, {}],
    [
      "a later unrelated refusal that carried no recovery",
      { [attempt]: old, [later]: refused("CONNECTOR_START_FAILED", "refused") },
      { retries: {} },
    ],
    [
      "a pre-admission refusal of a recovery retry",
      {
        [attempt]: old,
        [later]: refused("AUTHORITY_CHANGE_IN_PROGRESS", "not-started"),
      },
      {},
    ],
    [
      "a stale-recovery refusal",
      {
        [attempt]: old,
        [later]: refused("CONNECTOR_RECOVERY_STALE", "not-started"),
      },
      {},
    ],
    [
      "a recovery retry whose credential step was refused",
      {
        [attempt]: old,
        [later]: refused("CONNECTOR_CREDENTIAL_STORE_FAILED", "refused"),
      },
      {},
    ],
    [
      "an applied receipt that carried no recovery",
      { [attempt]: old, [later]: applied },
      { retries: {} },
    ],
    [
      "a refusal with no receipt at all",
      {
        [attempt]: old,
        [later]: { id: later, state: "refused", code: "X" },
      },
      {},
    ],
    [
      "a later receipt that is itself uncertain",
      { [attempt]: old, [later]: { id: later, state: "unknown", code: null } },
      {},
    ],
    [
      "a later receipt still in flight",
      {
        [attempt]: old,
        [later]: { id: later, state: "pending", code: null, inFlight: true },
      },
      {},
    ],
    [
      "a later receipt with no recorded order",
      { [attempt]: old, [later]: applied },
      { ordering: {} },
    ],
    [
      "a receipt older than the uncertain attempt",
      { [attempt]: old, [later]: applied },
      { ordering: { [attempt]: 2, [later]: 1 } },
    ],
    [
      "a retry that named a fence the document has not moved past",
      { [attempt]: old, [later]: applied },
      { retries: { [later]: { ...match, revision: revision + 1 } } },
    ],
    [
      "an unrelated uncertain receipt",
      {
        "settings:general.update:": {
          id: "settings:general.update:",
          state: "unknown",
          code: null,
        },
        [later]: applied,
      },
      {},
    ],
  ])("keeps fencing with %s", (_name, intents, options) => {
    expect(unknown(intents, options)).toBe(true);
  });

  it("keeps fencing while the fence itself is still set", () => {
    expect(
      unknown(
        { [attempt]: old, [later]: applied },
        { settings: document(revision + 1, true) },
      ),
    ).toBe(true);
  });

  it("keeps fencing when no key is stored", () => {
    const value = document(revision + 1, false);
    value.connectors.secureMcp.credential = "missing";
    expect(
      unknown({ [attempt]: old, [later]: applied }, { settings: value }),
    ).toBe(true);
  });
});

async function setup(value = fenced(), recovery?: { tunnelId: string | null }) {
  let named = recovery?.tunnelId;
  const h = await mount({
    step: "connection",
    value,
    publication: (saved) => ready(saved, named),
  });
  const inputs = () =>
    h.host.querySelectorAll<HTMLInputElement>(".connection-credentials input");
  const sent = () =>
    vi
      .mocked(h.f.api.configure)
      .mock.calls.map(([command]) => command as ProductConfigurationCommand)
      .filter((command) => command.kind !== "chatgpt.observe-sign-in");
  const hintText = () =>
    h.host.querySelector<HTMLElement>(".connection-recovery-hint")?.textContent;
  const gate = () =>
    h.host
      .querySelector<HTMLElement>(".setup-gate-status")!
      .getAttribute("data-result-state");
  const gateText = () =>
    h.host.querySelector<HTMLElement>(".setup-gate-status")!.textContent;
  const publish = async (
    saved: ReturnType<typeof document>,
    tunnel?: string,
  ) => {
    named = tunnel;
    await h.publish(saved);
  };
  return { ...h, publish, inputs, sent, hintText, gate, gateText };
}

// Script the effects returned with each engine answer.
function setupReply(
  command: Extract<
    ProductConfigurationCommand,
    { kind: "connector.save-and-connect" }
  >,
  answer: Readonly<{
    status: "refused" | "unknown";
    step: "credential-admission" | "credentials" | "connection";
    recoveryDisposition: "kept" | "cleared";
    credentials: "not-started" | "refused" | "saved" | "unknown";
    connection: "not-started" | "refused";
    code: string;
    snapshot: ProductConfigurationResult["snapshot"];
  }>,
) {
  const { snapshot: after, ...said } = answer;
  const idle = () => false;
  return createConnectorCommands({
    connection: () =>
      ({ connect: async () => ({ ...said, answer: said }) }) as never,
    desktopAdmission: openAdmission({
      engineDown: idle,
    }),
    setStartInFlight: () => {},
    operationsStore: () => ({ record() {} }) as never,
    configurationFailure: (error) => ({
      ok: false,
      error,
      snapshot: after,
    }),
    observeStatus: () => {},
  }).saveAndConnect(command);
}

// Script the engine publications for these key changes. The first reply can
// show a bare fence before the next publication names the same tunnel.
function ready(
  settings: ReturnType<typeof document>,
  tunnelId?: string | null,
) {
  const snapshot = published(settings);
  const connector = settings.connectors.secureMcp;
  const uncertain = settings.setup.connect.outcomeUnknown;
  const recovery =
    uncertain && !connector.runtime
      ? {
          generation: String(connector.generation),
          revision: String(settings.revision),
          ...(tunnelId ? { tunnelId } : {}),
        }
      : undefined;
  const file = settings.setup.computer.outcomeUnknown;
  const holds = {
    ordinary: uncertain || file,
    recovering: file || (uncertain && !recovery),
    checking: uncertain,
    chat: settings.setup.chatgpt.outcomeUnknown,
  };
  return {
    ...snapshot,
    sequence: String(2 * settings.revision + (tunnelId ? 1 : 0)),
    engineGeneration: 1,
    assessment: {
      buildId,
      runtimeCurrent: snapshot.steps?.connection ?? false,
      confirmed: false,
      connectorUncertain: uncertain,
      taskReady: false,
      holds,
      recovery,
      folders: settings.computer.workspaces.map(({ workspaceId }) => ({
        workspaceId,
        checked: true,
        readCandidate: false,
      })),
    },
  };
}

describe("Setup Connect this Mac page over a recoverable credential fence", () => {
  it("enables Connect and explains the retry when Go names the tunnel", async () => {
    const h = await setup(fenced(), match);
    await change(h.inputs()[1]!, key);
    expect(h.button("Connect")!.disabled).toBe(false);
    expect(h.hintText()).toBe(
      "The last key change for tunnel synthetic-tunnel did not finish saving. Enter that key again to complete it, or connect with a new one.",
    );
  });

  it("names the original tunnel after the form is remounted", async () => {
    const h = await setup(fenced(), { ...match, tunnelId: "replacement-7" });
    await h.remount();
    expect(h.hintText()).toContain("replacement-7");
    // The saved tunnel field is not what names it: it still holds the old one.
    expect(h.inputs()[0]!.value).toBe(tunnelId);
  });

  it("keeps the generic hint when the recovery names no tunnel", async () => {
    const h = await setup(fenced(), { ...match, tunnelId: null });
    expect(h.hintText()).toBe("The last key change did not finish.");
  });

  it("keeps Connect disabled until a key is entered, even with a stored key", async () => {
    const h = await setup(fenced(), match);
    expect(h.inputs()[1]!.value).toBe("");
    expect(h.button("Connect")!.disabled).toBe(true);
    await change(h.inputs()[1]!, key);
    expect(h.button("Connect")!.disabled).toBe(false);
    await change(h.inputs()[1]!, "");
    expect(h.button("Connect")!.disabled).toBe(true);
  });

  it("asks for the key again over a bare recovery and names the fence", async () => {
    const h = await setup(fenced());
    expect(h.hintText()).toBe("The last key change did not finish.");
    expect(h.gateText()).toBe(
      "Your next stepEnter the key again to connect this Mac.",
    );
    expect(h.button("Connect")!.disabled).toBe(true);
    h.reply(async (command) =>
      command.kind === "connector.save-and-connect"
        ? setupReply(command, {
            status: "refused",
            step: "credentials",
            recoveryDisposition: "cleared",
            credentials: "refused",
            connection: "not-started",
            code: "CONNECTOR_CREDENTIAL_STORE_FAILED",
            snapshot: ready(fenced()),
          })
        : { ok: true, snapshot: h.configuration() },
    );
    await change(h.inputs()[1]!, key);
    await h.click("Connect");
    expect(h.sent()).toMatchObject([
      {
        kind: "connector.save-and-connect",
        recovery: { generation, revision, tunnelId: null },
      },
    ]);
    // The refusal wrote nothing: the same step is offered again.
    await change(h.inputs()[1]!, key);
    expect(h.button("Connect")!.disabled).toBe(false);
  });

  it.each([
    [
      "CONNECTOR_CREDENTIAL_STORE_FAILED",
      "Farol could not use the key storage on this Mac.",
    ],
    [
      "CONNECTOR_ALREADY_RUNNING",
      "An earlier connection is still running on this Mac. Wait for it to close, or restart your Mac.",
    ],
    ["CONNECTOR_RECOVERY_STALE", "Farol did not take the last key."],
    // The app's own refusal beside its running Stop or check names no client.
    [
      "CONNECTOR_ALREADY_RUNNING",
      "Farol did not take the last key.",
      "credential-admission" as const,
    ],
  ])("says why a key over the fence was refused: %s, %s", async (...row) => {
    const [code, why, step = "credentials"] = row;
    const h = await setup(fenced());
    let reply: "refused" | "unknown" = "refused";
    h.reply(async (command) =>
      command.kind === "connector.save-and-connect"
        ? setupReply(command, {
            status: reply,
            step: reply === "refused" ? step : "credentials",
            recoveryDisposition:
              reply === "refused" && step === "credential-admission"
                ? "kept"
                : "cleared",
            credentials:
              reply === "unknown"
                ? "unknown"
                : step === "credentials"
                  ? "refused"
                  : "not-started",
            connection: "not-started",
            code: reply === "refused" ? code : "SETTINGS_WRITE_FAILED",
            snapshot: ready(fenced()),
          })
        : { ok: true, snapshot: h.configuration() },
    );
    await change(h.inputs()[1]!, key);
    await h.click("Connect");
    expect(h.gateText()).toBe(
      `Your next step${why} Enter the key again to connect this Mac.`,
    );
    // The owner sees this refusal for the first time.
    expect(
      h.host.querySelector(".setup-gate-status")!.getAttribute("role"),
    ).toBe("alert");
    // A later key of unknown outcome was not refused.
    reply = "unknown";
    await change(h.inputs()[1]!, key);
    await h.click("Connect");
    expect(h.gateText()).not.toContain(why);
  });

  it("keeps Connect disabled and silent beside an unknown runtime", async () => {
    const value = fenced();
    value.connectors.secureMcp.runtime = {
      state: "outcome_unknown",
      connectorGeneration: generation,
      computerGeneration: 1,
      runtimeGeneration: "a".repeat(64),
      buildId,
      observedAt: "2026-10-02T20:00:00.000Z",
    };
    const h = await setup(value);
    await change(h.inputs()[1]!, key);
    expect(h.button("Save and connect")!.disabled).toBe(true);
    expect(h.hintText()).toBeUndefined();
    expect(h.gateText()).toContain("Refresh status");
  });

  // First attempt: the credential owner reports that the completion save
  // failed, through the real receipt-bearing reply. The fence stays.
  async function failFirstAttempt() {
    const h = await setup(open());
    h.reply(async (command) =>
      command.kind === "connector.save-and-connect"
        ? setupReply(command, {
            status: "unknown",
            step: "credentials",
            recoveryDisposition: "cleared",
            credentials: "unknown",
            connection: "not-started",
            code: "SETTINGS_WRITE_FAILED",
            snapshot: ready(fenced()),
          })
        : { ok: true, snapshot: h.configuration() },
    );
    await change(h.inputs()[1]!, key);
    await h.click("Connect");
    expect(h.sent().map((c) => c.kind)).toEqual(["connector.save-and-connect"]);
    expect(h.gate()).toBe("unknown");
    expect(h.button("Connect")!.disabled).toBe(true);
    // The configuration now names the tunnel for a new key.
    await h.publish(fenced(), tunnelId);
    expect(recoverableKeyFence(h.c.getSnapshot())).toEqual(match);
    return h;
  }
  const savedReceipts = (h: Awaited<ReturnType<typeof setup>>) =>
    Object.values(h.c.getSnapshot().intents).filter((intent) =>
      intent.id.startsWith("settings:connector.save-and-connect:"),
    );

  it("keeps a lost reply unknown and asks Go once for the key", async () => {
    const h = await setup(fenced(), match);
    h.reply(async (command) => {
      if (command.kind === "connector.save-and-connect")
        throw new Error("reply lost");
      return { ok: true, snapshot: h.configuration() };
    });
    await change(h.inputs()[1]!, key);
    await h.click("Connect");
    expect(savedReceipts(h).map((intent) => intent.state)).toEqual(["unknown"]);
    await h.publish(fenced(), tunnelId);
    expect(h.sent()).toHaveLength(1);
    expect(h.gate()).toBe("unknown");
    expect(h.button("Connect")!.disabled).toBe(true);
    expect(recoverableKeyFence(h.c.getSnapshot())).toEqual(match);
  });

  it("lets Setup proceed after a settled retry while the old receipt stays unknown", async () => {
    const h = await failFirstAttempt();
    h.reply(async (command) => {
      if (command.kind !== "connector.save-and-connect")
        return { ok: true, snapshot: h.configuration() };
      const settled = document(revision + 1, false, true);
      return {
        ok: true,
        snapshot: ready(settled),
        connectorSetup: {
          kind: command.kind,
          operationId: command.operationId,
          buildId: command.buildId,
          state: "completed" as const,
          stoppedAt: "complete" as const,
          credentials: "saved" as const,
          connection: "connected" as const,
          code: null,
          externalVerification: "not-proven" as const,
        },
      };
    });
    await change(h.inputs()[1]!, key);
    expect(h.button("Connect")!.disabled).toBe(false);
    await h.click("Connect");
    await h.publish(document(revision + 1, false, true));

    // Only the retry names the fence it recovers; the first attempt did not.
    const saves = h
      .sent()
      .filter((c) => c.kind === "connector.save-and-connect");
    expect(
      saves.map((c) => ("recovery" in c ? c.recovery : undefined)),
    ).toEqual([undefined, match]);
    expect(recoverableKeyFence(h.c.getSnapshot())).toBeNull();
    // History is never reinterpreted: the first attempt stays uncertain.
    expect(savedReceipts(h).map((intent) => intent.state)).toEqual([
      "unknown",
      "applied",
    ]);
    expect(h.gate()).toBe("success");
    expect(h.button("Continue")!.disabled).toBe(false);
  });

  it("keeps Setup fenced after a recovery retry that Go refused as stale", async () => {
    const h = await failFirstAttempt();
    h.reply(async (command) =>
      command.kind === "connector.save-and-connect"
        ? setupReply(command, {
            status: "refused",
            step: "credential-admission",
            recoveryDisposition: "kept",
            credentials: "not-started",
            connection: "not-started",
            code: "CONNECTOR_RECOVERY_STALE",
            snapshot: ready(fenced()),
          })
        : { ok: true, snapshot: h.configuration() },
    );
    await change(h.inputs()[1]!, key);
    await h.click("Connect");

    expect(
      savedReceipts(h).map((intent) => [intent.state, intent.code]),
    ).toEqual([
      ["unknown", "SETTINGS_WRITE_FAILED"],
      ["refused", "CONNECTOR_RECOVERY_STALE"],
    ]);
    expect(h.gate()).toBe("unknown");
  });

  it("drops the tunnel with the document that named it", async () => {
    const h = await setup(fenced(), match);
    expect(recoverableKeyFence(h.c.getSnapshot())).toEqual(match);
    // The fence settles elsewhere.
    await h.publish(open(revision + 1));
    expect(recoverableKeyFence(h.c.getSnapshot())).toBeNull();
    expect(h.hintText()).toBeUndefined();
    await change(h.inputs()[1]!, key);
    expect(
      commandAllowed(h.c.getSnapshot(), "connector.save-and-connect"),
    ).toBe(true);
    // A later bare recovery carries only its own identity.
    await h.publish(document(revision + 4, true));
    expect(recoverableKeyFence(h.c.getSnapshot())).toEqual({
      generation,
      revision: revision + 4,
      tunnelId: null,
    });
  });

  it("sends the recovery retry first when the document has no tunnel client", async () => {
    const bare = fenced();
    bare.connectors.secureMcp.tunnelClient = null;
    const h = await setup(bare, match);
    h.reply(async (command) =>
      command.kind === "connector.save-and-connect"
        ? setupReply(command, {
            status: "refused",
            step: "credentials",
            recoveryDisposition: "cleared",
            credentials: "refused",
            connection: "not-started",
            code: "CONNECTOR_CREDENTIAL_STORE_FAILED",
            snapshot: ready(bare),
          })
        : { ok: true, snapshot: h.configuration() },
    );
    await change(h.inputs()[1]!, key);
    expect(h.button("Connect")!.disabled).toBe(false);
    await h.click("Connect");

    // Discovery is refused over the fence, so it must not come first.
    expect(h.sent().map((c) => c.kind)).toEqual(["connector.save-and-connect"]);
    expect(h.sent()[0]).toMatchObject({ recovery: match });
  });

  it("still discovers the client first for a fresh save with none selected", async () => {
    const bare = open();
    bare.connectors.secureMcp.tunnelClient = null;
    const h = await setup(bare);
    h.reply(async () => ({ ok: true, snapshot: h.configuration() }));
    await change(h.inputs()[1]!, key);
    await h.click("Connect");

    expect(h.sent()[0]).toMatchObject({
      kind: "connector.save-and-connect",
      revision: bare.revision,
    });
  });

  it("keeps the identity a retry named when a duplicate of it is refused", async () => {
    const h = await failFirstAttempt();
    const retryId = `settings:connector.save-and-connect:${"3".repeat(36)}`;
    const operationId = "33333333-3333-4333-8333-333333333333";
    const command = {
      kind: "connector.save-and-connect" as const,
      revision,
      computerId: fenced().computer.computerId,
      operationId,
      buildId,
      tunnelId,
      runtimeKey: key,
      recovery: match,
    };
    const original = deferred<unknown>();
    h.reply(async (sent) =>
      sent.kind === "connector.save-and-connect"
        ? original.promise
        : { ok: true, snapshot: h.configuration() },
    );
    const first = h.c.configure(command, retryId);
    // The same intention with another revision is rejected before dispatch.
    const duplicate = await h.c.configure(
      { ...command, recovery: { ...match, revision: revision + 9 } },
      retryId,
    );
    expect(duplicate).toMatchObject({
      state: "refused",
      code: "INTENTION_PAYLOAD_CONFLICT",
    });
    expect(h.c.getSnapshot().recoveryRetries?.[retryId]).toEqual(match);

    original.resolve({
      ok: true,
      snapshot: ready(document(revision + 1, false, true)),
      connectorSetup: {
        kind: command.kind,
        operationId,
        buildId,
        state: "completed" as const,
        stoppedAt: "complete" as const,
        credentials: "saved" as const,
        connection: "connected" as const,
        code: null,
        externalVerification: "not-proven" as const,
      },
    });
    expect((await first).state).toBe("applied");
    await h.publish(document(revision + 1, false, true));

    // The original retry is still credited with the settlement.
    expect(h.gate()).toBe("success");
    expect(dependencyFences(h.c.getSnapshot(), "computer").unknown).toBe(false);
  });

  it("shows a known Start refusal normally instead of locking Setup", async () => {
    const h = await failFirstAttempt();
    h.reply(async (command) => {
      if (command.kind !== "connector.save-and-connect")
        return { ok: true, snapshot: h.configuration() };
      const saved = ready(document(revision + 1, false));
      return setupReply(command, {
        status: "refused",
        step: "connection",
        recoveryDisposition: "cleared",
        credentials: "saved",
        connection: "refused",
        code: "CONNECTOR_START_FAILED",
        snapshot: saved,
      });
    });
    await change(h.inputs()[1]!, key);
    await h.click("Connect");
    await h.publish(document(revision + 1, false));

    expect(
      savedReceipts(h).map((intent) => [intent.state, intent.code]),
    ).toEqual([
      ["unknown", "SETTINGS_WRITE_FAILED"],
      ["refused", "CONNECTOR_START_FAILED"],
    ]);
    expect(h.gate()).toBe("refused");
    // The form can be used again: nothing uncertain is left to wait for.
    expect(h.inputs()[1]!.disabled).toBe(false);
  });
});
