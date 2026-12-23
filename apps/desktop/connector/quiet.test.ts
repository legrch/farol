import { describe, expect, it } from "vitest";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { DesktopAdmission } from "../host/admission";
import { AuthorityTransitionReservation } from "../host/transition";
import { createQuietConnector } from "./quiet";

function build(
  options: Readonly<{
    running?: boolean;
    runtime?: string;
    stop?: () => Promise<void>;
    saved?: boolean;
  }> = {},
) {
  const log: string[] = [];
  const admission = new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    computer: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  });
  const transitions = new AuthorityTransitionReservation();
  const quiet = createQuietConnector({
    configuration: () => ({
      snapshot: () => ({
        status: "ready",
        settings: {
          connectors: {
            secureMcp: {
              runtime: options.runtime ? { state: options.runtime } : null,
            },
          },
        } as unknown as ProductSettings,
      }),
      recordSecureMcpDrained: (async () => {
        log.push("saved");
        return { ok: options.saved ?? true };
      }) as never,
    }),
    desktopAdmission: admission,
    authorityTransitions: transitions,
    codexAgentOperationActive: () => false,
    connectorStartInFlight: () => null,
    connector: () => ({
      isRunning: () => options.running ?? false,
      hasUnresolvedEffect: () => false,
    }),
    coreAvailable: () => true,
    stopConnector: async () => {
      log.push(
        `stop:${admission.occupied("connector-task")}:${transitions.current() !== null}`,
      );
      await options.stop?.();
    },
  });
  const drain = () =>
    quiet.drain(
      (work) => work(),
      () => log.push("stopped"),
    );
  return { admission, transitions, log, drain };
}

const free = (f: ReturnType<typeof build>) =>
  !f.admission.occupied("connector-task") && f.transitions.current() === null;

describe("the confirmed drain Farol makes for itself", () => {
  it("stops under both reservations and saves what is owed", async () => {
    const f = build({ running: true, runtime: "ready" });
    expect(await f.drain()).toBe("done");
    expect(f.log).toEqual(["stop:true:true", "stopped", "saved"]);
    expect(free(f)).toBe(true);
  });

  it("saves a ready runtime that is not running, and reserves nothing otherwise", async () => {
    const ready = build({ runtime: "ready" });
    expect(await ready.drain()).toBe("done");
    expect(ready.log).toEqual(["saved"]);
    const idle = build({ runtime: "unreachable" });
    idle.transitions.tryReserve("authority-change");
    expect(await idle.drain()).toBe("done");
    expect(idle.log).toEqual([]);
  });

  it("saves nothing behind an unconfirmed stop, and says an unsaved one", async () => {
    const unconfirmed = build({
      running: true,
      stop: async () => {
        throw new Error("CONNECTOR_STOP_UNCONFIRMED");
      },
    });
    expect(await unconfirmed.drain()).toBe("unconfirmed");
    expect(unconfirmed.log).toEqual(["stop:true:true"]);
    expect(free(unconfirmed)).toBe(true);
    const unsaved = build({ running: true, saved: false });
    expect(await unsaved.drain()).toBe("unsaved");
    expect(free(unsaved)).toBe(true);
  });

  it("releases the first reservation when the connector's lane is taken", async () => {
    const f = build({ running: true });
    // The owner's Stop holds the lane.
    const lane = f.admission.reserveAdmitted("connector-task");
    expect(await f.drain()).toBe("busy");
    expect(f.log).toEqual([]);
    expect(f.transitions.current()).toBeNull();
    lane.release();
    expect(await f.drain()).toBe("done");
    expect(free(f)).toBe(true);
  });

  it("is busy while another authority change holds the reservation", async () => {
    const f = build({ running: true });
    f.transitions.tryReserve("authority-change");
    expect(await f.drain()).toBe("busy");
    expect(f.log).toEqual([]);
  });
});
