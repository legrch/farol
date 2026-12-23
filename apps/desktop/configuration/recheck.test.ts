import type { SettingsRules } from "./policy";
import { goSettingsRules } from "../../../tests/support/rules";
import { describe, expect, it } from "vitest";
import {
  ProductSettingsSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationSnapshot,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import { AuthorityTransitionReservation } from "../host/transition";
import { createMarkRecheck, type MarkRecheckPorts } from "./recheck";
import { openAdmission } from "../../../tests/support/desktop-admission";

// The check over fake owners and the real admission and transition
// reservations: the fake connector start and Stop take and refuse them as the
// product's do. The writer's own revision fence is proven over the real
// settings service in tests/integration/product-configuration.test.ts.

const buildId = "a".repeat(64);
const at = "2026-10-01T01:00:00.000Z";
const written = "00000000-0000-4000-8000-000000000002";
const other = "00000000-0000-4000-8000-000000000003";
const identity = { device: "5", inode: "98" };

function access(computerGeneration: number, build = buildId) {
  return {
    buildId: build,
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

const drainedCode = "CONNECTOR_UPDATE_DRAINED";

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
    start: async () => true,
    withdraws: true,
    // A check whose answer was lost, and the folder whose record reading the
    // settings then shows.
    unconfirmed: false,
    recorded: null as string | null,
  };
  const commands: ProductConfigurationCommand[] = [];
  const log: string[] = [];
  const timers: (() => void)[] = [];
  const cancelled: number[] = [];
  const views: (string | undefined)[] = [];
  const desktopAdmission = openAdmission(pendingWork());
  const authorityTransitions = new AuthorityTransitionReservation();
  const snapshot = (): ProductConfigurationSnapshot => ({
    status: "ready",
    settings: structuredClone(state.settings),
  });
  const folderOf = (workspaceId: string) =>
    state.settings.computer.workspaces.find(
      (folder) => folder.workspaceId === workspaceId,
    )!;
  const runtime = () => state.settings.connectors.secureMcp.runtime;

  async function verify(
    command: Extract<
      ProductConfigurationCommand,
      { kind: "computer.verify-workspace" }
    >,
  ) {
    const answer = await state.answer();
    // As the writer does: a result for an older document is not recorded.
    if (
      command.expectedRevision !== undefined &&
      command.expectedRevision !== state.settings.revision
    )
      return { ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" };
    if (answer === "failed") return { ok: false, error: "WORKSPACE_DENIED" };
    record(command.workspaceId);
    return { ok: true };
  }

  function record(workspaceId: string) {
    state.settings.revision++;
    folderOf(workspaceId).accessCheck = access(7);
    state.settings.setup.computer = {
      ...state.settings.setup.computer,
      reachable: "reachable",
      verified: witness(workspaceId),
      needsAction: null,
      outcomeUnknown: false,
    };
  }

  const ports: MarkRecheckPorts = {
    configuration: () => ({
      snapshot,
      recordFolderAccessCheck: (async (workspaceId: string) => {
        log.push(`withdraw:${workspaceId}`);
        if (!state.withdraws) return { ok: false };
        state.settings.revision++;
        folderOf(workspaceId).accessCheck = null;
        return { ok: true };
      }) as never,
      recordSecureMcpDrained: (async () => {
        log.push("saved");
        const saved = runtime();
        if (saved?.state === "ready") {
          state.settings.revision++;
          state.settings.connectors.secureMcp.runtime = {
            ...saved,
            state: "unreachable",
          };
          state.settings.setup.connect.unavailable = drainedCode;
        }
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
    rules,
    measuredRootIdentity: async () => state.measured,
    command: async (command) => {
      commands.push(command);
      log.push(command.kind);
      return command.kind === "computer.verify-workspace"
        ? verify(command)
        : { ok: true };
    },
    stopConnector: async () => {
      log.push("drain");
      await state.stop();
      state.running = false;
    },
    // The product's start reserves both before it does anything.
    startConnector: async () => {
      log.push("start");
      if (desktopAdmission.occupied("connector-task")) return { ok: false };
      const transition = authorityTransitions.tryReserve("connector-start");
      if (!transition) return { ok: false };
      const admission = desktopAdmission.reserveAdmitted("connector-task");
      try {
        if (!(await state.start())) return { ok: false };
        state.running = true;
        state.settings.revision++;
        state.settings.setup.connect.unavailable = null;
        state.settings.connectors.secureMcp.runtime = {
          ...ready().connectors.secureMcp.runtime!,
        };
        return { ok: true };
      } finally {
        admission.release();
        transition.release();
      }
    },
    cancelConnectorStart: () => log.push("cancel-start"),
    takeUnconfirmedCheck: () => {
      const taken = state.unconfirmed;
      state.unconfirmed = false;
      return taken;
    },
    refreshSettings: async () => {
      log.push("refresh");
      if (state.recorded) record(state.recorded);
    },
    changed: () => views.push(undefined),
    later: (work) => {
      timers.push(work);
      return () => cancelled.push(timers.indexOf(work));
    },
  };
  let recheck = createMarkRecheck(ports);

  const launch = (
    input: Partial<{ previousRunClean: boolean; mayContinue: boolean }> = {},
  ) =>
    recheck.resume(
      {
        environment: "preview",
        buildEnvironment: "preview",
        previousRunClean: input.previousRunClean ?? true,
        buildId,
        snapshot: snapshot(),
      },
      {
        rules,
        current: snapshot,
        mayContinue: () => input.mayContinue ?? true,
        verifyWorkspace: (workspaceId) =>
          ports.command({ kind: "computer.verify-workspace", workspaceId }),
        start: () => ports.startConnector(),
      },
    );
  // Any product command; the reply carries what the window is told.
  const command = (kind: string, run?: () => Promise<{ ok: boolean }>) =>
    recheck.around({ kind }, async () => ({
      ...(run ? await run() : { ok: true }),
      snapshot: snapshot(),
    }));
  // The owner's ordinary Stop: refused while a connector task holds the lane.
  const stop = () =>
    command("connector.stop", async () => {
      if (desktopAdmission.occupied("connector-task")) return { ok: false };
      state.running = false;
      state.settings.revision++;
      state.settings.setup.connect.unavailable = null;
      state.settings.connectors.secureMcp.runtime = null;
      return { ok: true };
    });
  const view = async () => {
    const reply = await command("computer.list-workspace");
    return reply.snapshot.status === "ready"
      ? reply.snapshot.folderCheck
      : undefined;
  };
  return {
    ports: ports as {
      -readonly [K in keyof MarkRecheckPorts]: MarkRecheckPorts[K];
    },
    state,
    log,
    commands,
    timers,
    cancelled,
    views,
    desktopAdmission,
    authorityTransitions,
    launch,
    command,
    stop,
    view,
    restart: () => (recheck = createMarkRecheck(ports)),
    marked: () => state.settings.setup.computer.outcomeUnknown,
    verified: () =>
      commands.flatMap((sent) =>
        sent.kind === "computer.verify-workspace" ? [sent.workspaceId] : [],
      ),
    checks: () =>
      state.settings.computer.workspaces.filter((folder) => folder.accessCheck)
        .length,
    drained: () => state.settings.setup.connect.unavailable === drainedCode,
    folderOf,
  };
}

// The check runs after the command's reply, on its own.
// Go's rules are asked over real frames, so a turn count alone says nothing
// while a question is out.
let asking = 0;
const rules: SettingsRules = async (...question) => {
  asking++;
  try {
    return await goSettingsRules(...question);
  } finally {
    asking--;
  }
};
const flush = async () => {
  do
    for (let turn = 0; turn < 30; turn++)
      await new Promise((resolve) => setImmediate(resolve));
  while (asking > 0);
};

function held<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => (resolve = done));
  return { promise, resolve };
}

type World = ReturnType<typeof world>;

// A session that launched without a mark, then met an unknown edit.
async function edited(options: { running?: boolean } = {}) {
  const w = world({ ...options, marked: false });
  await w.launch({ previousRunClean: false, mayContinue: false });
  markUnknown(w.state.settings);
  return w;
}

describe("unknown file mark: after an edit", () => {
  it("answers the command first, then stops, saves, checks the written folder and starts again", async () => {
    const w = world({ marked: false, running: true });
    await w.launch({ mayContinue: false });
    const reply = await w.command("computer.apply-workspace-edit", async () => {
      markUnknown(w.state.settings);
      w.state.settings.computer.pendingEdit = {
        workspaceId: written,
      } as never;
      return { ok: false };
    });
    expect(reply.snapshot).toMatchObject({ folderCheck: "checking" });
    await flush();
    // The record the window still has to take up is not checked over.
    expect(w.verified()).toEqual([]);
    expect(await w.view()).toBe("waiting");

    w.state.settings.computer.pendingEdit = null;
    w.state.settings.revision++;
    const revision = w.state.settings.revision;
    await w.command("computer.acknowledge-workspace-edit");
    await flush();
    // Only the check is ever sent: no write, no journal or ledger command.
    // The revision is that of the saved drain.
    expect(w.commands).toEqual([
      {
        kind: "computer.verify-workspace",
        workspaceId: written,
        expectedRevision: revision + 1,
        // It confirms what it measured and grants nothing.
        confirms: { rootIdentity: w.folderOf(written).rootIdentity },
      },
    ]);
    expect(w.log).toEqual([
      "drain",
      "saved",
      "computer.verify-workspace",
      "start",
    ]);
    expect(w.marked()).toBe(false);
    expect(w.state.running).toBe(true);
    expect(w.desktopAdmission.occupied("connector-task")).toBe(false);
    expect(w.authorityTransitions.current()).toBeNull();
    expect(await w.view()).toBeUndefined();
  });

  it("starts no connector that was not owed", async () => {
    const w = await edited();
    w.state.settings.connectors.secureMcp.runtime = null;
    await w.command("computer.list-workspace");
    await flush();
    expect(w.marked()).toBe(false);
    expect(w.log).toEqual(["computer.verify-workspace"]);
  });

  it("does not stop a connector it could not give back, and checks once it is gone", async () => {
    const w = await edited({ running: true });
    w.state.settings.connectors.secureMcp.runtime = null;
    expect(await w.view()).toBe("checking");
    await flush();
    expect(w.log).toEqual([]);
    w.state.running = false;
    await w.command("computer.list-workspace");
    await flush();
    expect(w.marked()).toBe(false);
  });

  it("asks again what is busy once Go has answered, before it stops anything", async () => {
    const w = await edited({ running: true });
    w.ports.rules = async (...question) => {
      const answer = await rules(...question);
      w.state.agent = true;
      return answer;
    };
    await w.command("computer.list-workspace");
    await flush();
    expect(w.log).toEqual([]);
    expect(await w.view()).toBe("waiting");
  });

  it("leaves the connector running while Go cannot be asked", async () => {
    const w = await edited({ running: true });
    w.ports.rules = async () => {
      throw new Error("host_settings_policy_unavailable");
    };
    await w.command("computer.list-workspace");
    await flush();
    expect(w.log).toEqual([]);
    expect(await w.view()).toBe("waiting");
  });

  it("goes on to no plain resume once the mark has gone", async () => {
    const w = world({ marked: false });
    await w.launch({ mayContinue: false });
    await w.command("computer.list-workspace");
    await flush();
    expect(w.log).toEqual([]);
  });

  it("does nothing before the launch resume has looked", async () => {
    const w = world();
    await w.command("computer.list-workspace");
    await flush();
    expect(w.log).toEqual([]);
  });
});

describe("unknown file mark: at launch", () => {
  it("saves the previous connection as owed, checks and starts it", async () => {
    const w = world();
    expect(await w.launch()).toBe("started");
    expect(w.marked()).toBe(false);
    expect(w.log).toEqual(["saved", "computer.verify-workspace", "start"]);
  });

  it("starts nothing after an unclean run, and the saved debt is paid by the next launch", async () => {
    const w = world();
    expect(await w.launch({ previousRunClean: false })).toBe("passed");
    expect(w.drained()).toBe(true);
    w.restart();
    expect(await w.launch()).toBe("started");
  });

  it("starts no connection the owner had stopped", async () => {
    const w = world();
    w.state.settings.connectors.secureMcp.runtime = null;
    expect(await w.launch()).toBe("passed");
    expect(w.log).not.toContain("start");
  });

  it("checks the other folders of an older build after the marked one, then starts", async () => {
    const w = world();
    w.folderOf(written).accessCheck = access(7, "d".repeat(64));
    expect(await w.launch()).toBe("started");
    // With no record of the write left, the first folder is the marked one.
    expect(w.verified()).toEqual([other, written]);
  });

  it("answers a refused start and sends it no second time; the next launch does", async () => {
    const w = world();
    w.state.start = async () => false;
    expect(await w.launch()).toBe("start-refused");
    await w.command("computer.list-workspace");
    await flush();
    expect(w.log.filter((entry) => entry === "start")).toHaveLength(1);
    expect(w.drained()).toBe(true);
    w.restart();
    w.state.start = async () => true;
    expect(await w.launch()).toBe("started");
  });
});

describe("unknown file mark: failed check", () => {
  it("tries once more after the delay, then withdraws the checks and keeps the debt", async () => {
    const w = world();
    w.state.answer = async () => "failed";
    expect(await w.launch()).toBe("check-failed");
    expect(w.timers).toHaveLength(1);
    expect(w.checks()).toBe(2);
    // No command cuts the delay short.
    await w.command("computer.list-workspace");
    await flush();
    expect(w.verified()).toHaveLength(1);

    w.timers[0]!();
    await flush();
    expect(w.verified()).toHaveLength(2);
    expect(w.marked()).toBe(true);
    expect(w.checks()).toBe(0);
    expect(w.drained()).toBe(true);
    expect(await w.view()).toBe("failed");
    await flush();
    expect(w.verified()).toHaveLength(2);
    expect(w.timers).toHaveLength(1);
  });

  it.each([
    ["starts the stopped connector", false],
    ["leaves it to the owner who stopped it", true],
  ])("after the owner's own check has passed, %s", async (_, stopped) => {
    const w = await edited({ running: true });
    w.state.answer = async () => "failed";
    await w.command("computer.list-workspace");
    await flush();
    w.timers[0]!();
    await flush();
    expect(await w.view()).toBe("failed");
    expect(w.state.running).toBe(false);
    if (stopped) await w.stop();
    w.state.answer = async () => "passed";
    await w.command("computer.verify-workspace", () =>
      w.ports.command({
        kind: "computer.verify-workspace",
        workspaceId: written,
      }),
    );
    await flush();
    expect(w.marked()).toBe(false);
    expect(w.log.filter((step) => step === "start")).toHaveLength(
      stopped ? 0 : 1,
    );
    expect(w.state.running).toBe(!stopped);
  });

  it("takes a lost reply for a failed check, whatever the settings say", async () => {
    const w = world();
    w.state.answer = async () => {
      w.state.settings.setup.computer.outcomeUnknown = false;
      throw new Error("COMPUTER_UNAVAILABLE");
    };
    expect(await w.launch()).toBe("check-failed");
    expect(w.log).not.toContain("start");
  });

  it.each([
    ["shows the mark gone", written, "started", undefined],
    ["still shows the mark", null, "check-failed", "failed"],
  ])(
    "only reads the settings after a check that may have been recorded, which %s",
    async (_name, recorded, outcome, view) => {
      const w = world();
      w.state.recorded = recorded;
      w.state.answer = async () => {
        w.state.unconfirmed = true;
        return "failed";
      };
      expect(await w.launch()).toBe(outcome);
      // No second check of the same mark, and nothing is withdrawn.
      await w.command("computer.list-workspace");
      await flush();
      expect(w.verified()).toHaveLength(1);
      expect(w.log).toContain("refresh");
      expect(w.timers).toHaveLength(0);
      expect(w.checks()).toBe(2);
      expect(await w.view()).toBe(view);
    },
  );

  it("counts no attempt for a check another write of the settings beat, three times", async () => {
    const w = world();
    w.state.answer = async () => {
      w.state.settings.revision++;
      return "passed";
    };
    await w.launch();
    for (let turn = 0; turn < 8 && w.timers[turn]; turn++) {
      w.timers[turn]!();
      await flush();
    }
    // Three free, then the two attempts.
    expect(w.verified()).toHaveLength(5);
    expect(w.checks()).toBe(0);
  });

  it("asks again whether anything is busy before it withdraws, and owes it until done", async () => {
    const w = world();
    w.state.answer = async () => "failed";
    await w.launch();
    let release = () => {};
    w.state.answer = async () => {
      release =
        w.desktopAdmission.reserveAdmitted("workspace-mutation").release;
      return "failed";
    };
    w.timers[0]!();
    await flush();
    expect(w.checks()).toBe(2);
    expect(await w.view()).toBe("waiting");

    release();
    w.state.withdraws = false;
    await w.command("computer.list-workspace");
    await flush();
    expect(w.checks()).toBe(2);
    expect(await w.view()).toBe("waiting");

    w.state.withdraws = true;
    w.timers.at(-1)!();
    await flush();
    expect(w.checks()).toBe(0);
    expect(w.verified()).toHaveLength(2);
    expect(await w.view()).toBe("failed");
  });

  it.each([
    ["is another directory", { device: "5", inode: "99" }],
    ["cannot be measured", null],
  ])(
    "checks nothing when the folder at the path %s, and shows the access problem",
    async (_name, measured) => {
      const w = await edited({ running: true });
      w.state.measured = measured;
      await w.command("computer.list-workspace");
      await flush();
      expect(w.verified()).toEqual([]);
      // No check is withdrawn while a connector still holds the grant.
      expect(w.log).toEqual([
        "drain",
        "saved",
        `withdraw:${other}`,
        `withdraw:${written}`,
      ]);
      expect(await w.view()).toBe("failed");
    },
  );

  it("checks a folder whose device number alone moved at a reboot", async () => {
    const w = world();
    w.state.measured = { device: "6", inode: "98" };
    await w.launch();
    expect(w.marked()).toBe(false);
  });

  it("binds no unbound folder", async () => {
    const w = world();
    for (const folder of w.state.settings.computer.workspaces)
      delete folder.rootIdentity;
    expect(await w.launch()).toBe("check-failed");
    expect(w.verified()).toEqual([]);
  });

  it("drops the pending delay once the owner's choice has ended the mark", async () => {
    const w = world();
    w.state.answer = async () => "failed";
    await w.launch();
    w.state.settings.setup.computer.outcomeUnknown = false;
    await w.command("computer.set-commands");
    await flush();
    expect(w.cancelled).toEqual([0]);
  });
});

describe("unknown file mark: waiting", () => {
  it.each<[string, boolean, (w: World) => () => void]>([
    [
      "a file write is running",
      false,
      (w) => w.desktopAdmission.reserveAdmitted("workspace-mutation").release,
    ],
    [
      "a connector task is running",
      false,
      (w) => w.desktopAdmission.reserveAdmitted("connector-task").release,
    ],
    [
      "another authority change holds the reservation",
      false,
      (w) => w.authorityTransitions.tryReserve("authority-change")!.release,
    ],
    [
      "a delivered edit is not yet taken up",
      false,
      (w) => {
        w.state.settings.computer.pendingEdit = {
          workspaceId: written,
        } as never;
        return () => (w.state.settings.computer.pendingEdit = null);
      },
    ],
    [
      "an Agent is working",
      false,
      (w) => {
        w.state.agent = true;
        return () => (w.state.agent = false);
      },
    ],
    [
      "the connector is starting",
      false,
      (w) => {
        w.state.starting = Promise.resolve();
        return () => (w.state.starting = null);
      },
    ],
    [
      "the Go core is lost",
      false,
      (w) => {
        w.state.core = false;
        return () => (w.state.core = true);
      },
    ],
    [
      "a ChatGPT task may use the running connector",
      true,
      (w) => w.desktopAdmission.reserveAdmitted("chatgpt-task").release,
    ],
    [
      "a Codex host task may use the running connector",
      true,
      (w) => w.desktopAdmission.reserveAdmitted("codex-host-task").release,
    ],
  ])("waits while %s, spending no attempt", async (_name, running, hold) => {
    const w = world({ running });
    const release = hold(w);
    expect(await w.launch()).toBe("waiting");
    expect(w.log).toEqual([]);
    expect(await w.view()).toBe("waiting");
    // The delay alone looks again, however often it finds the same.
    for (let turn = 0; turn < 3; turn++) {
      w.timers.at(-1)!();
      await flush();
    }
    expect(w.log).toEqual([]);
    release();
    w.timers.at(-1)!();
    await flush();
    expect(w.marked()).toBe(false);
  });

  it.each<[string, (w: World) => void]>([
    ["a connector effect is unconfirmed", (w) => (w.state.unresolved = true)],
    [
      "the connector record is uncertain",
      (w) =>
        (w.state.settings.connectors.secureMcp.runtime!.state =
          "outcome_unknown"),
    ],
  ])("says the stop is not confirmed while %s", async (_name, break_) => {
    const w = world();
    break_(w);
    expect(await w.launch()).toBe("check-failed");
    expect(await w.view()).toBe("stop-unconfirmed");
    expect(w.log).toEqual([]);
  });

  it("never repeats an unconfirmed stop, and checks nothing behind it", async () => {
    const w = await edited({ running: true });
    w.state.stop = async () => {
      throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    };
    await w.command("computer.list-workspace");
    await flush();
    await w.command("computer.list-workspace");
    await flush();
    expect(w.log).toEqual(["drain"]);
    expect(await w.view()).toBe("stop-unconfirmed");
    expect(w.timers).toEqual([]);
    expect(w.desktopAdmission.occupied("connector-task")).toBe(false);
  });

  it("starts no check once Quit or an update has closed admission", async () => {
    const quit = world();
    quit.desktopAdmission.beginQuit();
    expect(await quit.launch()).toBe("skipped");
    expect(quit.log).toEqual([]);
    const update = world();
    update.desktopAdmission.enterUpdate();
    expect(await update.launch()).toBe("skipped");
    expect(update.log).toEqual([]);
  });

  it("starts no connector when Quit arrives during the check", async () => {
    const w = world();
    const answer = held<"passed">();
    w.state.answer = () => answer.promise;
    const launched = w.launch({ mayContinue: false });
    await flush();
    answer.resolve("passed");
    expect(await launched).toBe("passed");
    expect(w.log).not.toContain("start");
  });
});

describe("unknown file mark: the owner's Stop", () => {
  it("cancels an automatic start at once, then stops what it started", async () => {
    const w = world();
    const started = held<boolean>();
    w.state.start = () => started.promise;
    const launched = w.launch();
    await flush();
    // The start holds the real lane, so an ordinary Stop would be refused now.
    expect(w.desktopAdmission.occupied("connector-task")).toBe(true);
    const stopped = w.stop();
    expect(w.log.at(-1)).toBe("cancel-start");
    started.resolve(true);
    expect(await stopped).toMatchObject({ ok: true });
    expect(await launched).toBe("started");
    await flush();
    expect(w.state.running).toBe(false);
    expect(w.state.settings.connectors.secureMcp.runtime).toBeNull();
    expect(w.log.filter((entry) => entry === "start")).toHaveLength(1);
  });

  it("waits for a drain under way, then stops, and nothing starts", async () => {
    const w = await edited({ running: true });
    const drain = held<void>();
    w.state.stop = () => drain.promise;
    await w.command("computer.list-workspace");
    await flush();
    const stopped = w.stop();
    drain.resolve();
    expect(await stopped).toMatchObject({ ok: true });
    await flush();
    expect(w.log).not.toContain("start");
    expect(w.state.settings.connectors.secureMcp.runtime).toBeNull();
    // Nothing is running or owed: the mark is still checked.
    w.timers.at(-1)?.();
    await flush();
    expect(w.marked()).toBe(false);
    expect(w.log).not.toContain("start");
  });

  it("is made at once during the check, and nothing starts", async () => {
    const w = await edited({ running: true });
    const answer = held<"passed">();
    w.state.answer = () => answer.promise;
    await w.command("computer.list-workspace");
    await flush();
    expect(await w.stop()).toMatchObject({ ok: true });
    answer.resolve("passed");
    await flush();
    expect(w.log).not.toContain("start");
    expect(w.log).not.toContain("cancel-start");
  });

  it("holds nothing when the measurement fails while the owner stops", async () => {
    const w = await edited({ running: true });
    const measured = held<typeof identity | null>();
    w.ports.measuredRootIdentity = () => measured.promise;
    await w.command("computer.list-workspace");
    await flush();
    const stopping = held<{ ok: boolean }>();
    let lane = { release: () => {} };
    const stopped = w.command("connector.stop", () => {
      lane = w.desktopAdmission.reserveAdmitted("connector-task");
      return stopping.promise;
    });
    measured.resolve(null);
    await flush();
    expect(w.authorityTransitions.current()).toBeNull();
    expect(w.log).toEqual([]);
    expect(await w.view()).toBe("waiting");
    lane.release();
    w.state.running = false;
    stopping.resolve({ ok: true });
    expect(await stopped).toMatchObject({ ok: true });
    await flush();
    expect(w.authorityTransitions.current()).toBeNull();
    expect(w.desktopAdmission.occupied("connector-task")).toBe(false);
  });

  it("leaves the owner's own start to the ordinary refusal", async () => {
    const w = world({ marked: false });
    await w.launch({ mayContinue: false });
    const admission = w.desktopAdmission.reserveAdmitted("connector-task");
    expect(await w.stop()).toMatchObject({ ok: false });
    expect(w.log).not.toContain("cancel-start");
    admission.release();
  });
});
