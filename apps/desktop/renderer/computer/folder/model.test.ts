import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import type { ProductSettings } from "../../../ipc/configuration/contract";
import type { WindowSnapshot } from "../../contract/snapshot";
import { folderDisplayName, folderLabels, foldersPage } from "./model";

const folderSet = {
  identified: 1,
  exclusions: 0,
  folderLimit: 32,
  exclusionLimit: 32,
  addLimit: 32,
  commandChoices: ["none", "workspace", "full"],
  commandsReady: false,
};
const readySet = { ...folderSet, commandsReady: true };
type Input = {
  set?: typeof folderSet;
  checked?: boolean;
  change?: (settings: ProductSettings) => void;
  snapshot?: Record<string, unknown>;
  flow?: {
    busy?: boolean;
    held?: boolean;
    stopped?: boolean;
  };
  refused?: string;
  /** The commands that are not allowed; those that take away as `kind:reduces`. */
  denied?: readonly string[];
  pause?: string | null;
};
function page({
  checked = true,
  change = () => {},
  set,
  snapshot = {},
  flow = {},
  refused,
  denied = [],
  pause = null,
}: Input = {}) {
  const settings = guidedSettingsFixture();
  change(settings);
  const reply = {
    ...published(settings, fixtureBuildId),
    sequence: "1",
    engineGeneration: 1,
    assessment: {
      buildId: fixtureBuildId,
      runtimeCurrent: false,
      confirmed: false,
      connectorUncertain: false,
      taskReady: false,
      holds: {
        ordinary: false,
        recovering: false,
        checking: false,
        chat: false,
      },
      folders: settings.computer.workspaces.map(({ workspaceId }) => ({
        workspaceId,
        checked,
        readCandidate: false,
      })),
    },
  };
  return foldersPage(
    {
      status: "current",
      runtime: "ready",
      buildId: fixtureBuildId,
      configuration: set ? { ...reply, folderSet: set } : reply,
      ...snapshot,
    } as unknown as WindowSnapshot,
    settings,
    {
      unconfirmed: flow.held === true,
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
    commands: commands.choices.find(
      ({ level }) =>
        level === (commands.value === "workspace" ? "none" : "workspace"),
    )?.held,
    check,
    remove,
    add: add.held,
  };
};

it("uses the reported readiness even where saved approvals look complete", () => {
  expect(page({ change: allReady, set: folderSet }).commands.value).not.toBe(
    "workspace",
  );
  expect(
    page({ set: { ...folderSet, commandsReady: true } }).commands.value,
  ).toBe("workspace");
});

it("permits full withdrawal over an unconfirmed change without reporting readiness", () => {
  const { commands } = page({
    change: (settings) => {
      settings.computer.commands = "full";
    },
    flow: { held: true },
    denied: ["computer.guide-folder", "computer.update-commands"],
    set: folderSet,
  });
  expect(commands).toEqual({
    value: "full",
    note: "full",
    choices: [
      { level: "none", held: null },
      { level: "workspace", held: "unconfirmed" },
      { level: "full", held: "unconfirmed" },
    ],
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
  it("keeps withdrawals available during a change", () => {
    const running = {
      access: "running",
      commands: "running",
      check: "running",
      remove: null,
      add: "running",
    };
    expect(held({ flow: { busy: true } })).toEqual(running);
    expect(
      held({
        flow: { busy: true, held: true },
        change: writableReady,
        set: readySet,
      }),
    ).toEqual({ ...running, access: null, commands: null });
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
    expect(held({ flow, change: writableReady, set: readySet })).toMatchObject({
      access: null,
      commands: null,
    });
  });
  it("is a command that is not allowed, each its own", () => {
    const only = (denied: string, over: object, change?: Input["change"]) =>
      expect(
        held({
          denied: [denied],
          ...(change ? { change, set: readySet } : {}),
        }),
      ).toEqual({ ...free, ...over });
    const no = "not-allowed";
    only("computer.guide-folder", { access: no, commands: no, check: no });
    only("computer.guide-folder", { check: no }, writableReady);
    only(
      "computer.guide-folder:reduces",
      { access: no, commands: no },
      writableReady,
    );
    only("computer.remove-workspace", { remove: no });
    only("computer.choose-workspace", { add: no });
  });
});

describe("a folder's row", () => {
  it("shows only the current build’s assessed check", () => {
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
    expect(shown({ checked: false })).toBe(failed);
    expect(
      shown({
        snapshot: { configuration: published(guidedSettingsFixture()) },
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
    expect(page({ change: allReady, set: readySet }).commands.note).toBeNull();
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
      said: "The connection to this Mac is still stopped. Choose Connect to start it again.",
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
  it("says that there are too many folders", () => {
    expect(page().tooMany).toBeNull();
    const full = page({ set: { ...folderSet, identified: 33 } });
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

it.each([
  { roots: ["/Users/Sam/Notes"], labels: ["Notes"] },
  {
    roots: ["/Users/Sam/Notes", "/Volumes/Backup/Notes", "/Books"],
    labels: ["Notes — /Users/Sam", "Notes — /Volumes/Backup", "Books"],
  },
  {
    roots: ["/Notes", "/a/Notes", "/b/Notes/"],
    labels: ["Notes — /", "Notes — /a", "Notes — /b"],
  },
])("labels folders in $roots", ({ roots, labels }) => {
  const folders = roots.map((root) => ({
    root,
    name: root.split("/").filter(Boolean).at(-1)!,
  }));
  expect(folderLabels(folders)).toEqual(labels);
});
