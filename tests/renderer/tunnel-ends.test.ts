import { describe, expect, it, vi } from "vitest";
import { createConnectorCommands } from "../../apps/desktop/connector/command";
import { commandAllowed } from "../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../src/ui/renderer/contract";
import { WindowController } from "../../src/ui/renderer/controller";
import answers from "../fixtures/connect-failed-client.json";
import { openAdmission } from "../support/desktop-admission";
import { fixture } from "./fixture";
import { setupStepCheck } from "../../src/ui/renderer/setup-gate";
import { initial } from "../../apps/desktop/renderer/snapshot";
import { buildId, readySettings } from "./setup-fixture";

// What the owner reads in the setup step where the connection helper ended or
// never got ready, or the server refuses what it asks.
function snapshot(given: Readonly<{ transport?: string }>): WindowSnapshot {
  const settings = readySettings();
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    connectionRuntime: "running",
    buildId,
    configuration: { status: "ready", settings },
    intents: {},
    ...(given.transport
      ? {
          connectionStatus: {
            revision: 1,
            validUntilMillis: null,
            state: given.transport,
            marker: "!",
            label: "Connection needs attention",
            attention: true,
            detail: "",
            delivery: "",
          } as NonNullable<WindowSnapshot["connectionStatus"]>,
        }
      : {}),
  };
}

describe("why the connection step did not pass", () => {
  it("says why Farol no longer restarts it", () => {
    const given = snapshot({});
    const settings = readySettings();
    settings.connectors.secureMcp!.runtime = null;
    const stopped: WindowSnapshot = {
      ...given,
      configuration: { status: "ready", settings, keepsStopping: true },
    };
    expect(setupStepCheck(stopped, "connection")).toMatchObject({
      allowed: false,
      cause:
        "The connection keeps stopping. Farol tried three times in ten minutes; choose Connect to try again.",
    });
  });

  // Go refuses this one only where the client was never launched; a client that
  // ran and failed there stays unknown.
  it("says that the helper's settings were not written", () => {
    const given = snapshot({});
    const settings = readySettings();
    settings.connectors.secureMcp!.runtime = null;
    const id = "settings:connector.start:";
    const refused: WindowSnapshot = {
      ...given,
      configuration: { status: "ready", settings },
      intents: {
        [id]: { id, state: "refused", code: "CONNECTOR_CONFIGURE_FAILED" },
      },
    };
    expect(setupStepCheck(refused, "connection").cause).toBe(
      "The connection helper could not write its settings. Try Connect again; if it keeps failing, reinstall Farol.",
    );
  });

  it("does not call a refused connection connected", () => {
    expect(setupStepCheck(snapshot({}), "connection")).toMatchObject({
      state: "success",
      allowed: true,
    });
    expect(
      setupStepCheck(snapshot({ transport: "action_required" }), "connection"),
    ).toMatchObject({
      state: "refused",
      allowed: false,
      cause:
        "OpenAI refuses this connection. Check that the tunnel still exists and that this key may use it.",
      action: { kind: "guide", destination: "tunnels" },
    });
    for (const transport of ["unavailable", "unobserved", "checking"])
      expect(
        setupStepCheck(snapshot({ transport }), "connection").state,
        transport,
      ).toBe("success");
  });
});

// What Go answers where the client's command ends badly; the engine's test holds
// the real engine to the same file.
const sentences: Record<keyof typeof answers, string> = {
  doctor:
    "The connection helper’s own check failed. Confirm the tunnel ID and the key, then connect again.",
  run: "The connection helper stopped or did not become ready. Try Connect again; if it keeps failing, restart Farol.",
};

describe.each(Object.entries(answers))(
  "where the client's %s ends badly",
  (command, answer) => {
    it.each(["connector.save-and-connect", "connector.start"] as const)(
      "%s says why, and Connect may be pressed again",
      async (kind) => {
        const settings = readySettings();
        settings.connectors.secureMcp!.runtime = null;
        const held = { status: "ready" as const, settings };
        const reply = {
          status: answer.status,
          code: answer.code,
          answer,
        };
        const main = createConnectorCommands({
          connection: () =>
            ({
              connect: async () => reply,
              start: async () => reply,
            }) as never,
          desktopAdmission: openAdmission({
            chatGptReadonlyTask: () => false,
            directChatStart: () => false,
            chatGptAttachmentTask: () => false,
            workspaceEdit: () => false,
            codexAgent: () => false,
            hostCheck: () => false,
            connectorStart: () => false,
            engineRestart: () => false,
            engineDown: () => false,
          }),
          setStartInFlight: () => {},
          operationsStore: () => ({ record() {} }) as never,
          configurationFailure: (error) => ({
            ok: false,
            error,
            snapshot: held,
          }),
          observeStatus: () => {},
        });
        const f = fixture();
        const c = new WindowController({
          ...f.api,
          configure: vi.fn(async (sent) =>
            sent.kind === "connector.save-and-connect"
              ? main.saveAndConnect(sent, () => {})
              : sent.kind === "connector.start"
                ? main.start(false)
                : { ok: true as const, snapshot: held },
          ),
        });
        await c.start();
        await c.configure(
          kind === "connector.start"
            ? { kind }
            : {
                kind,
                operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
                buildId: c.getSnapshot().buildId!,
                tunnelId: settings.connectors.secureMcp!.tunnelId!,
                runtimeKey: "synthetic-private-key",
              },
          `settings:${kind}:`,
        );
        const seen: WindowSnapshot = {
          ...c.getSnapshot(),
          status: "current",
          runtime: "ready",
          configuration: held,
        };
        expect(setupStepCheck(seen, "connection")).toMatchObject({
          state: "refused",
          cause: sentences[command as keyof typeof answers],
        });
        expect(commandAllowed(seen, "connector.save-and-connect")).toBe(true);
        c.dispose();
      },
    );
  },
);
