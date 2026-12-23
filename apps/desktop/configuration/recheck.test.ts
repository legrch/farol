import { describe, expect, it } from "vitest";
import {
  ProductSettingsSchema,
  type ProductConfigurationCommand,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import { DesktopAdmission } from "../host/admission";
import { AuthorityTransitionReservation } from "../host/transition";
import { createMarkRecheck, type MarkRecheckPorts } from "./recheck";

// The check over fake owners and the real admission and transition
// reservations. The writer's own revision fence is proven over the real
// settings service in tests/integration/product-configuration.test.ts.

const buildId = "a".repeat(64);
const at = "2026-10-01T01:00:00.000Z";
const written = "00000000-0000-4000-8000-000000000002";
const other = "00000000-0000-4000-8000-000000000003";
const identity = { device: "5", inode: "98" };

function access(computerGeneration: number) {
  return {
    buildId,
    computerGeneration,
    verifiedAt: at,
    rootIdentity: identity,
  };
}

function witness(workspaceId = written) {
  return {
    profile: "preview",
    configRevision: 7,
    workspaceId,
    runtimeGeneration: "c".repeat(64),
    buildId,
    protocol: "workspace/v1",
    verifiedAt: at,
  };
}

function ready(): ProductSettings {
  const step = {
    visited: true,
    skipped: false,
    configured: true,
    reachable: "reachable",
    verified: null,
    needsAction: null,
    unavailable: null,
    outcomeUnknown: false,
  };
  const folder = (workspaceId: string, label: string) => ({
    workspaceId,
    root: `/approved/${label}`,
    label,
    access: "write",
    excludedPaths: [],
    rootIdentity: identity,
    accessCheck: access(7),
  });
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 9,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000001",
      generation: 7,
      name: "Fixture Mac",
      commands: "verification",
      workspaces: [folder(other, "other"), folder(written, "written")],
    },
    setup: {
      chatgpt: step,
      connect: step,
      hosts: step,
      verify: step,
      computer: { ...step, verified: witness() },
    },
    connectors: {
      secureMcp: {
        generation: 3,
        profile: "farol",
        credential: "stored",
        tunnelId: "tunnel_fixture",
        tunnelClient: {
          executablePath: "/selected/tunnel-client",
          executableSha256: "b".repeat(64),
          version: "1.0.0",
          protocol: "openai-tunnel-client/v1",
          verifiedAt: at,
        },
        runtime: {
          state: "ready",
          connectorGeneration: 3,
          computerGeneration: 7,
          runtimeGeneration: "c".repeat(64),
          buildId,
          observedAt: at,
        },
        attachment: null,
      },
    },
  });
}

function markUnknown(settings: ProductSettings): void {
  settings.revision++;
  settings.setup.computer = {
    ...settings.setup.computer,
    reachable: "unknown",
    verified: null,
    needsAction: "Farol is checking folder access.",
    outcomeUnknown: true,
  };
}

function pendingWork() {
  return {
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    computer: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  };
}

function world(options: { running?: boolean; marked?: boolean } = {}) {
  const settings = ready();
  if (options.marked ?? true) markUnknown(settings);
  const state = {
    settings,
    running: options.running ?? false,
    core: true,
    agent: false,
    starting: null as Promise<void> | null,
    unresolved: false,
    measured: identity as typeof identity | null,
    answer: (async () => "passed") as () => Promise<"passed" | "failed">,
    stop: async () => {},
  };
  const commands: ProductConfigurationCommand[] = [];
  const log: string[] = [];
  const retries: (() => void)[] = [];
  const cancelled: number[] = [];
  const desktopAdmission = new DesktopAdmission(pendingWork());
  const authorityTransitions = new AuthorityTransitionReservation();

  const ports: MarkRecheckPorts = {
    configuration: () => ({
      snapshot: () => ({
        status: "ready" as const,
        settings: structuredClone(state.settings),
      }),
      recordFolderAccessCheck: (async (workspaceId: string) => {
        log.push(`withdraw:${workspaceId}`);
        state.settings.revision++;
        state.settings.computer.workspaces.find(
          (folder) => folder.workspaceId === workspaceId,
        )!.accessCheck = null;
        return { ok: true };
      }) as never,
    }),
    buildId: () => buildId,
    desktopAdmission,
    authorityTransitions,
    codexAgentOperationActive: () => state.agent,
    connectorStartInFlight: () => state.starting,
    connector: () => ({
      isRunning: () => state.running,
      hasUnresolvedEffect: () => state.unresolved,
    }),
    coreAvailable: () => state.core,
    measuredRootIdentity: async () => state.measured,
    command: async (command) => {
      commands.push(command);
      log.push(command.kind);
      if (command.kind !== "computer.verify-workspace") return { ok: true };
      const answer = await state.answer();
      // As the writer does: a result for an older document is not recorded.
      if (
        command.expectedRevision !== undefined &&
        command.expectedRevision !== state.settings.revision
      )
        return { ok: false };
      if (answer === "failed") return { ok: false };
      state.settings.revision++;
      state.settings.setup.computer = {
        ...state.settings.setup.computer,
        reachable: "reachable",
        verified: witness(command.workspaceId),
        needsAction: null,
        outcomeUnknown: false,
      };
      return { ok: true };
    },
    stopConnector: async () => {
      log.push("drain");
      await state.stop();
      state.running = false;
    },
    startConnector: async () => {
      log.push("start");
      state.running = true;
      return { ok: true };
    },
    changed: () => {},
    later: (work) => {
      retries.push(work);
      return () => cancelled.push(retries.indexOf(work));
    },
  };
  const recheck = createMarkRecheck(ports);
  const command = (kind: string) =>
    recheck.around({ kind }, async () => ({ ok: true }));
  const verifications = () =>
    commands.filter((sent) => sent.kind === "computer.verify-workspace");
  const marked = () => state.settings.setup.computer.outcomeUnknown;
  const checks = () =>
    state.settings.computer.workspaces.filter((folder) => folder.accessCheck)
      .length;
  return {
    ports: ports as {
      -readonly [K in keyof MarkRecheckPorts]: MarkRecheckPorts[K];
    },
    state,
    log,
    commands,
    retries,
    cancelled,
    desktopAdmission,
    authorityTransitions,
    recheck,
    command,
    verifications,
    marked,
    checks,
  };
}

// The check runs after the command's reply, on its own.
const flush = async () => {
  for (let turn = 0; turn < 20; turn++)
    await new Promise((resolve) => setImmediate(resolve));
};

function held<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => (resolve = done));
  return { promise, resolve };
}

describe("unknown file mark check", () => {
  it("answers the command first, then verifies the written folder and clears the mark", async () => {
    const w = world({ marked: false });
    const reply = await w.recheck.around(
      { kind: "computer.apply-workspace-edit" },
      async () => {
        markUnknown(w.state.settings);
        w.state.settings.computer.pendingEdit = {
          workspaceId: written,
        } as never;
        return { ok: false, error: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" };
      },
    );
    expect(reply.error).toBe("WORKSPACE_MUTATION_OUTCOME_UNKNOWN");
    await flush();
    // The record the window still has to take up is not checked over.
    expect(w.verifications()).toEqual([]);

    w.state.settings.computer.pendingEdit = null;
    w.state.settings.revision++;
    const revision = w.state.settings.revision;
    await w.command("computer.acknowledge-workspace-edit");
    await flush();
    // Only the check is ever sent: no write, no journal or ledger command.
    expect(w.commands).toEqual([
      {
        kind: "computer.verify-workspace",
        workspaceId: written,
        expectedRevision: revision,
      },
    ]);
    expect(w.marked()).toBe(false);
  });

  it("keeps the mark after a failed check, tries once more after the delay, then shows the access problem", async () => {
    const w = world();
    w.state.answer = async () => "failed";
    await w.recheck.settle();
    expect(w.marked()).toBe(true);
    expect(w.verifications()).toHaveLength(1);
    expect(w.retries).toHaveLength(1);
    expect(w.checks()).toBe(2);
    // Nothing else tries while the retry is waiting.
    await w.command("computer.list-workspace");
    await flush();
    expect(w.verifications()).toHaveLength(1);

    w.retries[0]!();
    await flush();
    expect(w.verifications()).toHaveLength(2);
    expect(w.marked()).toBe(true);
    expect(w.checks()).toBe(0);
    await w.command("computer.list-workspace");
    await flush();
    expect(w.verifications()).toHaveLength(2);
    expect(w.retries).toHaveLength(1);
  });

  it("counts a check for nothing when a second unknown write lands during it", async () => {
    const w = world();
    const first = held<"passed">();
    w.state.answer = () => first.promise;
    const settled = w.recheck.settle();
    await flush();
    markUnknown(w.state.settings);
    // A second command during the check starts no second one.
    await w.command("computer.apply-workspace-edit");
    await flush();
    expect(w.verifications()).toHaveLength(1);
    first.resolve("passed");
    await settled;
    expect(w.marked()).toBe(true);
    w.state.answer = async () => "passed";
    w.retries[0]!();
    await flush();
    expect(w.marked()).toBe(false);
  });

  it("looks again after a check for a mark recorded while it finished", async () => {
    const w = world({ running: true });
    const started = held<void>();
    const start = w.ports.startConnector;
    w.ports.startConnector = async () => {
      await started.promise;
      return start();
    };
    const settled = w.recheck.settle();
    await flush();
    markUnknown(w.state.settings);
    await w.command("computer.apply-workspace-edit");
    started.resolve();
    await settled;
    await flush();
    expect(w.verifications()).toHaveLength(2);
    expect(w.marked()).toBe(false);
  });

  it("gives a new mark its own two attempts", async () => {
    const w = world();
    await w.recheck.settle();
    expect(w.marked()).toBe(false);
    markUnknown(w.state.settings);
    await w.recheck.settle();
    expect(w.marked()).toBe(false);
    expect(w.verifications()).toHaveLength(2);
  });

  it("drops the waiting retry once the owner has settled the mark", async () => {
    const w = world();
    w.state.answer = async () => "failed";
    await w.recheck.settle();
    w.state.settings.setup.computer.outcomeUnknown = false;
    await w.recheck.settle();
    expect(w.cancelled).toEqual([0]);
  });

  it("does nothing without a mark", async () => {
    const w = world({ marked: false, running: true });
    expect(await w.recheck.settle(true)).toBe(false);
    expect(w.log).toEqual([]);
  });

  it("stops a running connector, verifies, then starts it again", async () => {
    const w = world({ running: true });
    await w.recheck.settle();
    expect(w.log).toEqual(["drain", "computer.verify-workspace", "start"]);
    expect(w.desktopAdmission.occupied("connector-task")).toBe(false);
    expect(w.authorityTransitions.current()).toBeNull();
  });

  it("leaves the connector stopped after a failed check", async () => {
    const w = world({ running: true });
    w.state.answer = async () => "failed";
    await w.recheck.settle();
    w.retries[0]!();
    await flush();
    expect(w.log).not.toContain("start");
  });

  it("starts the connector it owes when the retry passes", async () => {
    const w = world({ running: true });
    w.state.answer = async () => "failed";
    await w.recheck.settle();
    w.state.answer = async () => "passed";
    w.retries[0]!();
    await flush();
    expect(w.log.at(-1)).toBe("start");
  });

  it("starts no connector that was not running", async () => {
    const w = world();
    expect(await w.recheck.settle()).toBe(false);
    expect(w.marked()).toBe(false);
    expect(w.log).toEqual(["computer.verify-workspace"]);
  });

  it("settles a saved mark at start and resumes the previous connection", async () => {
    const w = world();
    expect(await w.recheck.settle(true)).toBe(true);
    expect(w.marked()).toBe(false);
    expect(w.log).toEqual(["computer.verify-workspace", "start"]);
  });

  it("starts no connection at start that the owner had stopped", async () => {
    const w = world();
    w.state.settings.connectors.secureMcp.runtime = null;
    expect(await w.recheck.settle(true)).toBe(false);
    expect(w.marked()).toBe(false);
    expect(w.log).not.toContain("start");
  });

  it("does not stop a connector it could not give back, and checks once it is gone", async () => {
    const w = world({ running: true });
    w.state.settings.connectors.secureMcp.runtime = null;
    await w.recheck.settle();
    expect(w.log).toEqual([]);
    expect(w.marked()).toBe(true);
    w.state.running = false;
    await w.recheck.settle();
    expect(w.marked()).toBe(false);
  });

  it("never repeats an unconfirmed stop, and checks nothing behind it", async () => {
    const w = world({ running: true });
    w.state.stop = async () => {
      throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    };
    await w.recheck.settle();
    await w.recheck.settle();
    expect(w.log.filter((entry) => entry === "drain")).toHaveLength(1);
    expect(w.verifications()).toEqual([]);
    expect(w.marked()).toBe(true);
  });

  type World = ReturnType<typeof world>;
  it.each<[string, (w: World) => () => void]>([
    [
      "a file write is running",
      (w) => w.desktopAdmission.reserveAdmitted("workspace-mutation").release,
    ],
    [
      "a connector task is running",
      (w) => w.desktopAdmission.reserveAdmitted("connector-task").release,
    ],
    [
      "another authority change holds the reservation",
      (w) => w.authorityTransitions.tryReserve("authority-change")!.release,
    ],
    [
      "a delivered edit is not yet taken up",
      (w) => {
        w.state.settings.computer.pendingEdit = {
          workspaceId: written,
        } as never;
        return () => (w.state.settings.computer.pendingEdit = null);
      },
    ],
    [
      "an Agent is working",
      (w) => {
        w.state.agent = true;
        return () => (w.state.agent = false);
      },
    ],
    [
      "the connector is starting",
      (w) => {
        w.state.starting = Promise.resolve();
        return () => (w.state.starting = null);
      },
    ],
    [
      "a connector effect is unconfirmed",
      (w) => {
        w.state.unresolved = true;
        return () => (w.state.unresolved = false);
      },
    ],
    [
      "the Go core is lost",
      (w) => {
        w.state.core = false;
        return () => (w.state.core = true);
      },
    ],
    [
      "the connector record is uncertain",
      (w) => {
        const runtime = w.state.settings.connectors.secureMcp.runtime!;
        w.state.settings.connectors.secureMcp.runtime = {
          ...runtime,
          state: "outcome_unknown",
        };
        return () => (w.state.settings.connectors.secureMcp.runtime = runtime);
      },
    ],
  ])("waits while %s, without spending an attempt", async (_name, hold) => {
    const w = world();
    const release = hold(w);
    await w.recheck.settle();
    expect(w.log).toEqual([]);
    release();
    await w.command("computer.list-workspace");
    await flush();
    expect(w.marked()).toBe(false);
  });

  it("starts no check once Quit or an update has closed admission", async () => {
    const quit = world();
    quit.desktopAdmission.beginQuit();
    await quit.recheck.settle(true);
    expect(quit.log).toEqual([]);
    const update = world();
    update.desktopAdmission.enterUpdate();
    await update.recheck.settle(true);
    expect(update.log).toEqual([]);
  });

  it("starts no connector when Quit arrives during the check", async () => {
    const w = world({ running: true });
    const answer = held<"passed">();
    w.state.answer = () => answer.promise;
    const settled = w.recheck.settle();
    await flush();
    w.desktopAdmission.beginQuit();
    answer.resolve("passed");
    expect(await settled).toBe(false);
    expect(w.log).not.toContain("start");
  });

  it("starts no connector when the owner stops during the check, and again only once asked", async () => {
    const w = world({ running: true });
    const answer = held<"passed">();
    w.state.answer = () => answer.promise;
    const settled = w.recheck.settle();
    await flush();
    await w.command("connector.stop");
    answer.resolve("passed");
    expect(await settled).toBe(false);
    expect(w.marked()).toBe(false);
    expect(w.log).not.toContain("start");

    await w.command("connector.start");
    markUnknown(w.state.settings);
    w.state.running = true;
    w.state.answer = async () => "passed";
    await w.recheck.settle();
    await flush();
    expect(w.log).toContain("start");
  });

  it("makes the owner's Stop that met the drain, and starts nothing", async () => {
    const w = world({ running: true });
    const drain = held<void>();
    w.state.stop = () => drain.promise;
    const settled = w.recheck.settle();
    await flush();
    await w.command("connector.stop");
    drain.resolve();
    await settled;
    expect(w.commands[0]).toEqual({ kind: "connector.stop" });
    expect(w.marked()).toBe(false);
    expect(w.log).not.toContain("start");
  });

  it("keeps the mark when the core is lost during the check", async () => {
    const w = world();
    w.state.answer = async () => {
      w.state.core = false;
      throw new Error("COMPUTER_UNAVAILABLE");
    };
    await w.recheck.settle();
    expect(w.marked()).toBe(true);
    w.retries[0]!();
    await flush();
    expect(w.verifications()).toHaveLength(1);
    w.state.core = true;
    w.state.answer = async () => "passed";
    await w.recheck.settle();
    expect(w.marked()).toBe(false);
  });

  it.each([
    ["is another directory", { device: "5", inode: "99" }],
    ["cannot be measured", null],
  ])(
    "checks nothing when the folder at the path %s, and shows the access problem",
    async (_name, measured) => {
      const w = world({ running: true });
      w.state.measured = measured;
      await w.recheck.settle();
      expect(w.verifications()).toEqual([]);
      // No check is withdrawn while a connector still holds the grant.
      expect(w.log).toEqual([
        "drain",
        `withdraw:${other}`,
        `withdraw:${written}`,
      ]);
      expect(w.marked()).toBe(true);
      expect(w.checks()).toBe(0);
    },
  );

  it("checks a folder whose device number alone moved at a reboot", async () => {
    const w = world();
    w.state.measured = { device: "6", inode: "98" };
    await w.recheck.settle();
    expect(w.marked()).toBe(false);
  });

  it("checks nothing once the owner has changed the saved access", async () => {
    const w = world();
    w.state.answer = async () => "failed";
    await w.recheck.settle();
    w.state.settings.computer.workspaces[0]!.access = "read";
    w.retries[0]!();
    await flush();
    expect(w.verifications()).toHaveLength(1);
    expect(w.marked()).toBe(true);
  });

  it("binds no unbound folder", async () => {
    const w = world();
    for (const folder of w.state.settings.computer.workspaces)
      delete folder.rootIdentity;
    await w.recheck.settle();
    expect(w.verifications()).toEqual([]);
  });

  it("runs one check at a time", async () => {
    const w = world();
    const answer = held<"passed">();
    w.state.answer = () => answer.promise;
    const first = w.recheck.settle();
    const second = w.recheck.settle();
    expect(second).toBe(first);
    await flush();
    answer.resolve("passed");
    await first;
    expect(w.verifications()).toHaveLength(1);
  });
});
