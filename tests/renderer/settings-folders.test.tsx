import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../apps/desktop/ipc/configuration/contract";
import { commandAllowed } from "../../apps/desktop/renderer/command/admission/allowed";
import { deferred } from "./fixture";
import { change, mount, readySettings } from "./setup-fixture";

// Pins the Setup "Workspaces" page (the Folders component) through the real
// renderer and controller with scripted configuration replies. No native
// filesystem, account or tunnel evidence.
const scratchId = "44444444-4444-4444-8444-444444444444";

function twoFolders() {
  const value = readySettings();
  const first = value.computer.workspaces[0]!;
  value.computer.workspaces.push({
    ...structuredClone(first),
    workspaceId: scratchId,
    root: "/approved/scratch",
    label: "Scratch",
  });
  return value;
}
function quiet(value = twoFolders()) {
  value.connectors.secureMcp.runtime = null;
  value.connectors.secureMcp.challenge = null;
  return value;
}
async function folders(
  value = readySettings(),
  folderCheck?: NonNullable<Parameters<typeof mount>[0]>["folderCheck"],
  accessHeld?: NonNullable<Parameters<typeof mount>[0]>["accessHeld"],
) {
  const h = await mount({
    step: "folders",
    value,
    ...(folderCheck ? { folderCheck } : {}),
    ...(accessHeld ? { accessHeld } : {}),
  });
  const row = (name: string) =>
    h.host.querySelector<HTMLElement>(
      `article[aria-label="Workspace ${name}"]`,
    )!;
  const sent = () =>
    vi
      .mocked(h.f.api.configure)
      .mock.calls.map(([command]) => command as ProductConfigurationCommand);
  return { ...h, row, sent };
}
const texts = (parent: Element, selector: string) =>
  [...parent.querySelectorAll(selector)].map((e) => e.textContent);

describe("Setup Folders page", () => {
  it("shows the empty state with a primary add button", async () => {
    const h = await folders({
      ...readySettings(),
      computer: { ...readySettings().computer, workspaces: [] },
    });
    const region = h.host.querySelector(".setup-workspaces")!;
    expect(region.getAttribute("aria-label")).toBe("Approved workspaces");
    expect(region.children).toHaveLength(0);
    const add = h.button("+ Add workspace")!;
    expect(add.className).toBe("primary");
    expect(add.disabled).toBe(false);
    expect(h.host.textContent).toContain("Add a workspace to continue.");
    expect(h.host.textContent).toContain(
      "Commands lets ChatGPT run Git, tests and builds in approved workspaces, including Git history, hooks and your Git configuration. ChatGPT manages action confirmations; Farol enforces your approved access. Command access is shared by all workspaces.",
    );
    expect(h.host.textContent).not.toContain("Select Commands to enable");
    expect(h.host.textContent).not.toContain("earlier access policy");
    expect(h.host.textContent).not.toContain("allows Git checks only");
  });

  it("renders a checked row with its path, access, commands and Re-check", async () => {
    const h = await folders();
    const row = h.row("project");
    expect(row.className).toBe("setup-workspace-row");
    expect(row.querySelector(".workspace-row-path strong")?.textContent).toBe(
      "project",
    );
    expect(row.querySelector(".workspace-row-path p")?.className).toBe(
      "description",
    );
    expect(row.querySelector(".workspace-row-path p")?.textContent).toBe(
      "/approved/project",
    );
    const access = row.querySelector<HTMLSelectElement>(
      'select[aria-label="Access for project"]',
    )!;
    expect(access.className).toBe("field");
    expect(access.value).toBe("read");
    expect(access.disabled).toBe(false);
    expect(texts(access, "option")).toEqual(["Read only", "Read & write"]);
    expect([...access.querySelectorAll("option")].map((o) => o.value)).toEqual([
      "read",
      "write",
    ]);
    const commands = row.querySelector<HTMLInputElement>(
      'input[aria-label="Commands for project"]',
    )!;
    expect(commands.type).toBe("checkbox");
    expect(commands.checked).toBe(false);
    expect(commands.disabled).toBe(false);
    expect(row.querySelector("label.workspace-commands")?.textContent).toBe(
      "Commands",
    );
    const result = row.querySelector(".workspace-row-result")!;
    expect(result.getAttribute("role")).toBe("status");
    expect(texts(result, "span")).toEqual(["✓ Works"]);
    expect(result.querySelector("span")?.className).toBe("setup-success");
    expect(texts(result, "button")).toEqual(["Re-check"]);
    expect(result.querySelector("button")?.className).toBe("text-button");
    // Every row has this button: its name says which workspace it is.
    expect(result.querySelector("button")?.getAttribute("aria-label")).toBe(
      "Re-check project",
    );
    expect(row.querySelector('[role="note"]')).toBeNull();
    expect(texts(row, "button")).toEqual(["Re-check", "Remove project"]);
    expect(h.button("+ Add workspace")!.className).toBe("subtle");
    expect(h.host.textContent).not.toContain("Add a workspace to continue.");
  });

  it("renders one row per folder in saved order", async () => {
    const h = await folders(twoFolders());
    expect(
      texts(h.host, ".setup-workspace-row .workspace-row-path strong"),
    ).toEqual(["project", "scratch"]);
    expect(h.row("scratch").querySelector("p")?.textContent).toBe(
      "/approved/scratch",
    );
    expect(h.button("Remove scratch")).toBeTruthy();
    expect(h.button("Remove project")).toBeTruthy();
  });

  it("offers Check access and the unchecked message when the saved check is missing", async () => {
    const value = readySettings();
    value.computer.workspaces[0]!.accessCheck = null;
    const h = await folders(value);
    const result = h.row("project").querySelector(".workspace-row-result")!;
    expect(texts(result, "span")).toEqual([
      "Workspace access has not passed its check.",
    ]);
    expect(texts(result, "button")).toEqual(["Check access"]);
    expect(result.querySelector("button")?.getAttribute("aria-label")).toBe(
      "Check access to project",
    );
    expect(result.textContent).not.toContain("✓ Works");
    expect(h.host.textContent).not.toContain("Re-check");
  });

  it("treats a check from another build as unchecked", async () => {
    const value = readySettings();
    value.computer.workspaces[0]!.accessCheck = {
      ...value.computer.workspaces[0]!.accessCheck!,
      buildId: "9".repeat(64),
    };
    const h = await folders(value);
    expect(h.row("project").textContent).toContain(
      "Workspace access has not passed its check.",
    );
    expect(h.row("project").textContent).not.toContain("✓ Works");
  });

  it("shows the writable-by-others note only on a checked folder that carries it", async () => {
    const value = twoFolders();
    value.computer.workspaces[0]!.accessCheck = {
      ...value.computer.workspaces[0]!.accessCheck!,
      writableByOthers: true,
    };
    const h = await folders(value);
    const note = h.row("project").querySelector('p[role="note"]')!;
    expect(note.className).toBe("description workspace-row-note");
    expect(note.textContent).toBe(
      "Other users of this Mac can change files in this folder.",
    );
    expect(h.row("scratch").querySelector('[role="note"]')).toBeNull();
    expect(h.host.querySelectorAll('[role="note"]')).toHaveLength(1);
  });

  it("hides the note when the flagged folder is not currently checked", async () => {
    const value = readySettings();
    value.computer.workspaces[0]!.accessCheck = {
      ...value.computer.workspaces[0]!.accessCheck!,
      buildId: "9".repeat(64),
      writableByOthers: true,
    };
    const h = await folders(value);
    expect(h.host.querySelector('[role="note"]')).toBeNull();
  });

  it.each([
    [
      "workspace commands with every Git history approved",
      { commands: "workspace", filePolicy: "approved-roots-v1", git: true },
      { checked: true, notes: [] as string[] },
    ],
    [
      "workspace commands without Git history approval",
      { commands: "workspace", filePolicy: "approved-roots-v1", git: false },
      {
        checked: false,
        notes: [
          "Select Commands to enable Git and user settings for the approved workspaces.",
        ],
      },
    ],
    [
      "workspace commands under an earlier file policy",
      { commands: "workspace", filePolicy: "", git: false },
      {
        checked: false,
        notes: [
          "Commands are not enabled by this profile’s earlier access policy. Select Commands above to approve command access and check your workspaces in one step.",
        ],
      },
    ],
    [
      "verification commands",
      { commands: "verification", filePolicy: "approved-roots-v1", git: true },
      {
        checked: false,
        notes: [
          "This profile currently allows Git checks only. Select Commands to allow workspace commands.",
        ],
      },
    ],
  ])("explains the command state: %s", async (_name, plan, expected) => {
    const value = readySettings();
    value.computer.commands = plan.commands as "workspace" | "verification";
    value.computer.filePolicy = plan.filePolicy as "" | "approved-roots-v1";
    value.computer.workspaces[0]!.gitHistoryApproved = plan.git;
    const h = await folders(value);
    const box = h.host.querySelector<HTMLInputElement>(
      'input[aria-label="Commands for project"]',
    )!;
    expect(box.checked).toBe(expected.checked);
    const descriptions = texts(h.host, "p.description").filter(
      (t) =>
        t?.startsWith("Select Commands") ||
        t?.startsWith("Commands are not enabled") ||
        t?.startsWith("This profile currently"),
    );
    expect(descriptions).toEqual(expected.notes);
  });

  it("marks the command notes that are announced as status", async () => {
    const value = readySettings();
    value.computer.commands = "workspace";
    value.computer.filePolicy = "approved-roots-v1";
    value.computer.workspaces[0]!.gitHistoryApproved = false;
    const h = await folders(value);
    const note = [...h.host.querySelectorAll("p.description")].find((p) =>
      p.textContent?.startsWith("Select Commands"),
    )!;
    expect(note.getAttribute("role")).toBe("status");
  });

  it("sends the verify command from Re-check", async () => {
    const h = await folders(quiet());
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    const button = [...h.row("scratch").querySelectorAll("button")].find(
      (b) => b.textContent === "Re-check",
    )!;
    await act(async () => button.click());
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    const first = reply.mock
      .calls[0]![0] as unknown as ProductConfigurationCommand;
    expect(first).toMatchObject({
      kind: "computer.verify-workspace",
      workspaceId: scratchId,
    });
  });

  it("sends the verify command from Check access", async () => {
    const value = quiet();
    value.computer.workspaces[1]!.accessCheck = null;
    const h = await folders(value);
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    await h.click("Check access");
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toMatchObject({
      kind: "computer.verify-workspace",
      workspaceId: scratchId,
    });
  });

  it("sends the access change for the edited folder", async () => {
    const h = await folders(quiet());
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    const select = h
      .row("scratch")
      .querySelector<HTMLSelectElement>(
        'select[aria-label="Access for scratch"]',
      )!;
    await change(select, "write");
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toMatchObject({
      kind: "computer.update-access",
      workspaceId: scratchId,
      access: "write",
    });
  });

  it("sends the commands change when the checkbox is selected", async () => {
    const h = await folders(quiet(readySettings()));
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    const box = h.host.querySelector<HTMLInputElement>(
      'input[aria-label="Commands for project"]',
    )!;
    await act(async () => box.click());
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toEqual({
      kind: "computer.update-file-policy",
      filePolicy: "approved-roots-v1",
    });
  });

  it("sends the commands change when the checkbox is cleared", async () => {
    const value = quiet(readySettings());
    value.computer.commands = "workspace";
    value.computer.filePolicy = "approved-roots-v1";
    value.computer.workspaces[0]!.gitHistoryApproved = true;
    const h = await folders(value);
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    const box = h.host.querySelector<HTMLInputElement>(
      'input[aria-label="Commands for project"]',
    )!;
    expect(box.checked).toBe(true);
    await act(async () => box.click());
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toEqual({
      kind: "computer.update-commands",
      commands: "none",
    });
  });

  it("sends the remove command for the chosen folder", async () => {
    const h = await folders(twoFolders());
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: false as const,
      error: "WORKSPACE_NOT_FOUND",
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    await h.click("Remove scratch");
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toMatchObject({
      kind: "computer.remove-workspace",
      workspaceId: scratchId,
    });
    expect(reply).toHaveBeenCalledTimes(1);
  });

  it("starts the folder picker from Add workspace and shows the busy label", async () => {
    const h = await folders();
    const pending = deferred<unknown>();
    h.reply(async (command) => {
      expect(command.kind).toBe("computer.choose-workspace");
      return pending.promise;
    });
    await h.click("+ Add workspace");
    await vi.waitFor(() =>
      expect(h.button("Checking workspace…")?.disabled).toBe(true),
    );
    expect(h.button("+ Add workspace")).toBeUndefined();
    for (const control of h.host.querySelectorAll<HTMLElement>(
      ".setup-workspace-row select, .setup-workspace-row input",
    ))
      expect((control as HTMLInputElement).disabled).toBe(true);
    for (const b of h.row("project").querySelectorAll("button"))
      expect(b.disabled).toBe(true);
    await act(async () =>
      pending.resolve({ ok: true, snapshot: h.configuration() }),
    );
    await vi.waitFor(() =>
      expect(h.button("+ Add workspace")?.disabled).toBe(false),
    );
  });

  it.each([
    ["before any workspace", []],
    ["with a checked workspace", readySettings().computer.workspaces],
  ])(
    "shows no failure after a closed folder picker %s",
    async (_name, workspaces) => {
      const h = await folders({
        ...readySettings(),
        computer: { ...readySettings().computer, workspaces },
      });
      h.reply(async () => ({
        ok: false,
        error: "WORKSPACE_PICKER_CANCELLED",
        snapshot: h.configuration(),
      }));
      await h.click("+ Add workspace");
      await vi.waitFor(() =>
        expect(h.button("+ Add workspace")?.disabled).toBe(false),
      );
      expect(h.host.querySelector(".setup-action-error")).toBeNull();
      expect(
        h.host.querySelector<HTMLElement>(".setup-gate-status")?.dataset
          .resultState,
      ).not.toBe("refused");
      await act(async () => h.c.navigate({ area: "home" }));
      expect(
        h.c.getSnapshot().intents["settings:computer.choose-workspace:"],
      ).toMatchObject({ state: "refused", cancelled: true });
    },
  );

  it("stops a live connection before re-checking a folder", async () => {
    const h = await folders();
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    await h.click("Re-check");
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toEqual({
      kind: "connector.stop",
      resume: true,
    });
  });

  it.each(["checking", "waiting"] as const)(
    "asks nothing while Farol is %s on the folder of an unknown file outcome",
    async (check) => {
      const value = quiet();
      value.setup.computer.outcomeUnknown = true;
      // The words come from the owner, not from the folders' own checks.
      for (const folder of value.computer.workspaces) folder.accessCheck = null;
      const h = await folders(value, check);
      expect(h.host.textContent).toContain("Farol is checking folder access.");
      expect(h.host.textContent).not.toContain("✓ Works");
      expect(h.host.textContent).not.toContain(
        "The last action could not be confirmed.",
      );
    },
  );

  it.each(["a lost reply", "a facade that threw"])(
    "frees every folder control once a second Stop is confirmed after %s",
    async (loss) => {
      const h = await folders();
      h.reply(async (command) => {
        if (command.kind === "connector.stop" && loss === "a lost reply")
          throw Error("scripted lost stop");
        return { ok: true, snapshot: h.configuration() };
      });
      if (loss !== "a lost reply")
        vi.spyOn(h.c, "configure").mockRejectedValueOnce(
          Error("scripted lost receipt"),
        );
      const controls = () => [
        h.button("Re-check") ?? h.button("Check access"),
        h.button("Remove project"),
        h.button("+ Add workspace"),
      ];
      await h.click("Re-check");
      // Removing the folder takes access away, so the lost Stop holds it not.
      await vi.waitFor(() =>
        expect(controls().map((b) => b!.disabled)).toEqual([true, false, true]),
      );
      h.reply(async () => ({ ok: true, snapshot: h.configuration() }));
      await h.navigate("connection");
      await h.click("Disconnect");
      await h.navigate("folders");
      expect(controls().map((b) => b!.disabled)).toEqual([false, false, false]);
    },
  );

  it("says that a stop was not confirmed", async () => {
    const value = quiet();
    value.setup.computer.outcomeUnknown = true;
    const h = await folders(value, "stop-unconfirmed");
    expect(h.host.textContent).toContain(
      "The connection stop is not confirmed, so folder access is not checked.",
    );
    expect(h.host.textContent).not.toContain(
      "Farol is checking folder access.",
    );
  });

  it("offers the ordinary check once that check has failed", async () => {
    const value = quiet();
    value.setup.computer.outcomeUnknown = true;
    for (const folder of value.computer.workspaces) folder.accessCheck = null;
    const h = await folders(value, "failed");
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: h.configuration(),
    }));
    h.reply(reply);
    const row = h.row("project");
    expect(row.textContent).toContain(
      "Workspace access has not passed its check.",
    );
    await h.click("Check access");
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toMatchObject({
      kind: "computer.verify-workspace",
    });
  });

  // Two folders, the second writable, with commands: every reduction there is.
  function reducible() {
    const value = quiet();
    value.computer.commands = "workspace";
    value.computer.filePolicy = "approved-roots-v1";
    for (const folder of value.computer.workspaces)
      folder.gitHistoryApproved = true;
    value.computer.workspaces[1]!.access = "write";
    return value;
  }
  const controls = (h: Awaited<ReturnType<typeof folders>>) => ({
    remove: h.button("Remove scratch")!,
    readOnly: h.row("scratch").querySelector<HTMLSelectElement>("select")!,
    grant: h.row("project").querySelector<HTMLSelectElement>("select")!,
    commands: h.row("project").querySelector<HTMLInputElement>("input")!,
    add: h.button("+ Add workspace")!,
  });
  const disabled = (h: Awaited<ReturnType<typeof folders>>) =>
    Object.fromEntries(
      Object.entries(controls(h)).map(([name, e]) => [name, e.disabled]),
    );
  const takingOnly = {
    remove: false,
    readOnly: false,
    grant: true,
    commands: false,
    add: true,
  };

  it("takes access away after a removal whose outcome is unknown, and gives none", async () => {
    const h = await folders(reducible());
    h.reply(async () => {
      throw Error("scripted lost removal acknowledgement");
    });
    await h.click("Remove scratch");
    await vi.waitFor(() =>
      expect(h.host.textContent).toContain(
        "The last action could not be confirmed. Refresh its saved result before continuing; do not repeat it.",
      ),
    );
    expect(disabled(h)).toEqual(takingOnly);
    // The same removal is sent again: its lost answer latches nothing.
    await h.click("Remove scratch");
    await vi.waitFor(() =>
      expect(h.sent().map((command) => command.kind)).toEqual([
        "computer.remove-workspace",
        "computer.remove-workspace",
      ]),
    );
  });

  it.each([
    ["read only", "computer.update-access"],
    ["no commands", "computer.update-commands"],
  ])(
    "sends %s over a Stop that was not confirmed before it",
    async (change_, kind) => {
      const value = reducible();
      value.connectors.secureMcp.runtime = {
        ...readySettings().connectors.secureMcp.runtime!,
      };
      const h = await folders(value);
      h.reply(async (command) => {
        if (command.kind === "connector.stop")
          return {
            ok: false,
            error: "CONNECTOR_STOP_UNCONFIRMED",
            snapshot: h.configuration(),
          };
        return { ok: true, snapshot: h.configuration() };
      });
      const reduce = async () => {
        if (change_ === "read only") await change(controls(h).readOnly, "read");
        else await act(async () => controls(h).commands.click());
      };
      await reduce();
      await vi.waitFor(() =>
        expect(h.sent().map((command) => command.kind)).toEqual([
          "connector.stop",
          kind,
        ]),
      );
      // What is uncertain now holds what gives access and nothing that takes it.
      await vi.waitFor(() => expect(disabled(h)).toEqual(takingOnly));
      await reduce();
      await vi.waitFor(() => expect(h.sent().at(-1)!.kind).toBe(kind));
    },
  );

  it("sends a reduction over a connector write of unknown outcome", async () => {
    const value = reducible();
    value.setup.connect.outcomeUnknown = true;
    const h = await folders(value);
    h.reply(async () => ({ ok: true, snapshot: h.configuration() }));
    expect(disabled(h)).toEqual(takingOnly);
    await change(controls(h).readOnly, "read");
    await vi.waitFor(() =>
      expect(h.sent()).toEqual([
        {
          kind: "computer.update-access",
          workspaceId: scratchId,
          access: "read",
        },
      ]),
    );
  });

  it("asks for no more of a lost removal once the settings were read", async () => {
    const h = await folders(reducible());
    h.reply(async () => {
      throw Error("scripted lost removal acknowledgement");
    });
    await h.click("Remove scratch");
    await vi.waitFor(() =>
      expect(h.host.textContent).toContain("could not be confirmed"),
    );
    await h.click("Refresh status");
    await vi.waitFor(() =>
      expect(h.host.textContent).not.toContain("could not be confirmed"),
    );
  });

  const notSaved = "This change was not saved. Make it again.";
  it.each(
    (["read only", "removal"] as const).flatMap((change_) =>
      (["confirmed", "unconfirmed"] as const).flatMap((step) =>
        (
          [
            ["SETTINGS_CHANGE_NOT_SAVED", notSaved],
            [
              "SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
              "Not saved: Farol stopped the connection for this change, but could not write its settings. Try again, then connect again.",
            ],
          ] as const
        ).map(([code, said]) => [change_, step, code, said] as const),
      ),
    ),
  )(
    "says of a refused %s on a %s folder step that it was not saved (%s)",
    async (change_, step, code, said) => {
      const value = reducible();
      if (step === "unconfirmed")
        value.computer.workspaces[0]!.accessCheck = null;
      const h = await folders(value);
      const ready = "All listed workspaces passed their access checks.";
      expect(h.host.textContent!.includes(ready)).toBe(step === "confirmed");
      h.reply(async () => ({
        ok: false,
        error: code,
        snapshot: h.configuration(),
      }));
      if (change_ === "read only") await change(controls(h).readOnly, "read");
      else await h.click("Remove scratch");
      await vi.waitFor(() =>
        expect(h.host.textContent!.split(said)).toHaveLength(2),
      );
    },
  );

  // Neither saved nor marked: a restart of Farol could give the access back. The
  // page says that instead of the card, and the owner may make the change again.
  it.each(
    (["read only", "removal"] as const).flatMap((change_) =>
      (
        [
          [
            "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
            "This change was not saved. Farol stopped serving your files now, but a restart of Farol would give back the access you took away. Make the change again.",
          ],
          [
            "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
            "Farol could not confirm that this change was saved. It stopped serving your files now, but a restart of Farol may give back the access you took away. Make the change again. If Farol refuses it, quit Farol, open it again and make the change at once.",
          ],
        ] as const
      ).map(([code, said]) => [change_, code, said] as const),
    ),
  )(
    "says of a %s that a restart could give the access back (%s)",
    async (change_, code, said) => {
      const h = await folders(
        reducible(),
        undefined,
        "SETTINGS_CHANGE_NOT_SAVED",
      );
      h.reply(async () => ({
        ok: false,
        error: code,
        snapshot: h.configuration(),
      }));
      const again = () =>
        change_ === "read only"
          ? change(controls(h).readOnly, "read")
          : h.click("Remove scratch");
      await again();
      await vi.waitFor(() =>
        expect(h.host.textContent!.split(said)).toHaveLength(2),
      );
      expect(h.host.textContent).not.toContain("may not have been saved");
      expect(h.host.textContent).not.toContain("do not repeat");
      await again();
      await vi.waitFor(() =>
        expect(
          h
            .sent()
            .filter(({ kind }) =>
              /^computer\.(?:remove-workspace|update-access)$/u.test(kind),
            ),
        ).toHaveLength(2),
      );
    },
  );

  // Saved, with something after it that was not confirmed: the folder page says
  // it, whatever its step shows.
  it.each(
    (["read only", "removal"] as const).flatMap((change_) =>
      (["confirmed", "unconfirmed"] as const).flatMap((step) =>
        (
          [
            [
              "CONNECTOR_STOP_UNCONFIRMED",
              "Saved. Farol could not confirm that the connection stopped. Quit Farol and open it again.",
            ],
            [
              "SETTINGS_SAVED_ACCESS_HELD",
              "Saved. Farol stopped serving the earlier access but could not record that.",
            ],
          ] as const
        ).map(([code, said]) => [change_, step, code, said] as const),
      ),
    ),
  )(
    "says what a saved %s on a %s folder step left open (%s)",
    async (change_, step, code, said) => {
      const value = reducible();
      if (step === "unconfirmed")
        value.computer.workspaces[0]!.accessCheck = null;
      const h = await folders(value);
      h.reply(async () => ({
        ok: true,
        caveat: code,
        snapshot: h.configuration(),
      }));
      if (change_ === "read only") await change(controls(h).readOnly, "read");
      else await h.click("Remove scratch");
      await vi.waitFor(() =>
        expect(h.host.textContent!.split(said)).toHaveLength(2),
      );
    },
  );

  // Go says it with its state until its core ends or the next change, so no later answer takes the
  // sentence away: not a check that fails and withdraws what it had.
  it.each([
    [
      "SETTINGS_SAVED_ACCESS_HELD",
      "Saved. Farol stopped serving the earlier access but could not record that.",
    ],
    [
      "SETTINGS_SAVED_ACCESS_UNPROVEN",
      "Saved, but Farol cannot confirm that the earlier access has ended.",
    ],
    [
      "SETTINGS_CHANGE_NOT_SAVED",
      "your last change of access may not have been saved. Look at the folders and their access. Make the change again, or use these settings as they are.",
    ],
  ] as const)("keeps saying %s until the next core", async (held, said) => {
    const home = await mount({
      shell: true,
      value: reducible(),
      accessHeld: held,
    });
    await act(async () => home.c.navigate({ area: "home" }));
    expect(home.host.textContent!.split(said)).toHaveLength(2);
    await home.dispose();
    const value = reducible();
    value.computer.workspaces[1]!.accessCheck = null;
    const h = await mount({ step: "folders", value, accessHeld: held });
    const once = () => expect(h.host.textContent!.split(said)).toHaveLength(2);
    once();
    h.reply(async () => ({
      ok: false,
      error: "WORKSPACE_VERIFICATION_FAILED",
      snapshot: h.configuration(),
    }));
    await h.click("Check access");
    await vi.waitFor(() =>
      expect(h.f.api.configure).toHaveBeenCalledWith(
        expect.objectContaining({ kind: "computer.verify-workspace" }),
      ),
    );
    once();
  });

  const USE = "Use these settings";
  const maySave = "your last change of access may not have been saved. ";
  const unheld = () => ({
    ok: true,
    snapshot: { status: "ready", settings: reducible() },
  });

  it.each([
    ["folder", "The folder scratch is still allowed."],
    ["writing", "Writing in the folder scratch is still allowed."],
  ] as const)(
    "names the %s that stays allowed, and uses the settings on Home",
    async (allowed, said) => {
      const h = await mount({
        shell: true,
        value: reducible(),
        accessHeld: "SETTINGS_CHANGE_NOT_SAVED",
        accessStays: { allowed, folder: "scratch" },
      });
      await act(async () => h.c.navigate({ area: "home" }));
      expect(h.host.textContent).toContain(maySave + said);
      h.reply(async () => ({
        ok: false,
        error: "AUTHORITY_CHANGE_IN_PROGRESS",
        snapshot: h.configuration(),
      }));
      await h.click(USE);
      await vi.waitFor(() =>
        expect(h.host.textContent).toContain(
          "Not changed: another change in Farol is not finished.",
        ),
      );
      h.reply(async () => unheld());
      await h.click(USE);
      await vi.waitFor(() => expect(h.button(USE)).toBeUndefined());
      expect(h.f.api.configure).toHaveBeenLastCalledWith({
        kind: "computer.keep-settings",
      });
      expect(h.host.textContent).not.toContain(maySave);
    },
  );

  it("uses no settings from Home once the change is no longer held", async () => {
    const h = await mount({
      shell: true,
      value: reducible(),
      accessHeld: "SETTINGS_CHANGE_NOT_SAVED",
      accessStays: { allowed: "folder", folder: "scratch" },
    });
    await act(async () => h.c.navigate({ area: "home" }));
    const button = h.button(USE)!;
    const settled = {
      ...h.c.getSnapshot(),
      configuration: { status: "ready" as const, settings: reducible() },
    };
    const latest = vi.spyOn(h.c, "getSnapshot").mockReturnValue(settled);
    // The press lands on the card that was drawn before.
    await act(async () => button.click());
    latest.mockRestore();
    expect(h.f.api.configure).not.toHaveBeenCalledWith({
      kind: "computer.keep-settings",
    });
  });

  // The step that refuses Connect says what Home says, and has the same way out.
  it("refuses Connect with the words of the card, until the settings are used", async () => {
    const h = await mount({
      step: "connection",
      value: reducible(),
      accessHeld: "SETTINGS_CHANGE_NOT_SAVED",
      accessStays: { allowed: "folder", folder: "scratch" },
    });
    h.reply(async () => ({
      ok: false,
      error: "SETTINGS_CHANGE_NOT_SAVED",
      snapshot: h.configuration(),
    }));
    await act(async () => {
      await h.c.configure(
        { kind: "connector.start" },
        "settings:connector.start:",
      );
    });
    const said = `${maySave}The folder scratch is still allowed.`;
    await vi.waitFor(() =>
      expect(h.host.textContent!.split(said)).toHaveLength(2),
    );
    expect(h.host.textContent).not.toContain("This change was not saved.");
    h.reply(async () => unheld());
    await h.click(USE);
    await vi.waitFor(() => expect(h.host.textContent).not.toContain(maySave));
    expect(h.button(USE)).toBeUndefined();
  });

  it("does not call a refusal the last action once a later change was applied", async () => {
    const h = await folders(reducible());
    h.reply(async () => ({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
      snapshot: h.configuration(),
    }));
    await h.click("Remove scratch");
    const headline = () =>
      h.host.querySelector(".setup-gate-status strong")?.textContent;
    await vi.waitFor(() => expect(headline()).toBe("An action was refused"));
    h.reply(async () => ({ ok: true, snapshot: h.configuration() }));
    await change(controls(h).grant, "write");
    const applied = reducible();
    applied.computer.workspaces[0]!.access = "write";
    await h.publish(applied);
    expect(h.sent().at(-1)).toMatchObject({ kind: "computer.update-access" });
    expect(headline()).toBe("An action was refused");
  });

  it("says once why Go refused a removal", async () => {
    const h = await folders(reducible());
    h.reply(async () => ({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
      snapshot: h.configuration(),
    }));
    await h.click("Remove scratch");
    const reason =
      "Not changed: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.";
    await vi.waitFor(() =>
      expect(h.host.textContent!.split(reason)).toHaveLength(2),
    );
  });

  it("allows the check again after one that saved the folder alone", async () => {
    const value = reducible();
    value.computer.workspaces[1]!.accessCheck = null;
    const h = await folders(value);
    h.reply(async () => ({
      ok: false,
      error: "SETTINGS_NOT_SAVED_FOLDER_SAVED",
      snapshot: h.configuration(),
    }));
    await h.click("Check access");
    await vi.waitFor(() =>
      expect(h.host.textContent).toContain(
        "The folder is saved, its check is not. Check it again.",
      ),
    );
    await h.click("Check access");
    await vi.waitFor(() =>
      expect(h.sent().map((command) => command.kind)).toEqual([
        "computer.verify-workspace",
        "computer.verify-workspace",
      ]),
    );
  });

  it("shows Go's refusal of a reduction and keeps the lost answer under it", async () => {
    const value = reducible();
    const h = await folders(value);
    h.reply(async () => {
      throw Error("scripted lost removal acknowledgement");
    });
    await h.click("Remove scratch");
    await vi.waitFor(() => expect(disabled(h)).toEqual(takingOnly));
    h.reply(async () => ({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
      snapshot: h.configuration(),
    }));
    await h.click("Remove scratch");
    await vi.waitFor(() =>
      expect(h.host.textContent).toContain(
        "Not changed: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.",
      ),
    );
    expect(
      h.c.getSnapshot().intents[
        `settings:computer.remove-workspace:${scratchId}`
      ]?.state,
    ).toBe("unknown");
    expect(disabled(h)).toEqual(takingOnly);
    // It is an alert when it happens, and a status when the owner comes back.
    const role = () =>
      [...h.host.querySelectorAll(".setup-result")]
        .find((e) => e.textContent?.startsWith("Not changed: another change"))
        ?.getAttribute("role");
    expect(role()).toBe("alert");
    expect(
      h.host.querySelector(".setup-gate-status")?.getAttribute("role"),
    ).toBe("status");
    await h.navigate("connection");
    await h.navigate("folders");
    expect(role()).toBe("status");
  });

  it("ends the hold of an undelivered edit with its folder", async () => {
    const value = quiet();
    value.computer.pendingEdit = {
      operationId: "55555555-5555-4555-8555-555555555555",
      workspaceId: "66666666-6666-4666-8666-666666666666",
      relativePath: "notes.md",
      computerGeneration: value.computer.generation,
      submittedAt: "2026-12-23T10:00:00.000Z",
    };
    const h = await folders(value);
    expect(commandAllowed(h.c.getSnapshot(), "computer.choose-workspace")).toBe(
      true,
    );
  });
});

describe("Setup Folders page after a folder check nobody confirmed", () => {
  // A read cannot show a check that recorded nothing, and Go's read of a
  // folder ends within its own bound: past it, nothing of the check can land.
  it.each(["a lost reply", "an unconfirmed record"])(
    "frees the controls by itself after %s, without asking again",
    async (ending) => {
      vi.useFakeTimers();
      try {
        const h = await folders(quiet());
        h.reply(async (command) => {
          if (command.kind !== "computer.verify-workspace")
            return { ok: true, snapshot: h.configuration() };
          if (ending === "a lost reply") throw Error("scripted lost reply");
          return {
            ok: false,
            error: "SETTINGS_WRITE_FAILED",
            snapshot: h.configuration(),
          };
        });
        const add = () => h.button("+ Add workspace")!;
        await act(async () =>
          h.row("scratch").querySelector("button")!.click(),
        );
        expect(add().disabled).toBe(true);
        await act(async () => vi.advanceTimersByTimeAsync(59_000));
        expect(add().disabled).toBe(true);
        await act(async () => vi.advanceTimersByTimeAsync(2_000));
        expect(add().disabled).toBe(false);
        expect(h.row("scratch").querySelector("button")!.disabled).toBe(false);
        expect(h.host.textContent).toContain(
          "The last folder check was not confirmed. Each folder shows what is saved; use Check access where it has not passed.",
        );
        expect(h.host.textContent).not.toContain("could not be confirmed");
        expect(
          h.sent().filter(({ kind }) => kind === "computer.verify-workspace"),
        ).toHaveLength(1);
      } finally {
        vi.useRealTimers();
      }
    },
  );
});

describe("Setup Folders page after a release whose first read failed", () => {
  // These are reads only: the check itself is never sent again.
  it("reads again until the controls are free", async () => {
    vi.useFakeTimers();
    try {
      const h = await folders(quiet());
      h.reply(async (command) => {
        if (command.kind === "computer.verify-workspace")
          throw Error("scripted lost reply");
        return { ok: true, snapshot: h.configuration() };
      });
      const add = () => h.button("+ Add workspace")!;
      await act(async () => h.row("scratch").querySelector("button")!.click());
      vi.mocked(h.f.api.bootstrap).mockRejectedValueOnce(Error("no engine"));
      await act(async () => vi.advanceTimersByTimeAsync(61_000));
      expect(add().disabled).toBe(true);
      await act(async () => vi.advanceTimersByTimeAsync(6_000));
      expect(add().disabled).toBe(false);
      expect(
        h.sent().filter(({ kind }) => kind === "computer.verify-workspace"),
      ).toHaveLength(1);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("Setup Folders page after a folder is removed from a connected Mac", () => {
  // What ChatGPT is told when its connection stops for a change of access rests
  // on this: nobody presses Connect.
  it("checks the folders that stay and connects again by itself", async () => {
    const h = await folders(twoFolders());
    let saved = h.configuration();
    const change = (edit: (settings: typeof saved.settings) => void) => {
      const settings = structuredClone(saved.settings);
      settings.revision += 1;
      edit(settings);
      saved = { status: "ready" as const, settings };
      return { ok: true as const, snapshot: saved };
    };
    const runtime = saved.settings.connectors.secureMcp.runtime!;
    h.reply(async (command) => {
      if (command.kind === "computer.remove-workspace")
        return change((s) => {
          s.computer.generation += 1;
          s.computer.workspaces = s.computer.workspaces.filter(
            (w) => w.workspaceId !== command.workspaceId,
          );
          s.connectors.secureMcp.runtime = null;
          s.connectors.secureMcp.challenge = null;
        });
      if (
        command.kind === "computer.verify-workspace" ||
        command.kind === "computer.check-folder"
      )
        return change((s) => {
          const folder = s.computer.workspaces.find(
            (w) => w.workspaceId === command.workspaceId,
          )!;
          folder.accessCheck = {
            ...folder.accessCheck!,
            checkId: command.checkId!,
            computerGeneration: s.computer.generation,
          };
          s.setup.computer.verified = {
            ...s.setup.computer.verified!,
            workspaceId: command.workspaceId,
            configRevision: s.computer.generation,
          };
        });
      if (command.kind === "connector.start")
        return change((s) => {
          s.connectors.secureMcp.runtime = {
            ...runtime,
            computerGeneration: s.computer.generation,
            runtimeGeneration: "e".repeat(64),
          };
        });
      return { ok: true, snapshot: saved };
    });
    await h.click("Remove scratch");
    await vi.waitFor(() =>
      expect(h.sent().map((command) => command.kind)).toEqual([
        "computer.remove-workspace",
        "computer.verify-workspace",
        "connector.start",
      ]),
    );
    expect(h.host.textContent).not.toContain("still stopped");
  });
});

describe("Setup Folders page after a failed check of a connected Mac", () => {
  it("says the connection is still stopped and offers Connect", async () => {
    const h = await folders(readySettings());
    const stopped = () => {
      const settings = structuredClone(h.configuration().settings);
      settings.revision += 1;
      settings.connectors.secureMcp.runtime = null;
      settings.connectors.secureMcp.challenge = null;
      return { status: "ready" as const, settings };
    };
    let saved = h.configuration();
    h.reply(async (command) => {
      if (command.kind === "connector.stop") {
        saved = stopped();
        return { ok: true, snapshot: saved };
      }
      return command.kind === "computer.verify-workspace"
        ? { ok: false, error: "WORKSPACE_NOT_FOUND", snapshot: saved }
        : { ok: true, snapshot: saved };
    });
    expect(h.host.textContent).not.toContain("still stopped");
    await act(async () => h.row("project").querySelector("button")!.click());
    expect(h.host.textContent).toContain(
      "The connection to this Mac was stopped for the folder check and is still stopped.",
    );
    await h.click("Connect");
    expect(h.sent().at(-1)).toEqual({ kind: "connector.start" });
  });

  it.each([
    [
      "AUTHORITY_STOP_UNFINISHED",
      "Not connected: an earlier change did not finish. Quit Farol, open it again and connect again.",
    ],
    [
      "AUTHORITY_CHANGE_IN_PROGRESS",
      "Not connected: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.",
    ],
    [
      "CONNECTOR_START_FAILED",
      "Farol could not connect. Check the folder's access, then Connect again.",
    ],
  ])("says why that Connect was refused with %s", async (code, sentence) => {
    const h = await folders(readySettings());
    let saved = h.configuration();
    h.reply(async (command) => {
      if (command.kind === "connector.start")
        return { ok: false, error: code, snapshot: saved };
      if (command.kind === "connector.stop") {
        const settings = structuredClone(saved.settings);
        settings.revision += 1;
        settings.connectors.secureMcp.runtime = null;
        settings.connectors.secureMcp.challenge = null;
        saved = { status: "ready" as const, settings };
        return { ok: true, snapshot: saved };
      }
      return { ok: false, error: "WORKSPACE_NOT_FOUND", snapshot: saved };
    });
    await act(async () => h.row("project").querySelector("button")!.click());
    await h.click("Connect");
    const beside = [...h.host.querySelectorAll("button")].find(
      (button) => button.textContent === "Connect",
    )!.parentElement!;
    expect(beside.querySelector("p")!.textContent).toContain(sentence);
    // No place on the page speaks of a change where a connection was refused.
    expect(h.host.textContent).not.toContain("Not changed:");
  });

  // The page sends the owner to check again: the connection stays owed.
  it.each(["passes", "fails"])(
    "still offers Connect after a second check that %s",
    async (second) => {
      const h = await folders(readySettings());
      let saved = h.configuration();
      let checks = 0;
      h.reply(async (command) => {
        if (command.kind === "connector.stop") {
          const settings = structuredClone(saved.settings);
          settings.revision += 1;
          settings.connectors.secureMcp.runtime = null;
          settings.connectors.secureMcp.challenge = null;
          saved = { status: "ready" as const, settings };
          return { ok: true, snapshot: saved };
        }
        if (command.kind !== "computer.verify-workspace")
          return { ok: true, snapshot: saved };
        checks += 1;
        return checks === 1 || second === "fails"
          ? { ok: false, error: "WORKSPACE_NOT_FOUND", snapshot: saved }
          : { ok: true, snapshot: saved };
      });
      const check = () => h.row("project").querySelector("button")!;
      await act(async () => check().click());
      expect(h.host.textContent).toContain("still stopped");
      await act(async () => check().click());
      expect(checks).toBe(2);
      expect(h.host.textContent).toContain("still stopped");
      await h.click("Connect");
      expect(h.sent().at(-1)).toEqual({ kind: "connector.start" });
    },
  );

  it("forgets the folder check once the connection is back", async () => {
    const h = await folders(readySettings());
    const connected = h.configuration();
    const later = (runtime: boolean) => {
      const settings = structuredClone(h.configuration().settings);
      settings.revision += 1;
      settings.connectors.secureMcp.runtime = runtime
        ? connected.settings.connectors.secureMcp.runtime
        : null;
      return { status: "ready" as const, settings };
    };
    let saved = connected;
    h.reply(async (command) => {
      if (
        command.kind === "connector.stop" ||
        command.kind === "connector.start"
      ) {
        saved = later(command.kind === "connector.start");
        return { ok: true, snapshot: saved };
      }
      return command.kind === "computer.verify-workspace"
        ? { ok: false, error: "WORKSPACE_NOT_FOUND", snapshot: saved }
        : { ok: true, snapshot: saved };
    });
    await act(async () => h.row("project").querySelector("button")!.click());
    expect(h.host.textContent).toContain("still stopped");
    await h.click("Connect");
    expect(h.host.textContent).not.toContain("still stopped");
    // Stopped later, by the owner: not by any folder check.
    saved = later(false);
    await h.publish(saved.settings);
    expect(h.host.textContent).not.toContain("still stopped");
  });

  it("forgets it when the connection returns while the page is closed", async () => {
    const h = await folders(readySettings());
    const connected = h.configuration();
    const later = (runtime: boolean) => {
      const settings = structuredClone(h.configuration().settings);
      settings.revision += 1;
      settings.connectors.secureMcp.runtime = runtime
        ? connected.settings.connectors.secureMcp.runtime
        : null;
      return { status: "ready" as const, settings };
    };
    let saved = connected;
    h.reply(async (command) => {
      if (command.kind === "connector.stop") {
        saved = later(false);
        return { ok: true, snapshot: saved };
      }
      return command.kind === "computer.verify-workspace"
        ? { ok: false, error: "WORKSPACE_NOT_FOUND", snapshot: saved }
        : { ok: true, snapshot: saved };
    });
    await act(async () => h.row("project").querySelector("button")!.click());
    expect(h.host.textContent).toContain("still stopped");
    // Connected and later disconnected on Connect this Mac.
    await h.navigate("connection");
    await h.publish(later(true).settings);
    await h.publish(later(false).settings);
    await h.navigate("folders");
    expect(h.host.textContent).not.toContain("still stopped");
  });
});

describe("Setup Folders page after an edit of unknown outcome", () => {
  const operationId = "55555555-5555-4555-8555-555555555555";
  const intention = `settings:computer.apply-workspace-edit:${operationId}`;
  const apply = {
    kind: "computer.apply-workspace-edit",
    operationId,
    oldText: "old",
    newText: "new",
  } as const;
  const fenced = "The last action could not be confirmed.";

  // The owner's window through Apply and Observe: the edit is unconfirmed,
  // Farol has marked the folder and the result is not delivered yet.
  async function unconfirmed(check: "checking" | "failed", reply?: "lost") {
    const value = quiet();
    const h = await folders(value, check);
    const workspaceId = value.computer.workspaces[0]!.workspaceId;
    const pending = structuredClone(value);
    pending.revision++;
    pending.setup.computer.outcomeUnknown = true;
    if (check === "failed")
      for (const folder of pending.computer.workspaces)
        folder.accessCheck = null;
    pending.computer.pendingEdit = {
      operationId,
      workspaceId,
      relativePath: "file.txt",
      computerGeneration: pending.computer.generation,
      submittedAt: "2026-12-23T10:00:00.000Z",
    };
    const snapshot = (settings: typeof pending) => ({
      status: "ready" as const,
      settings,
      ...(settings.setup.computer.outcomeUnknown ? { folderCheck: check } : {}),
    });
    const answer = async () => ({
      ok: false,
      error: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
      snapshot: snapshot(pending),
    });
    h.reply(async () => {
      if (reply === "lost") throw Error("scripted lost reply");
      return answer();
    });
    await act(async () => void (await h.c.configure(apply, intention)));
    h.reply(answer);
    await act(async () => void (await h.c.observeWorkspaceEdit(operationId)));
    const delivered = structuredClone(pending);
    delivered.revision++;
    delivered.computer.pendingEdit = null;
    const allowed = (
      kind: ProductConfigurationCommand["kind"],
      folder?: string,
    ) => commandAllowed(h.c.getSnapshot(), kind, folder);
    const acknowledge = async (lost = false) => {
      h.reply(async () => {
        if (lost) throw Error("scripted lost acknowledgement");
        return { ok: true, snapshot: snapshot(delivered) };
      });
      await act(async () => {
        await h.c.acknowledgeWorkspaceEdit(operationId);
      });
    };
    return { h, workspaceId, delivered, allowed, acknowledge };
  }

  it("fences all but the Stop until the result is delivered, because the owner's Stop always goes to Go", async () => {
    const e = await unconfirmed("checking");
    expect(e.h.c.getSnapshot().workspaceEditDelivery).toBe(operationId);
    expect(e.allowed("computer.verify-workspace", e.workspaceId)).toBe(false);
    expect(e.allowed("connector.stop")).toBe(true);
  });

  it("asks nothing once it is delivered, and nothing after a passed check", async () => {
    const e = await unconfirmed("checking");
    await e.acknowledge();
    // The edit itself stays unknown and is not offered again.
    expect(e.h.c.getSnapshot().intents[intention]?.state).toBe("unknown");
    expect(e.h.host.textContent).toContain("Farol is checking folder access.");
    // Neither the rows nor the step's own summary asks the owner anything.
    expect(e.h.host.textContent).not.toContain("could not be confirmed");
    expect(e.h.button("Continue")!.disabled).toBe(true);
    expect(e.allowed("computer.verify-workspace", e.workspaceId)).toBe(true);
    expect(e.allowed("connector.stop")).toBe(true);
    expect(e.allowed("computer.check-folder", e.workspaceId)).toBe(false);
    const passed = structuredClone(e.delivered);
    passed.revision++;
    passed.setup.computer.outcomeUnknown = false;
    await e.h.publish(passed);
    expect(e.h.host.textContent).not.toContain(fenced);
    expect(e.h.host.textContent).not.toContain(
      "Farol is checking folder access.",
    );
    expect(e.allowed("computer.check-folder", e.workspaceId)).toBe(true);
    const again = await e.h.c.configure(apply, "another-apply-intention");
    expect(again.code).toBe("WORKSPACE_EDIT_ALREADY_CONSUMED");
  });

  it("offers the ordinary check once Farol's own is exhausted", async () => {
    const e = await unconfirmed("failed");
    await e.acknowledge();
    expect(e.h.host.textContent).not.toContain("could not be confirmed");
    expect(e.h.host.textContent).toContain(
      "Workspace access has not passed its check.",
    );
    expect(e.h.button("Continue")!.disabled).toBe(true);
    const reply = vi.fn(async (_command: ProductConfigurationCommand) => ({
      ok: true as const,
      snapshot: e.h.configuration(),
    }));
    e.h.reply(reply);
    await e.h.click("Check access");
    await vi.waitFor(() => expect(reply).toHaveBeenCalled());
    expect(reply.mock.calls[0]![0]).toMatchObject({
      kind: "computer.verify-workspace",
    });
  });

  it("keeps the fence over a lost acknowledgement, but not on the Stop, which always goes to Go", async () => {
    const e = await unconfirmed("checking");
    await e.acknowledge(true);
    await e.h.publish(e.delivered);
    expect(e.h.host.textContent).toContain(fenced);
    expect(e.allowed("computer.verify-workspace", e.workspaceId)).toBe(false);
    expect(e.allowed("connector.stop")).toBe(true);
  });

  it("keeps the fence when the edit left the document unacknowledged", async () => {
    const e = await unconfirmed("checking");
    await e.h.publish(e.delivered);
    expect(e.h.host.textContent).toContain(fenced);
    expect(e.allowed("computer.verify-workspace", e.workspaceId)).toBe(false);
  });

  it.each([
    ["another edit's", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"],
    ["a write of settings", "SETTINGS_WRITE_FAILED"],
  ])("keeps the fence over %s unknown outcome", async (_name, code) => {
    const e = await unconfirmed("checking");
    await e.acknowledge();
    e.h.reply(async () => ({
      ok: false,
      error: code,
      snapshot: { status: "ready", settings: e.delivered },
    }));
    await act(async () => {
      await e.h.c.observeWorkspaceEdit("66666666-6666-4666-8666-666666666666");
    });
    expect(e.allowed("computer.verify-workspace", e.workspaceId)).toBe(false);
  });

  it("keeps the fence over an Apply whose reply was lost", async () => {
    const e = await unconfirmed("checking", "lost");
    await e.acknowledge();
    expect(e.allowed("computer.verify-workspace", e.workspaceId)).toBe(false);
  });
});
