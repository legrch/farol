import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import { folderSetup } from "../../apps/desktop/renderer/computer/folder/flow";
import { deferred, settings } from "./fixture";
import {
  mount,
  change,
  published,
  readySettings,
  workspaceId,
  selectionId,
} from "./setup-fixture";

describe("Workspace rows", () => {
  it("removes a workspace from its row after the connection is stopped", async () => {
    const value = readySettings();
    value.connectors.secureMcp.runtime = null;
    const h = await mount({ step: "folders", value });
    const removed = structuredClone(value);
    removed.revision++;
    removed.computer.generation++;
    removed.computer.workspaces = [];
    h.reply(() => ({
      ok: true,
      snapshot: published(removed),
    }));
    await h.click("Remove project");
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "computer.remove-workspace",
      workspaceId,
    });
    expect(h.button("Remove project")).toBeUndefined();
    expect(h.button("Continue")?.disabled).toBe(true);
  });
  it("stops a connection, changes row access, checks the grant and reconnects", async () => {
    let value = readySettings();
    const h = await mount({ step: "folders", value });
    h.reply((command) => {
      value = structuredClone(value);
      value.revision++;
      if (
        command.kind !== "computer.guide-folder" ||
        command.access !== "write"
      )
        throw new Error("expected a single write guide");
      value.computer.generation++;
      value.computer.workspaces[0]!.access = command.access;
      value.computer.workspaces[0]!.accessCheck = {
        ...readySettings().computer.workspaces[0]!.accessCheck!,
        computerGeneration: value.computer.generation,
        checkId: crypto.randomUUID(),
      };
      value.connectors.secureMcp.runtime = {
        ...readySettings().connectors.secureMcp.runtime!,
        computerGeneration: value.computer.generation,
        runtimeGeneration: "e".repeat(64),
      };
      return {
        ok: true,
        snapshot: published(value),
        guide: {
          operationId: command.operationId,
          state: "done",
          reconnected: true,
          leftStopped: false,
        },
      };
    });
    await change(
      h.host.querySelector<HTMLSelectElement>(
        '[aria-label="Access for project"]',
      )!,
      "write",
    );
    expect(
      vi.mocked(h.f.api.configure).mock.calls.map(([command]) => command.kind),
    ).toEqual(["computer.guide-folder"]);
    expect(
      h.host.querySelector<HTMLSelectElement>(
        '[aria-label="Access for project"]',
      )!.value,
    ).toBe("write");
  });
  it("shows saved access and a real Works check without hidden detail pages", async () => {
    const value = readySettings();
    const h = await mount({ step: "folders", value });
    expect(h.host.textContent).toContain("✓ Works");
    expect(h.button("Continue")?.disabled).toBe(false);
    expect(
      h.host
        .querySelector('select[aria-label="Access for project"]')
        ?.getAttribute("value"),
    ).not.toBe("write");
    expect(h.host.querySelectorAll("details")).toHaveLength(0);
    expect(h.f.api.configure).not.toHaveBeenCalled();
  });
  const othersNote = "Other users of this Mac can change files in this folder.";
  const rowNote = (host: HTMLElement, label: string) =>
    host
      .querySelector(`[aria-label="Workspace ${label}"]`)
      ?.textContent?.includes(othersNote);
  const withSecond = (flagFirst: boolean, flagSecond: boolean) => {
    const value = readySettings();
    const first = value.computer.workspaces[0]!;
    value.computer.workspaces = [
      {
        ...first,
        accessCheck: {
          ...first.accessCheck!,
          ...(flagFirst ? { writableByOthers: true as const } : {}),
        },
      },
      {
        ...first,
        workspaceId: selectionId,
        root: "/approved/second",
        accessCheck: {
          ...first.accessCheck!,
          ...(flagSecond ? { writableByOthers: true as const } : {}),
        },
      },
    ];
    return value;
  };
  it.each([true, false])(
    "shows the neutral writable-by-others note from the saved check only when set (%s)",
    async (writable) => {
      const value = readySettings();
      if (writable)
        value.computer.workspaces[0]!.accessCheck!.writableByOthers = true;
      const h = await mount({ step: "folders", value });
      expect(h.host.textContent).toContain("✓ Works");
      expect(h.host.textContent?.includes(othersNote)).toBe(writable);
    },
  );
  it("shows the note per workspace, each from its own saved check", async () => {
    const h = await mount({
      step: "folders",
      value: withSecond(false, true),
    });
    expect(rowNote(h.host, "project")).toBe(false);
    expect(rowNote(h.host, "second")).toBe(true);
  });
  it("keeps the note across an unrelated configuration result", async () => {
    const value = withSecond(true, true);
    const h = await mount({ step: "folders", value });
    expect(h.host.querySelectorAll(".workspace-row-note")).toHaveLength(2);
    // A later result about something else replaces the transient evidence and
    // advances the revision; the saved checks are unchanged.
    h.reply((command) => ({
      ok: true,
      guide: {
        operationId:
          command.kind === "computer.guide-folder" ? command.operationId : "",
        state: "done",
        leftStopped: false,
        reconnected: true,
      },
      snapshot: published({
        ...structuredClone(value),
        revision: value.revision + 1,
      }),
      evidence: {
        kind: "computer.workspace-inspection",
        workspaceId: selectionId,
        relativePath: ".",
      },
    }));
    await h.click("Re-check");
    expect(h.host.querySelectorAll(".workspace-row-note")).toHaveLength(2);
  });
  it("drops the note only when the next saved check no longer has the flag", async () => {
    const value = withSecond(true, true);
    const h = await mount({ step: "folders", value });
    h.reply((command) => {
      const next = structuredClone(value);
      next.revision++;
      delete next.computer.workspaces[0]!.accessCheck!.writableByOthers;
      return {
        ok: true,
        guide: {
          operationId:
            command.kind === "computer.guide-folder" ? command.operationId : "",
          state: "done",
          leftStopped: false,
          reconnected: true,
        },
        snapshot: published(next),
      };
    });
    await h.click("Re-check");
    expect(rowNote(h.host, "project")).toBe(false);
    expect(rowNote(h.host, "second")).toBe(true);
  });
  it("does not promote an unchecked second workspace", async () => {
    const value = readySettings();
    value.computer.workspaces.push({
      ...value.computer.workspaces[0]!,
      workspaceId: selectionId,
      root: "/approved/second",
      accessCheck: null,
    });
    const h = await mount({ step: "folders", value });
    expect(h.button("Continue")?.disabled).toBe(true);
    expect(h.host.querySelectorAll(".setup-success")).toHaveLength(1);
    expect(h.button("Check access")).toBeTruthy();
  });
  it("offers Check access on the first row when a newer revision overtakes Add", async () => {
    const h = await mount({ step: "folders" });
    const added = readySettings();
    added.connectors = settings().connectors;
    added.revision++;
    added.computer.generation++;
    added.computer.workspaces[0]!.accessCheck = null;
    added.setup.computer.verified = null;
    h.reply(async (command) => {
      if (command.kind === "computer.choose-workspace")
        return {
          ok: true,
          snapshot: h.configuration(),
          evidence: { kind: "computer.workspace-pick", selectionId },
        };
      if (command.kind !== "computer.add-workspace")
        throw new Error("unexpected command");
      const newer = { ...added, revision: added.revision + 1 };
      await h.publish(newer);
      return {
        ok: true,
        snapshot: published(newer),
        evidence: {
          kind: "computer.workspace-selection",
          workspaceId,
          revision: added.revision,
        },
      };
    });
    await h.click("+ Add workspace");
    await act(async () => {
      await vi.waitFor(() => expect(folderSetup(h.c).busy).toBe(false));
    });
    expect(h.button("Check access")?.disabled).toBe(false);
    expect(h.f.api.configure).toHaveBeenCalledTimes(2);
    expect(h.button("Continue")?.disabled).toBe(true);
  });

  it("verifies immediately after the native picker and approval", async () => {
    const h = await mount({ step: "folders" });
    let value = settings();
    let rev = 1;
    h.reply((command) => {
      if (command.kind === "computer.choose-workspace")
        return {
          ok: true,
          snapshot: published(value),
          evidence: { kind: "computer.workspace-pick", selectionId },
        };
      if (command.kind === "computer.add-workspace") {
        value = { ...readySettings(), revision: ++rev };
        value.connectors = settings().connectors;
        value.computer.generation++;
        value.computer.workspaces[0]!.accessCheck = null;
        value.setup.computer.verified = null;
        return {
          ok: true,
          snapshot: published(value),
          evidence: {
            kind: "computer.workspace-selection",
            revision: value.revision,
            workspaceId,
          },
        };
      }
      if (command.kind === "computer.guide-folder") {
        value = { ...readySettings(), revision: ++rev };
        value.computer.generation++;
        value.computer.workspaces[0]!.accessCheck!.computerGeneration++;
        value.setup.computer.verified!.configRevision++;
        value.connectors = settings().connectors;
        return {
          ok: true,
          snapshot: published(value),
          guide: {
            operationId: command.operationId,
            state: "done",
            leftStopped: false,
            reconnected: false,
          },
        };
      }
      return {
        ok: false,
        error: "WORKSPACE_NOT_FOUND",
        snapshot: published(value),
      };
    });
    await h.click("+ Add workspace");
    expect(
      vi.mocked(h.f.api.configure).mock.calls.map(([c]) => c.kind),
    ).toEqual([
      "computer.choose-workspace",
      "computer.add-workspace",
      "computer.guide-folder",
    ]);
    expect(h.f.api.configure).toHaveBeenCalledWith({
      kind: "computer.add-workspace",
      selectionId,
      access: "read",
    });
    expect(h.host.textContent).toContain("✓ Works");
    expect(h.button("Continue")?.disabled).toBe(false);
  });
  it("never approves a cancelled picker or reuses old selection evidence", async () => {
    const h = await mount({ step: "folders" });
    h.reply(() => ({
      ok: false,
      error: "WORKSPACE_SELECTION_CANCELLED",
      snapshot: h.configuration(),
    }));
    await h.click("+ Add workspace");
    expect(h.f.api.configure).toHaveBeenCalledTimes(1);
    expect(h.button("Continue")?.disabled).toBe(true);
  });
  it("reconnects a previously connected tunnel after adding a verified workspace", async () => {
    let value = readySettings();
    const h = await mount({ step: "folders", value });
    h.reply((command) => {
      value = structuredClone(value);
      if (command.kind === "computer.choose-workspace")
        return {
          ok: true,
          snapshot: published(value),
          evidence: { kind: "computer.workspace-pick", selectionId },
        };
      value.revision++;
      if (command.kind === "computer.add-workspace") {
        value.computer.generation++;
        value.computer.workspaces.push({
          ...value.computer.workspaces[0]!,
          accessCheck: null,
          workspaceId: selectionId,
          root: "/approved/second",
        });
        value.connectors.secureMcp.runtime = null;
        return {
          ok: true,
          snapshot: published(value),
          evidence: {
            kind: "computer.workspace-selection",
            revision: value.revision,
            workspaceId: selectionId,
          },
        };
      }
      if (command.kind === "computer.guide-folder") {
        for (const workspace of value.computer.workspaces)
          workspace.accessCheck = {
            ...readySettings().computer.workspaces[0]!.accessCheck!,
            computerGeneration: value.computer.generation,
            checkId: crypto.randomUUID(),
          };
        value.connectors.secureMcp.runtime = {
          ...readySettings().connectors.secureMcp.runtime!,
          computerGeneration: value.computer.generation,
          runtimeGeneration: "e".repeat(64),
        };
        return {
          ok: true,
          snapshot: published(value),
          guide: {
            operationId: command.operationId,
            state: "done",
            reconnected: true,
            leftStopped: false,
          },
        };
      }
      throw new Error("unexpected folder command");
    });
    await h.click("+ Add workspace");
    expect(
      vi.mocked(h.f.api.configure).mock.calls.map(([command]) => command.kind),
    ).toEqual([
      "computer.choose-workspace",
      "computer.add-workspace",
      "computer.guide-folder",
    ]);
  });
  it("enables Git user settings with the Commands choice and verifies the workspace", async () => {
    let value = readySettings();
    value.computer.commands = "workspace";
    value.computer.filePolicy = "approved-roots-v1";
    value.connectors.secureMcp.runtime = null;
    const h = await mount({ step: "folders", value });
    const choice = h.host.querySelector<HTMLSelectElement>(
      '[aria-label="Commands"]',
    )!;
    expect(choice.value).not.toBe("workspace");
    expect(choice.disabled).toBe(false);
    expect(h.host.textContent).toContain(
      "including Git history, hooks and your Git configuration.",
    );
    expect(h.f.api.configure).not.toHaveBeenCalled();
    h.reply((command) => {
      value = structuredClone(value);
      value.revision++;
      const workspace = value.computer.workspaces[0]!;
      if (
        command.kind !== "computer.guide-folder" ||
        command.commands !== "workspace"
      )
        throw new Error("expected workspace commands");
      value.computer.generation++;
      workspace.gitHistoryApproved = command.gitHistoryApproved ?? true;
      workspace.accessCheck = {
        ...readySettings().computer.workspaces[0]!.accessCheck!,
        computerGeneration: value.computer.generation,
        checkId: crypto.randomUUID(),
      };
      value.setup.computer.verified = {
        ...readySettings().setup.computer.verified!,
        configRevision: value.computer.generation,
      };
      return {
        ok: true,
        snapshot: published(value),
        guide: {
          operationId: command.operationId,
          state: "done",
          reconnected: false,
          leftStopped: false,
        },
      };
    });
    await change(choice, "workspace");
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        kind: "computer.guide-folder",
        workspaceId,
        commands: "workspace",
        filePolicy: "approved-roots-v1",
      }),
    );
    expect(
      h.host.querySelector<HTMLSelectElement>('[aria-label="Commands"]')!.value,
    ).toBe("workspace");
  });
  it("shows legacy command access as unselected and one choice begins its guarded approval", async () => {
    const value = readySettings();
    value.computer.commands = "workspace";
    value.connectors.secureMcp.runtime = null;
    const h = await mount({ step: "folders", value });
    const choice = h.host.querySelector<HTMLSelectElement>(
      '[aria-label="Commands"]',
    )!;
    expect(choice.value).not.toBe("workspace");
    expect(h.button("Allow workspace commands")).toBeUndefined();
    expect(h.f.api.configure).not.toHaveBeenCalled();
    const lost = deferred<unknown>();
    h.reply(() => lost.promise);
    await change(choice, "workspace");
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        kind: "computer.guide-folder",
        workspaceId,
        filePolicy: "approved-roots-v1",
      }),
    );
    await act(async () =>
      lost.resolve({
        ok: false,
        error: "SETTINGS_WRITE_FAILED",
        snapshot: h.configuration(),
      }),
    );
    await h.remount();
    const after = h.host.querySelector<HTMLSelectElement>(
      '[aria-label="Commands"]',
    )!;
    expect(
      [...after.options]
        .filter((option) => !option.disabled)
        .map((option) => option.value),
    ).toEqual(["none"]);
    await change(after, "full");
    expect(h.host.querySelector("dialog")).toBeNull();
    expect(h.f.api.configure).toHaveBeenCalledTimes(1);
  });
  it("keeps only Off available after an unknown Workspace save", async () => {
    const value = readySettings();
    value.computer.filePolicy = "approved-roots-v1";
    value.connectors.secureMcp.runtime = null;
    const h = await mount({ step: "folders", value });
    const lost = deferred<unknown>();
    h.reply((command) =>
      command.kind === "computer.guide-folder"
        ? lost.promise
        : { ok: true, snapshot: h.configuration() },
    );
    const choice = h.host.querySelector<HTMLSelectElement>(
      '[aria-label="Commands"]',
    )!;
    await change(choice, "workspace");
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        kind: "computer.guide-folder",
        workspaceId,
        commands: "workspace",
      }),
    );
    expect(h.button("Continue")?.disabled).toBe(true);
    await act(async () =>
      lost.resolve({
        ok: false,
        error: "SETTINGS_WRITE_FAILED",
        snapshot: h.configuration(),
      }),
    );
    await h.remount();
    const after = h.host.querySelector<HTMLSelectElement>(
      '[aria-label="Commands"]',
    )!;
    expect(after.disabled).toBe(false);
    expect(after.value).toBe("");
    expect(
      [...after.options]
        .filter((option) => !option.disabled)
        .map((option) => option.value),
    ).toEqual(["none"]);
    await change(after, "none");
    expect(h.f.api.configure).toHaveBeenCalledTimes(2);
    expect(h.f.api.configure).toHaveBeenLastCalledWith({
      kind: "computer.update-commands",
      commands: "none",
    });
  });
});

describe("Connection", () => {
  it("sends one replacement and leaves Disconnect available after a refused stop", async () => {
    const h = await mount({ step: "connection", value: readySettings() });
    h.reply((command) => ({
      ok: false,
      error: "CONNECTOR_RUNTIME_UNREACHABLE",
      snapshot: h.configuration(),
      connectorSetup: command.kind === "connector.save-and-connect" && {
        kind: command.kind,
        operationId: command.operationId,
        buildId: command.buildId,
        state: "refused",
        stoppedAt: "stop",
        credentials: "not-started",
        connection: "not-started",
        code: "CONNECTOR_RUNTIME_UNREACHABLE",
        externalVerification: "not-proven",
      },
    }));
    await change(
      h.host.querySelector<HTMLInputElement>(
        '.connection-credentials input[type="password"]',
      )!,
      "synthetic-replacement-key",
    );
    await h.click("Save and connect");
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        kind: "connector.save-and-connect",
        runtimeKey: "synthetic-replacement-key",
      }),
    );
    expect(h.button("Disconnect")?.disabled).toBe(false);
  });
  it("disconnects once and withdraws connection success after the saved stop", async () => {
    const value = readySettings();
    const h = await mount({ step: "connection", value });
    const pending = deferred<unknown>();
    h.reply(() => pending.promise);
    expect(h.button("Disconnect")?.disabled).toBe(false);
    await h.click("Disconnect");
    await h.click("Disconnect");
    expect(h.button("Disconnect")?.disabled).toBe(true);
    expect(h.button("Connect")?.disabled).toBe(true);
    expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
      kind: "connector.stop",
    });
    const stopped = structuredClone(value);
    stopped.revision++;
    stopped.connectors.secureMcp.runtime = null;
    await act(async () =>
      pending.resolve({
        ok: true,
        snapshot: published(stopped),
      }),
    );
    expect(h.button("Disconnect")).toBeUndefined();
    expect(h.host.textContent).not.toContain("✓ Connected");
    expect(h.button("Continue")?.disabled).toBe(true);
    expect(h.button("Connect")?.disabled).toBe(false);
  });
  it.each(["transport", "save"])(
    "offers Disconnect again after a %s unconfirmed one and holds Connect, because the owner's Stop always goes to Go",
    async (failure) => {
      const value = readySettings();
      const h = await mount({ step: "connection", value });
      h.reply(() => {
        if (failure === "transport") throw new Error("scripted stop loss");
        return {
          ok: false,
          error: "SETTINGS_WRITE_FAILED",
          snapshot: h.configuration(),
        };
      });
      await h.click("Disconnect");
      expect(h.button("Disconnect")?.disabled).toBe(false);
      expect(h.button("Connect")?.disabled).toBe(true);
      expect(h.button("Continue")?.disabled).toBe(true);
      expect(h.host.textContent).toContain("You may press Disconnect again");
      expect(h.host.textContent).not.toContain("do not repeat");
      await h.navigate("folders");
      await h.navigate("connection");
      await act(async () => h.c.refresh());
      await h.remount();
      await h.click("Connect");
      expect(h.f.api.configure).toHaveBeenCalledTimes(1);
      await h.click("Disconnect");
      expect(h.f.api.configure).toHaveBeenCalledTimes(2);
      expect(h.button("Disconnect")?.disabled).toBe(false);
      expect(h.button("Connect")?.disabled).toBe(true);
    },
  );
  it("keeps the unconfirmed Stop over a refused second one, so that nothing else opens", async () => {
    const h = await mount({ step: "connection", value: readySettings() });
    h.reply(() => {
      throw new Error("scripted stop loss");
    });
    await h.click("Disconnect");
    h.reply(() => ({
      ok: false,
      error: "CONNECTOR_ALREADY_RUNNING",
      snapshot: h.configuration(),
    }));
    await h.click("Disconnect");
    expect(h.f.api.configure).toHaveBeenCalledTimes(2);
    expect(h.c.getSnapshot().intents["settings:connector.stop:"]?.state).toBe(
      "unknown",
    );
    expect(h.button("Connect")?.disabled).toBe(true);
    expect(h.button("Continue")?.disabled).toBe(true);
    expect(h.button("Disconnect")?.disabled).toBe(false);
  });
  it("keeps Disconnect offered after an unconfirmed Stop that left no saved runtime, and lifts the hold once Go confirms", async () => {
    const value = readySettings();
    const h = await mount({ step: "connection", value });
    h.reply(() => {
      throw new Error("scripted stop loss");
    });
    await h.click("Disconnect");
    value.revision++;
    value.connectors.secureMcp.runtime = null;
    await h.publish(value);
    expect(h.button("Disconnect")?.disabled).toBe(false);
    h.reply(() => ({
      ok: true,
      snapshot: published(value),
    }));
    await h.click("Disconnect");
    expect(h.f.api.configure).toHaveBeenCalledTimes(2);
    expect(h.button("Disconnect")).toBeUndefined();
    expect(h.host.textContent).not.toContain("You may press Disconnect again");
  });
  it("sends nothing for a second press while a Stop is under way", async () => {
    const h = await mount({ step: "connection", value: readySettings() });
    const answer = deferred<unknown>();
    h.reply(() => answer.promise);
    await h.click("Disconnect");
    expect(h.button("Disconnect")?.disabled).toBe(true);
    await h.click("Disconnect");
    expect(h.f.api.configure).toHaveBeenCalledTimes(1);
    await act(async () =>
      answer.resolve({ ok: true, snapshot: h.configuration() }),
    );
  });
  it("offers Disconnect for an unhealthy retained runtime and for one of unknown outcome, because the owner's Stop always goes to Go", async () => {
    const value = readySettings();
    value.connectors.secureMcp.runtime!.state = "unreachable";
    const h = await mount({ step: "connection", value });
    expect(h.button("Disconnect")?.disabled).toBe(false);
    value.revision++;
    value.connectors.secureMcp.runtime!.state = "outcome_unknown";
    await h.publish(value);
    expect(h.button("Disconnect")?.disabled).toBe(false);
    expect(h.button("Continue")?.disabled).toBe(true);
    expect(h.f.api.configure).not.toHaveBeenCalled();
  });
  it("keeps Connect disabled for incomplete or invalid fields", async () => {
    const h = await mount({ step: "connection" });
    expect(h.button("Connect")?.disabled).toBe(true);
    const fields = h.host.querySelectorAll<HTMLInputElement>(
      ".connection-credentials input",
    );
    await change(fields[0]!, "invalid tunnel");
    await change(fields[1]!, "synthetic-key-do-not-retain");
    expect(h.button("Connect")?.disabled).toBe(true);
    await change(fields[0]!, "synthetic-tunnel");
    expect(h.button("Connect")?.disabled).toBe(false);
  });
  it("discovers the helper, saves and connects, then checks health from one click", async () => {
    const h = await mount({ step: "connection" });
    h.reply((command) => {
      if (command.kind === "connector.save-and-connect") {
        const value = { ...readySettings(), revision: 5 };
        return {
          ok: true,
          snapshot: published(value),
          connectorSetup: {
            kind: command.kind,
            operationId: command.operationId,
            buildId: command.buildId,
            state: "completed",
            stoppedAt: "complete",
            credentials: "saved",
            connection: "connected",
            code: null,
            externalVerification: "not-proven",
          },
        };
      }
      throw new Error("unexpected follow-up");
    });
    const fields = h.host.querySelectorAll<HTMLInputElement>(
      ".connection-credentials input",
    );
    await change(fields[0]!, "synthetic-tunnel");
    await change(fields[1]!, "synthetic-key-do-not-retain");
    await h.click("Connect");
    expect(
      vi.mocked(h.f.api.configure).mock.calls.map(([c]) => c.kind),
    ).toEqual(["connector.save-and-connect"]);
    expect(h.host.textContent).toContain("✓ Connected");
    expect(h.button("Continue")?.disabled).toBe(false);
    expect(fields[1]!.value).toBe("");
    expect(JSON.stringify(h.c.getSnapshot())).not.toContain(
      "synthetic-key-do-not-retain",
    );
  });
  it.each([
    "CONNECTOR_CREDENTIAL_SAVE_FAILED",
    "TUNNEL_CLIENT_DISCOVERY_FAILED",
    "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  ])("shows plain failure and one recovery action for %s", async (error) => {
    const h = await mount({ step: "connection" });
    h.reply(() => ({ ok: false, error, snapshot: h.configuration() }));
    const fields = h.host.querySelectorAll<HTMLInputElement>(
      ".connection-credentials input",
    );
    await change(fields[0]!, "synthetic-tunnel");
    await change(fields[1]!, "synthetic-key-do-not-retain");
    await h.click("Connect");
    const failure = h.host.querySelector('[role="alert"]')!;
    expect(failure).toBeTruthy();
    expect(failure.querySelectorAll("button")).toHaveLength(1);
    expect(failure.textContent).not.toMatch(
      /Diagnostics|OUTCOME|CONNECTION|DISCOVERY/u,
    );
    expect(h.button("Continue")?.disabled).toBe(true);
  });
  it("does not let a failed health check enable Continue on a ready runtime", async () => {
    const h = await mount({ step: "connection", value: readySettings() });
    h.reply(() => ({
      ok: false,
      error: "CONNECTOR_POLLING_EXPIRED",
      snapshot: h.configuration(),
    }));
    await act(async () => {
      await h.c.configure(
        { kind: "connector.check-health" },
        "settings:connector.check-health:",
      );
    });
    expect(h.button("Continue")?.disabled).toBe(true);
    expect(h.host.textContent).not.toContain("✓ Connected");
  });
  it("dispatches no further request after navigating away while Connect is pending", async () => {
    const h = await mount({ step: "connection" });
    const fields = h.host.querySelectorAll<HTMLInputElement>(
      ".connection-credentials input",
    );
    await change(fields[0]!, "synthetic-tunnel");
    await change(fields[1]!, "synthetic-key-do-not-retain");
    const wait = deferred<unknown>();
    h.reply(() => wait.promise);
    await h.click("Connect");
    await h.navigate("folders");
    await act(async () =>
      wait.resolve({
        ok: true,
        snapshot: published({ ...readySettings(), revision: 2 }),
      }),
    );
    expect(h.f.api.configure).toHaveBeenCalledTimes(1);
    expect(h.c.getSnapshot().destination.setupStep).toBe("folders");
  });
  it("does not dispatch a composing credential or duplicate pending Connect", async () => {
    const h = await mount({ step: "connection" });
    const fields = h.host.querySelectorAll<HTMLInputElement>(
      ".connection-credentials input",
    );
    await change(fields[0]!, "synthetic-tunnel");
    await change(fields[1]!, "synthetic-key-do-not-retain");
    const form = h.host.querySelector("form")!;
    await act(async () => {
      form.dispatchEvent(
        new CompositionEvent("compositionstart", { bubbles: true }),
      );
      form.dispatchEvent(
        new Event("submit", { bubbles: true, cancelable: true }),
      );
    });
    expect(h.f.api.configure).not.toHaveBeenCalled();
    await act(async () =>
      form.dispatchEvent(
        new CompositionEvent("compositionend", { bubbles: true }),
      ),
    );
    const pending = deferred<unknown>();
    h.reply(() => pending.promise);
    await h.click("Connect");
    await h.click("Connecting…");
    expect(h.f.api.configure).toHaveBeenCalledTimes(1);
    await act(async () =>
      pending.resolve({
        ok: false,
        error: "TUNNEL_CLIENT_DISCOVERY_FAILED",
        snapshot: h.configuration(),
      }),
    );
  });
});
