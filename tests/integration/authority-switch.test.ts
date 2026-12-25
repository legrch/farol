// The desktop's facts, holds and changes of the authority over the real core:
// what Go admits of them, what each side does as the desktop quits, runs an
// Agent or loses its core, and that no refusal writes anything. No connector,
// provider or account is involved.
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";

import { DesktopFactsBridge } from "../../apps/desktop/bridge/facts";
import { createAuthorityCommands } from "../../apps/desktop/configuration/authority";
import {
  ProductConfigurationService,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { createWorkspaceHost } from "../../apps/desktop/configuration/workspace";
import { createDesktopAuthority } from "../../apps/desktop/host/authority";
import { createDesktopFacts } from "../../apps/desktop/host/facts";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../src/pkg/product-settings/contract";
import {
  buildEngine,
  startSettingsCore,
  stopSettingsCore,
} from "../support/rules";
import type { SettingsCore } from "../support/settings";

const roots: string[] = [];
const cores = new Set<SettingsCore>();
const built: string[] = [];
afterAll(async () => {
  for (const root of built) await fs.rm(root, { recursive: true, force: true });
});
afterEach(async () => {
  for (const core of cores) await stopSettingsCore(core);
  cores.clear();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

// A folder is verified only by a build with an identity of its own.
let engine: ReturnType<typeof buildEngine>;
beforeAll(async () => {
  const directory = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-authority-build-")),
  );
  built.push(directory);
  engine = buildEngine(directory, "c".repeat(64));
}, 120_000);

const failure = (error: string) =>
  ({ ok: false, error }) as unknown as ProductConfigurationResult;
const no = () => false;
const none = {
  chatGptReadonlyTask: no,
  directChatStart: no,
  workspaceEdit: no,
  codexAgent: no,
  hostCheck: no,
  connectorStart: no,
  engineRestart: () => false,
  engineDown: () => false,
};

/** The desktop as the host composes it, over a core that can be replaced. */
async function desktop() {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-authority-")),
  );
  roots.push(root);
  const service = new ProductConfigurationService(
    new ProductSettingsStore({ root }),
  );
  await service.initialize();
  const state = { agent: false, opened: true };
  let core: SettingsCore | null = null;
  let link: DesktopFactsBridge | null = null;
  async function start() {
    const shown = service.snapshot();
    if (shown.status !== "ready") throw new Error("settings");
    core = await startSettingsCore(root, shown.settings.computer.computerId, {
      untold: true,
      ...engine,
    });
    cores.add(core);
    link = new DesktopFactsBridge(core.client);
  }
  async function stop() {
    const ended = core!;
    core = null;
    link = null;
    cores.delete(ended);
    await stopSettingsCore(ended);
  }
  await start();
  service.attachDocuments(core!.documents);
  await core!.documents.publish();

  const facts = createDesktopFacts({
    link: () => link,
    measure: () =>
      state.opened
        ? {
            quit: admission.quitInProgress,
            update: admission.installedUpdateAdmission,
            agent: state.agent,
            configuring: admission.configurationRequests > 0,
            fresh: true,
          }
        : null,
  });
  const admission: DesktopAdmission = new DesktopAdmission(
    none,
    facts,
    () => () => undefined,
  );
  // Two callers that share Go but no reservation of the desktop's: what one
  // excludes of the other, Go excludes.
  const caller = () => {
    const authority = createDesktopAuthority({
      link: () => core?.documents ?? null,
      facts,
      agentRunning: () => state.agent,
      warn: () => undefined,
    });
    const commands = createAuthorityCommands({
      configuration: () => service,
      configurationFailure: failure,
      authority,
    });
    return {
      hold: authority.hold,
      change: authority.change,
      rename: (name: string) =>
        commands.change({ kind: "computer.rename", name }, "rename", { name }),
    };
  };
  const name = () => {
    const shown = service.snapshot();
    return shown.status === "ready" ? shown.settings.computer.name : null;
  };
  const saved = async () =>
    JSON.parse(await fs.readFile(path.join(root, "config.json"), "utf8"))
      .computer.name;
  // A folder of the owner that this build verified.
  async function bound() {
    const folder = path.join(root, "project");
    await fs.mkdir(folder);
    const { dev, ino } = await fs.lstat(folder, { bigint: true });
    const picked = {
      answer: "chosen",
      root: folder,
      label: "project",
      identity: { device: String(dev), inode: String(ino) },
    } as const;
    await facts.changed();
    const { change } = caller();
    const added = await change(
      { kind: "computer.add-workspace" } as ProductConfigurationCommand,
      { add: { picked, access: "read" } },
    );
    const workspaceId = added.answer?.workspaceId;
    if (workspaceId === undefined) throw new Error(added.code);
    const verified = await change(
      { kind: "computer.verify-workspace", workspaceId },
      { verify: { workspaceId } },
    );
    expect(verified.code).toBeUndefined();
    return workspaceId;
  }
  const launchCheck = () =>
    createWorkspaceHost({
      folderLink: () => core?.documents ?? null,
      facts,
    } as unknown as Parameters<
      typeof createWorkspaceHost
    >[0]).withdrawDriftedWorkspaceChecksAtLaunch();
  return {
    state,
    facts,
    admission,
    caller,
    name,
    saved,
    start,
    stop,
    bound,
    launchCheck,
  };
}

describe("a change of the authority over the real core", () => {
  it("is made once Go holds the facts, and the window shows it", async () => {
    const d = await desktop();
    const before = d.name();
    d.state.opened = false;
    await expect(d.caller().rename("Early")).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    await expect(d.saved()).resolves.toBe(before);

    d.state.opened = true;
    await expect(d.caller().rename("Study")).resolves.toMatchObject({
      ok: true,
    });
    expect(d.name()).toBe("Study");
    await expect(d.saved()).resolves.toBe("Study");
  });

  it("is refused while an Agent works, and made after it ended", async () => {
    const d = await desktop();
    const before = d.name();
    d.state.agent = true;
    await expect(d.caller().rename("No")).resolves.toMatchObject({
      ok: false,
      error: "CODEX_HOST_TASK_IN_PROGRESS",
    });
    await expect(d.saved()).resolves.toBe(before);
    d.state.agent = false;
    await expect(d.caller().rename("Yes")).resolves.toMatchObject({ ok: true });
  });

  it("is refused under an Agent's admission, which says what runs after it", async () => {
    const d = await desktop();
    const held = await d.caller().hold("agent");
    if (!held.held) throw new Error(held.code);
    await expect(d.caller().rename("No")).resolves.toMatchObject({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    await expect(d.caller().hold("agent")).resolves.toMatchObject({
      held: false,
      status: "refused",
      heldBy: "agent-admission",
    });
    // The admission ended with an Agent that runs: no moment is between.
    d.state.agent = true;
    await held.release();
    await expect(d.caller().rename("No")).resolves.toMatchObject({
      error: "CODEX_HOST_TASK_IN_PROGRESS",
    });
    d.state.agent = false;
    await expect(d.caller().rename("Yes")).resolves.toMatchObject({ ok: true });
  });

  it("is refused once an update or Quit was told, which only the update may hold", async () => {
    const d = await desktop();
    const update = d.admission.enterUpdate()!;
    await expect(d.admission.told()).resolves.toBe(true);
    await expect(d.caller().rename("No")).resolves.toMatchObject({
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    const refused = await d.caller().hold("agent");
    expect(refused.held).toBe(false);
    const held = await d.caller().hold("update");
    if (!held.held) throw new Error(held.code);
    // Called off after Go was closed: it opens again.
    await held.release();
    update.release();
    await expect(d.caller().rename("Again")).resolves.toMatchObject({
      ok: true,
    });

    d.admission.beginQuit();
    await expect(d.admission.told()).resolves.toBe(true);
    await expect(d.caller().rename("No")).resolves.toMatchObject({
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    await expect(d.saved()).resolves.toBe("Again");
  });

  it("keeps an update out over a task or an edit, and the next one out under it", async () => {
    const d = await desktop();
    await expect(d.admission.told()).resolves.toBe(true);
    for (const kind of [
      "chatgpt-task",
      "codex-host-task",
      "workspace-mutation",
    ] as const) {
      const work = d.admission.acquire(kind)!;
      await expect(work.refusal()).resolves.toBeNull();
      await d.admission.settled();
      const refused = await d.caller().hold("update");
      expect(refused).toMatchObject({
        held: false,
        status: "refused",
        code: "UPDATE_WORK_PENDING",
      });
      // Its end is heard before the next question, however soon that comes.
      work.release();
      await d.admission.settled();
      const held = await d.caller().hold("update");
      if (!held.held) throw new Error(held.code);
      const next = d.admission.acquire(kind)!;
      await expect(next.refusal()).resolves.toBe(
        "AUTHORITY_CHANGE_IN_PROGRESS",
      );
      next.release();
      await held.release();
      const after = d.admission.acquire(kind)!;
      await expect(after.refusal()).resolves.toBeNull();
      after.release();
    }
  });

  it("lets an update in over a settings request that ended and work that yields", async () => {
    const d = await desktop();
    let finish!: () => void;
    const request = d.admission.withConfigurationRequest(
      () => new Promise<void>((resolve) => (finish = resolve)),
    );
    await expect(d.caller().hold("update")).resolves.toMatchObject({
      held: false,
      code: "UPDATE_WORK_PENDING",
    });
    finish();
    await request;
    const work = d.admission.reserveAdmitted("codex-host-task", null, true);
    await expect(work.refusal()).resolves.toBeNull();
    // Quit closed the desktop, and the check that yields still runs here.
    d.admission.beginQuit();
    await d.admission.settled();
    const held = await d.caller().hold("update");
    if (!held.held) throw new Error(held.code);
    await held.release();
    work.release();
  });

  it("is closed in the next core until that one is told, and nothing is held there", async () => {
    const d = await desktop();
    const held = await d.caller().hold("agent");
    expect(held.held).toBe(true);
    await d.stop();
    await expect(d.caller().rename("No")).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
    await d.start();
    d.state.opened = false;
    await expect(d.facts.enter("chatgpt-task")).resolves.toEqual({
      entered: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    d.state.opened = true;
    // The hold ended with the core that had it.
    await expect(d.caller().hold("agent")).resolves.toMatchObject({
      held: true,
    });
    if (held.held) await held.release();
  });
});

describe("the launch check of the folders over the real core", () => {
  it("settles a bound folder that is still there", async () => {
    const d = await desktop();
    await d.bound();
    await expect(d.launchCheck()).resolves.toBe(true);
  });

  it("settles nothing over facts Go does not hold", async () => {
    const d = await desktop();
    await d.bound();
    d.state.opened = false;
    await expect(d.launchCheck()).resolves.toBe(false);
  });
});

describe("a task of the desktop over the real core", () => {
  it("takes a folder away beside the check this window runs", async () => {
    const d = await desktop();
    const workspaceId = await d.bound();
    // The check keeps the window until its Send settles.
    const window = d.admission.reserveAdmitted("connector-task");
    const check = await d.caller().hold("check");
    if (!check.held) throw new Error(check.code);
    await expect(
      d.caller().change(
        { kind: "computer.remove-workspace", workspaceId },
        {
          change: {
            kind: "remove",
            now: new Date().toISOString(),
            input: JSON.stringify({ workspaceId }),
          },
        },
      ),
    ).resolves.toMatchObject({ status: "done" });
    window.release();
    await check.release();
  });

  it("is entered while the desktop is open, and refused once it quits", async () => {
    const d = await desktop();
    await d.facts.changed();
    const task = d.admission.acquire("chatgpt-task")!;
    await expect(task.refusal()).resolves.toBeNull();
    task.release();
    const next = d.admission.acquire("workspace-mutation")!;
    await expect(next.refusal()).resolves.toBeNull();
    d.admission.beginQuit();
    next.release();
    await d.admission.told();
    await expect(d.facts.enter("codex-host-task")).resolves.toEqual({
      entered: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
  });
});
