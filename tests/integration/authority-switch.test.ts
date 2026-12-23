// The desktop's facts, holds and changes of the authority over the real core:
// what Go admits of them, what each side does as the desktop quits, runs an
// Agent or loses its core, and that no refusal writes anything. No connector,
// provider or account is involved.
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { DesktopFactsBridge } from "../../apps/desktop/bridge/facts";
import { createAuthorityCommands } from "../../apps/desktop/configuration/authority";
import {
  ProductConfigurationService,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { createDesktopAuthority } from "../../apps/desktop/host/authority";
import { createCell } from "../../apps/desktop/host/cell";
import { createDesktopFacts } from "../../apps/desktop/host/facts";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../src/pkg/product-settings/contract";
import { startSettingsCore, stopSettingsCore } from "../support/rules";
import type { SettingsCore } from "../support/settings";

const roots: string[] = [];
const cores = new Set<SettingsCore>();
afterEach(async () => {
  for (const core of cores) await stopSettingsCore(core);
  cores.clear();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

const failure = (error: string) =>
  ({ ok: false, error }) as unknown as ProductConfigurationResult;
const no = () => false;
const none = {
  chatGptReadonlyTask: no,
  directChatStart: no,
  chatGptAttachmentTask: no,
  workspaceEdit: no,
  codexAgent: no,
  hostCheck: no,
  connectorStart: no,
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
  const admission: DesktopAdmission = new DesktopAdmission(none, facts);
  // Two callers that share Go but no reservation of the desktop's: what one
  // excludes of the other, Go excludes.
  const caller = () => {
    const authority = createDesktopAuthority({
      link: () => core?.documents ?? null,
      facts,
      activeKind: createCell<ProductConfigurationCommand["kind"] | null>(null),
      agentRunning: () => state.agent,
      transitions: new AuthorityTransitionReservation(),
      connectorTask: no,
      warn: () => undefined,
    });
    const commands = createAuthorityCommands({
      configuration: () => service,
      configurationFailure: failure,
      authority,
    });
    return {
      hold: authority.hold,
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
  return { state, facts, admission, caller, name, saved, start, stop };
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
    await expect(d.caller().hold("scan")).resolves.toMatchObject({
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
    const refused = await d.caller().hold("scan");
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
    await expect(d.caller().hold("scan")).resolves.toMatchObject({
      held: true,
    });
    if (held.held) await held.release();
  });
});

describe("a task of the desktop over the real core", () => {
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
