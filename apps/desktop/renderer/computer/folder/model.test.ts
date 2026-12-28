import { describe, expect, it } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import type { ProductSettings } from "../../../../../src/pkg/product-settings/contract";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { commandsReady, folderDisplayName, foldersPage } from "./model";

type Input = {
  change?: (settings: ProductSettings) => void;
  snapshot?: Record<string, unknown>;
  flow?: {
    busy?: boolean;
    held?: boolean;
    stopped?: boolean;
    lapsed?: boolean;
  };
  refused?: string;
  /** The commands that are not allowed; those that take away as `kind:reduces`. */
  denied?: readonly string[];
  pause?: string | null;
};
function page({
  change = () => {},
  snapshot = {},
  flow = {},
  refused,
  denied = [],
  pause = null,
}: Input = {}) {
  const settings = guidedSettingsFixture();
  change(settings);
  return foldersPage(
    {
      status: "current",
      runtime: "ready",
      buildId: fixtureBuildId,
      configuration: { status: "ready", settings },
      ...snapshot,
    } as unknown as WindowSnapshot,
    settings,
    {
      access: {
        requiresReadback: () => flow.held === true,
        checkLapsed: () => flow.lapsed === true,
      },
      busy: flow.busy === true,
      stopped: flow.stopped === true,
      connectRefused: refused
        ? { id: "settings:connector.start:", state: "refused", code: refused }
        : null,
    } as unknown as Parameters<typeof foldersPage>[2],
    {
      allowed: (kind, _, reduces) =>
        !denied.includes(reduces ? `${kind}:reduces` : kind),
      computerPauseReason: pause,
    },
  );
}
const writable = (settings: ProductSettings) => {
  settings.computer.workspaces[0]!.access = "write";
};
const allReady = (settings: ProductSettings) => {
  settings.computer.commands = "workspace";
  settings.computer.filePolicy = "approved-roots-v1";
  settings.computer.workspaces[0]!.gitHistoryApproved = true;
};
const earlierPolicy = (settings: ProductSettings) => {
  delete (settings.computer as { filePolicy?: unknown }).filePolicy;
};
const writableReady = (settings: ProductSettings) => {
  writable(settings);
  allReady(settings);
};
const earlierReady = (settings: ProductSettings) => {
  allReady(settings);
  earlierPolicy(settings);
};
const noFolders = (settings: ProductSettings) => {
  settings.computer.workspaces = [];
};
const disconnected = (settings: ProductSettings) => {
  settings.connectors.secureMcp.runtime = null;
};
/** What holds each control of a page with one folder. */
const held = (input: Input) => {
  const { folders, commands, add } = page(input);
  const { access, check, remove } = folders[0]!;
  return {
    access: access.held,
    commands: commands.held,
    check,
    remove,
    add: add.held,
  };
};

describe("commandsReady", () => {
  it("needs the commands, the policy and every folder's Git history", () => {
    const { computer } = guidedSettingsFixture();
    const folder = { ...computer.workspaces[0]!, gitHistoryApproved: true };
    const ready = {
      ...computer,
      commands: "workspace" as const,
      filePolicy: "approved-roots-v1" as const,
      workspaces: [folder],
    };
    expect(commandsReady(ready)).toBe(true);
    expect(commandsReady({ ...ready, commands: "verification" })).toBe(false);
    const { filePolicy: _, ...earlier } = ready;
    expect(commandsReady(earlier as typeof ready)).toBe(false);
    expect(
      commandsReady({
        ...ready,
        workspaces: [folder, { ...folder, gitHistoryApproved: false }],
      }),
    ).toBe(false);
  });
});

describe("what holds a control", () => {
  const free = {
    access: null,
    commands: null,
    check: null,
    remove: null,
    add: null,
  };
  it("is nothing on a page at rest", () => {
    expect(held({})).toEqual(free);
  });
  it("is a change under way, for every control", () => {
    const running = {
      access: "running",
      commands: "running",
      check: "running",
      remove: "running",
      add: "running",
    };
    expect(held({ flow: { busy: true } })).toEqual(running);
    expect(
      held({
        flow: { busy: true, held: true },
        change: writableReady,
      }),
    ).toEqual(running);
  });
  it("is an unconfirmed change, but not where access is taken away", () => {
    const flow = { held: true };
    expect(held({ flow })).toEqual({
      access: "unconfirmed",
      commands: "unconfirmed",
      check: "unconfirmed",
      remove: null,
      add: "unconfirmed",
    });
    expect(held({ flow, change: writableReady })).toMatchObject({
      access: null,
      commands: null,
    });
  });
  it("is a command that is not allowed, each its own", () => {
    const only = (denied: string, over: object, change?: Input["change"]) =>
      expect(held({ denied: [denied], ...(change ? { change } : {}) })).toEqual(
        { ...free, ...over },
      );
    const no = "not-allowed";
    only("computer.update-access", { access: no });
    only("computer.update-access", {}, writable);
    only("computer.update-access:reduces", { access: no }, writable);
    only("computer.update-commands", { commands: no });
    only("computer.update-commands", {}, allReady);
    only("computer.update-commands:reduces", { commands: no }, allReady);
    only("computer.update-file-policy", { commands: no }, earlierPolicy);
    only("computer.update-file-policy", {}, (settings) => {
      settings.computer.filePolicy = "approved-roots-v1";
    });
    only("computer.verify-workspace", { check: no });
    only("computer.remove-workspace", { remove: no });
    only("computer.choose-workspace", { add: no });
  });
});

describe("a folder's row", () => {
  it("shows a check only where the settings of this build hold it", () => {
    const shown = (input: Input) => {
      const { checked, unchecked } = page(input).folders[0]!;
      return checked ? "checked" : unchecked;
    };
    const failed = "Workspace access has not passed its check.";
    expect(shown({})).toBe("checked");
    expect(shown({ pause: "Wait." })).toBe("Wait.");
    expect(shown({ snapshot: { status: "stale" } })).toBe(failed);
    expect(shown({ snapshot: { runtime: "starting" } })).toBe(failed);
    expect(shown({ snapshot: { buildId: "b".repeat(64) } })).toBe(failed);
    expect(
      shown({
        change: (settings) => {
          settings.setup.computer.outcomeUnknown = true;
        },
      }),
    ).toBe(failed);
    // An engine that is down says so itself.
    expect(
      shown({ pause: "Wait.", snapshot: { engine: "stopped" } }),
    ).toBeNull();
  });
  it("notes a folder that others can write only while it is checked", () => {
    const change = (settings: ProductSettings) => {
      settings.computer.workspaces[0]!.accessCheck!.writableByOthers = true;
    };
    expect(page({ change }).folders[0]!.writableByOthers).toBe(true);
    expect(page({ change, pause: "Wait." }).folders[0]!.writableByOthers).toBe(
      false,
    );
    expect(page().folders[0]!.writableByOthers).toBe(false);
  });
});

describe("the page's notes", () => {
  it("says how the commands stand", () => {
    const note = (change: Input["change"] & {}) =>
      page({ change }).commands.note;
    expect(
      note((settings) => {
        settings.computer.commands = "none";
      }),
    ).toBeNull();
    expect(
      note((settings) => {
        settings.computer.commands = "verification";
      }),
    ).toBe("git-only");
    expect(note(allReady)).toBeNull();
    expect(note(earlierReady)).toBe("earlier-policy");
    expect(
      note((settings) => {
        allReady(settings);
        settings.computer.workspaces[0]!.gitHistoryApproved = false;
      }),
    ).toBe("select");
  });
  it("says why the add button is paused only where no row does", () => {
    const blocked = (input: Input) => page(input).add.blocked;
    expect(blocked({ pause: "Wait." })).toBeNull();
    expect(blocked({ pause: "Wait.", change: noFolders })).toBe("Wait.");
    expect(
      blocked({ pause: "Wait.", change: noFolders, flow: { busy: true } }),
    ).toBeNull();
    expect(
      blocked({
        pause: "Wait.",
        change: noFolders,
        snapshot: { engine: "stopped" },
      }),
    ).toBeNull();
  });
  it("offers the connection that a check left stopped", () => {
    const left = (input: Input) =>
      page({ change: disconnected, flow: { stopped: true }, ...input })
        .leftStopped;
    expect(left({})).toEqual({
      said: "The connection to this Mac was stopped for the folder check and is still stopped.",
      connect: null,
    });
    expect(left({ refused: "SOMETHING_ELSE" })?.said).toBe(
      "Farol could not connect. Check the folder's access, then Connect again.",
    );
    expect(left({ denied: ["connector.start"] })?.connect).toBe("not-allowed");
    expect(left({ change: () => {} })).toBeNull();
    expect(left({ flow: {} })).toBeNull();
    expect(left({ flow: { stopped: true, busy: true } })).toBeNull();
    expect(left({ flow: { stopped: true, held: true } })).toBeNull();
    expect(left({ snapshot: { engine: "stopped" } })).toBeNull();
  });
  it("says that a check lapsed and that there are too many folders", () => {
    expect(page()).toMatchObject({ lapsed: false, tooMany: null });
    const full = page({
      flow: { lapsed: true },
      change: ({ computer }) => {
        computer.workspaces = Array.from({ length: 33 }, (_, index) => ({
          ...computer.workspaces[0]!,
          workspaceId: `w${index}`,
        }));
      },
    });
    expect(full.lapsed).toBe(true);
    expect(full.tooMany).toContain("Remove one first.");
  });
});

it("displays actual folders rather than internal test labels", () => {
  const folder = {
    ...guidedSettingsFixture().computer.workspaces[0]!,
    root: "/tmp/another-project",
    label: "Internal test fixture",
  };
  expect(folderDisplayName(folder)).toBe("another-project");
});
