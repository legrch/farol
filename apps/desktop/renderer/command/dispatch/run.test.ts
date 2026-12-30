import { published } from "../../../../../tests/fixtures/steps";
import { ProductConfigurationCommandSchema } from "../../../ipc/configuration/contract";
import { describe, expect, it, vi } from "vitest";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { deferred } from "../../../../../tests/renderer/fixture";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import { guideFolder } from "../../computer/folder/update";
import { foldersPage } from "../../computer/folder/model";
import { permitted, type Receipts } from "../admission/permitted";
import { runClassified } from "./run";

const command = { kind: "support.export" } as const;
const id = "settings:support.export:";

function window_(configure: () => Promise<Intent>) {
  const snapshot = {
    status: "current",
    runtime: "ready",
    buildId: "b1",
    destination: { area: "settings", page: "general" },
    intents: {},
    activity: [],

    configuration: null,
  } as unknown as WindowSnapshot;
  const feedback = {
    intents: {},
    pages: {},
    unretained: false,
    changed: vi.fn(),
  } as unknown as Receipts;
  const facade = {
    getSnapshot: () => snapshot,
    configure: vi.fn(configure),
  } as unknown as RendererFacade;
  const composing = { value: false };
  const port = {
    facade,
    feedback,
    pageOf: () => "general" as const,
    composing: () => composing.value,
  };
  return { port, feedback, facade, composing };
}
const applied: Intent = { id, state: "applied", code: null };

describe("runClassified", () => {
  it("allows only checks and withdrawals after delivery and a failed automatic file check", async () => {
    const w = window_(async () => applied);
    const current = w.facade.getSnapshot();
    const settings = guidedSettingsFixture();
    settings.setup.computer.outcomeUnknown = true;
    const edit = "settings:computer.apply-workspace-edit:op";
    Object.assign(current, {
      buildId: fixtureBuildId,
      configuration: {
        ...published(settings, fixtureBuildId),
        folderCheck: "failed",
      },
      deliveredEdits: ["op"],
      intents: {
        [edit]: {
          id: edit,
          state: "unknown",
          code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
        },
      },
    });
    const page = foldersPage(
      current,
      settings,
      { busy: false },
      {
        computerPauseReason: null,
        allowed: (...args) => permitted(w.feedback, current, ...args),
      },
    );
    expect(page.folders[0]).toMatchObject({
      check: null,
      access: { held: "not-allowed" },
      remove: null,
    });
    expect(
      page.commands.choices.find(({ level }) => level === "workspace")?.held,
    ).toBe("not-allowed");
    const check = guideFolder(current, fixtureWorkspaceId)!;
    const displayed = settings.computer;
    const scope = {
      previousCommands: displayed.commands,
      commandGeneration: displayed.commandGeneration ?? 0,
    };
    for (const plan of [
      { access: "write" },
      { ...scope, commands: "workspace" },
      { ...scope, commands: "full" },
      { filePolicy: "approved-roots-v1" },
      { gitHistoryApproved: true },
      { continues: "addition" },
    ] as const) {
      const request = { ...check, ...plan };
      expect(ProductConfigurationCommandSchema.safeParse(request).success).toBe(
        true,
      );
      expect(await runClassified(w.port, request)).toEqual({
        state: "not-sent",
      });
    }
    expect(w.facade.configure).not.toHaveBeenCalled();
    for (const request of [
      check,
      { ...check, access: "read" },
      { ...check, commands: "none" },
      { kind: "computer.remove-workspace", workspaceId: fixtureWorkspaceId },
      { kind: "connector.stop" },
    ] as const)
      expect((await runClassified(w.port, request)).state).toBe("attempted");
  });
  it("allows a new Connect after a replacement Stop was settled by Disconnect", async () => {
    const w = window_(async () => applied);
    const current = w.facade.getSnapshot();
    const settings = guidedSettingsFixture();
    settings.connectors.secureMcp.runtime = null;
    const id = "settings:connector.save-and-connect:op";
    const earlier: Intent = {
      id,
      state: "unknown",
      code: "CONNECTOR_STOP_UNCONFIRMED",
      connectorSetup: {
        kind: "connector.save-and-connect",
        operationId: "66666666-6666-4666-8666-666666666666",
        buildId: fixtureBuildId,
        state: "unknown",
        stoppedAt: "stop",
        credentials: "not-started",
        connection: "not-started",
        code: "CONNECTOR_STOP_UNCONFIRMED",
        externalVerification: "not-proven",
        stopSettles: true,
      },
    };
    Object.assign(current, {
      configuration: published(settings, fixtureBuildId),
      intents: { [id]: earlier },
    });
    w.feedback.intents[id] = earlier;
    expect(permitted(w.feedback, current, "connector.save-and-connect")).toBe(
      false,
    );
    vi.mocked(w.facade.configure).mockImplementationOnce(async () => {
      Object.assign(current, { intents: {} });
      return { ...applied, id: "settings:connector.stop:" };
    });
    expect(
      (await runClassified(w.port, { kind: "connector.stop" })).state,
    ).toBe("attempted");
    expect(w.feedback.intents[id]).toBeUndefined();
    expect(permitted(w.feedback, current, "connector.save-and-connect")).toBe(
      true,
    );
  });
  it("keeps the receipt as pending before the call", async () => {
    const answer = deferred<Intent>();
    const w = window_(() => answer.promise);
    const outcome = runClassified(w.port, command);
    expect(w.facade.configure).toHaveBeenCalledExactlyOnceWith(command, id);
    expect(w.feedback.intents[id]?.state).toBe("pending");
    expect(w.feedback.pages.general?.text).toBe("Saving or checking…");
    answer.resolve(applied);
    expect(await outcome).toEqual({ state: "attempted", result: applied });
    expect(w.feedback.intents[id]).toBe(applied);
  });
  it("sends nothing while a field composes or the page refuses", async () => {
    const w = window_(async () => applied);
    w.composing.value = true;
    expect(await runClassified(w.port, command)).toEqual({ state: "not-sent" });
    expect(w.feedback.pages.general?.text).toContain("Action not sent.");
    w.composing.value = false;
    expect(await runClassified(w.port, command, () => false)).toEqual({
      state: "not-sent",
    });
    expect(w.feedback.pages.general?.text).toContain("changed after this page");
    expect(w.facade.configure).not.toHaveBeenCalled();
  });
  it("leaves a newer request its message and keeps the late receipt", async () => {
    const answer = deferred<Intent>();
    const w = window_(() => answer.promise);
    const first = runClassified(w.port, command);
    await runClassified(w.port, command, () => false);
    const newer = w.feedback.pages.general;
    answer.resolve(applied);
    await first;
    expect(w.feedback.pages.general).toBe(newer);
    expect(w.feedback.intents[id]).toBe(applied);
  });
  it("fences nothing for an export whose call threw", async () => {
    const w = window_(async () => {
      throw new Error("lost");
    });
    expect(await runClassified(w.port, command)).toEqual({
      state: "attempted",
      result: null,
    });
    expect(w.feedback.unretained).toBe(false);
    expect(w.feedback.intents[id]?.state).toBe("unknown");
  });
});
