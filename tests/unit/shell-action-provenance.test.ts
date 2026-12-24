import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";
import { defaultNavigationShortcuts } from "../../src/pkg/ipc/shortcuts";

import {
  shellCommands,
  type ShellPublisher,
} from "../../apps/desktop/shell/navigation";
import { navigationHost } from "../support/navigation-host";
import {
  ShellActionSchema,
  ShellActionSourceSchema,
} from "../../src/pkg/ipc/shell";

// S35-TA-16 (U1 seam). A shell action used to arrive as `{ action }` alone,
// so a recipient could not tell an owner's own command from a publish the
// product made on its own behalf — which is the distinction the task-menu
// investigation needed and could not get. Provenance now travels on the
// envelope: what published it, which publish this is, and which auth window
// (if any) produced it. Nothing about what `publishShellAction` DOES
// changed: same actions, same recipient, same ordering.

const routeSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/chat/route.ts",
);
const navigationSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/shell/navigation.ts",
);
const requestSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/shell/request.ts",
);
const outcomeSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/chat/outcome.ts",
);
const chatgptSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/chatgpt.ts",
);
// The publisher and the navigation commands live in the navigation module;
// the updates and settings requests live in the request module; the
// sign-in generation is stamped by the ChatGPT sign-in command module; the
// route's sign-in callbacks are in chat/route.ts and the composition lends them.
// Provenance is checked over all of them.
const signinSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/signin.ts",
);
async function publisherSources(): Promise<string> {
  return (
    everyStep() +
    (await readFile(routeSource, "utf8")) +
    (await readFile(navigationSource, "utf8")) +
    (await readFile(requestSource, "utf8")) +
    (await readFile(outcomeSource, "utf8")) +
    (await readFile(chatgptSource, "utf8")) +
    (await readFile(signinSource, "utf8"))
  );
}
// `handleShortcut` as written in the navigation module.
async function shortcutHandlerSource(): Promise<string> {
  const source = await readFile(navigationSource, "utf8");
  const begin = source.indexOf("  function handleShortcut(input: Input)");
  const end = source.indexOf("\n  }\n", begin);
  if (begin < 0 || end < 0)
    throw new Error("Shortcut handler source boundary missing");
  return source.slice(begin, end);
}

function envelope(overrides: Record<string, unknown> = {}) {
  return {
    action: "open-settings",
    eventId: "0199c0de-0000-4000-8000-0000000000aa",
    source: "settings-command",
    authWindowGeneration: null,
    ...overrides,
  };
}

describe("shell action provenance", () => {
  it("S35-TA-16 accepts a fully stamped envelope", () => {
    expect(ShellActionSchema.parse(envelope())).toEqual(envelope());
  });

  // Each field is required: a publisher that forgets one is refused rather
  // than delivering an action nobody can attribute.
  const missing: ReadonlyArray<Readonly<{ field: string }>> = [
    { field: "eventId" },
    { field: "source" },
    { field: "authWindowGeneration" },
  ];

  for (const row of missing) {
    it(`S35-TA-16 refuses an envelope with no ${row.field}`, () => {
      const value = envelope();
      delete (value as Record<string, unknown>)[row.field];
      expect(ShellActionSchema.safeParse(value).success).toBe(false);
    });
  }

  const rejected: ReadonlyArray<
    Readonly<{ name: string; overrides: Record<string, unknown> }>
  > = [
    { name: "an unknown source", overrides: { source: "app-menu" } },
    { name: "a source that is not a string", overrides: { source: 1 } },
    { name: "an eventId that is not a uuid", overrides: { eventId: "abc" } },
    {
      name: "a negative auth window generation",
      overrides: { authWindowGeneration: -1 },
    },
    {
      name: "a fractional auth window generation",
      overrides: { authWindowGeneration: 1.5 },
    },
    {
      name: "an extra field the contract does not carry",
      overrides: { origin: "keyboard" },
    },
  ];

  for (const row of rejected) {
    it(`S35-TA-16 refuses ${row.name}`, () => {
      expect(ShellActionSchema.safeParse(envelope(row.overrides)).success).toBe(
        false,
      );
    });
  }

  it("S35-TA-16 the source enum names publishers, and says which are owner actions", () => {
    expect(ShellActionSourceSchema.options).toEqual([
      "settings-command",
      "sidebar-command",
      "section-shortcut-command",
      "history-shortcut-command",
      "update-command",
      "quick-switcher-command",
      "overlay-dismissed",
      "sign-in-return-command",
      "verification-completed",
      "auth-window-closed",
    ]);
    // "app-menu" is deliberately NOT a source: requestSettings and
    // requestQuickSwitcher are each reached from both a menu item and a
    // keyboard shortcut, so the device would describe two paths to one
    // owner intent. The publisher is the stable fact.
    expect(ShellActionSourceSchema.safeParse("app-menu").success).toBe(false);
  });

  // main.ts exports nothing and no test loads it, so which source each
  // publisher stamps is checked at the source, the technique
  // ipc-registration-contract already uses for this file.
  it("S35-TA-16 every publisher stamps its true source", async () => {
    const source = await publisherSources();
    // The application menu publishes through one helper, which takes the stamp
    // from its callers.
    const calls = [
      ...source.matchAll(/\b(?:publishShellAction|inWindow)\(\s*([^;]*?)\)/gsu),
    ]
      .map((match) => match[1] ?? "")
      .filter((body) => !body.includes("action:") && body !== "action, source");
    expect(calls).toHaveLength(9);
    expect(
      calls.filter((body) => body.includes('"update-command"')),
    ).toHaveLength(1);
    expect(
      calls.filter((body) => body.includes('"quick-switcher-command"')),
    ).toHaveLength(1);
    expect(
      calls.filter((body) => body.includes('"settings-command"')),
    ).toHaveLength(1);
    expect(
      calls.filter((body) => body.includes('"overlay-dismissed"')),
    ).toHaveLength(1);
    expect(
      calls.filter((body) => body.includes('"auth-window-closed"')),
    ).toHaveLength(1);
    // Explicit returns navigate in the renderer; only actual auth outcomes
    // notify it asynchronously. Retired return sources stay parseable.
    expect(
      calls.filter((body) => body.includes('"sign-in-return-command"')),
    ).toHaveLength(0);
    expect(
      calls.filter((body) => body.includes('"verification-completed"')),
    ).toHaveLength(0);
    expect(calls).toContain('"toggle-sidebar", "sidebar-command"');
    // Every publish is stamped: no call site may omit provenance.
    for (const body of calls) {
      expect(body).toMatch(
        /"(settings-command|sidebar-command|section-shortcut-command|history-shortcut-command|update-command|quick-switcher-command|overlay-dismissed|sign-in-return-command|verification-completed|auth-window-closed)"/u,
      );
    }
  });

  it.each(["browser", "computer", "activity", "settings"])(
    "R35 accepts stamped navigation to %s",
    (section) => {
      const value = envelope({
        action: "navigate-section",
        source: "section-shortcut-command",
        section,
        taskId: "task-1",
        sequence: 1,
      });
      expect(ShellActionSchema.parse(value)).toEqual(value);
    },
  );
  it.each([
    { name: "missing section", field: "section", value: undefined },
    { name: "unknown section", field: "section", value: "unexpected" },
    { name: "missing task", field: "taskId", value: undefined },
    { name: "missing sequence", field: "sequence", value: undefined },
    { name: "zero sequence", field: "sequence", value: 0 },
    { name: "fractional sequence", field: "sequence", value: 1.5 },
    {
      name: "unsafe sequence",
      field: "sequence",
      value: Number.MAX_SAFE_INTEGER + 1,
    },
    { name: "background source", field: "source", value: "auth-window-closed" },
    { name: "auth generation", field: "authWindowGeneration", value: 1 },
    { name: "unknown field", field: "origin", value: "keyboard" },
  ])("R35 refuses navigation with $name", ({ field, value }) => {
    expect(
      ShellActionSchema.safeParse(
        envelope({
          action: "navigate-section",
          source: "section-shortcut-command",
          section: "settings",
          taskId: "",
          sequence: 1,
          [field]: value,
        }),
      ).success,
    ).toBe(false);
  });
  it("R35 navigation provenance cannot authorize a legacy action", () => {
    expect(
      ShellActionSchema.safeParse(
        envelope({ source: "section-shortcut-command" }),
      ).success,
    ).toBe(false);
    expect(
      ShellActionSchema.safeParse(
        envelope({ sequence: 1, section: "settings", taskId: "" }),
      ).success,
    ).toBe(false);
  });
  it("R35 native shortcuts publish navigation without changing presentation or retrying updates", async () => {
    const handler = await shortcutHandlerSource();
    expect(
      handler.match(/publishShellAction\(\s*"navigate-section"/gu),
    ).toHaveLength(2);
    expect(handler.match(/"section-shortcut-command"/gu)).toHaveLength(2);
    expect(
      handler.match(/sequence: \+\+sectionNavigationSequence/gu),
    ).toHaveLength(2);
    expect(
      handler.match(/if \(host\.installedUpdateAdmission\(\)\) return true;/gu),
    ).toHaveLength(2);
    expect(handler).not.toMatch(
      /(?:section|shellOverlay|sidebarMode)\s*=(?!=)|applyLayout\(\)|publishLayout\(\)/u,
    );
    expect(handler).toContain("input.isComposing || input.isAutoRepeat");
  });
  it("routes Cmd brackets once and leaves modified keys and modal input alone", () => {
    const calls: unknown[][] = [];
    const context = {
      shellOverlay: "none",
      quitInProgress: false,
      installedUpdateAdmission: false,
      setupOpen: true,
      navigationShortcuts: defaultNavigationShortcuts,
      liveTaskRoutes: new Map(),
      selectedTaskId: "",
      requestSettings: () => calls.push(["settings"]),
    };
    const unexpected = (name: string) => () => {
      throw Error(`UNEXPECTED_${name}`);
    };
    const handleShortcut = shellCommands(navigationHost(context), {
      publishShellAction: ((...args: unknown[]) => {
        calls.push(args);
      }) as ShellPublisher["publishShellAction"],
      applyLayout: unexpected("LAYOUT"),
      focusForLayout: () => {},
      focusForLayoutAfterRendererCommit: unexpected("DEFERRED_FOCUS"),
    }).handleShortcut;
    const handler = (input: object) =>
      handleShortcut(input as Parameters<typeof handleShortcut>[0]);
    const input = {
      type: "keyDown",
      meta: true,
      control: false,
      alt: false,
      shift: false,
      isComposing: false,
      isAutoRepeat: false,
      key: "[",
    };
    expect(handler(input)).toBe(true);
    expect(handler({ ...input, key: "]" })).toBe(true);
    expect(handler({ ...input, type: "keyUp" })).toBe(false);
    expect(handler({ ...input, shift: true })).toBe(false);
    context.shellOverlay = "task-menu";
    expect(handler(input)).toBe(false);
    expect(calls).toEqual([
      ["history-back", "history-shortcut-command"],
      ["history-forward", "history-shortcut-command"],
    ]);
    calls.length = 0;
    context.shellOverlay = "none";
    for (const key of ["1", "2", "3", "4"])
      expect(handler({ ...input, key })).toBe(true);
    expect(
      calls.map((call) => (call[3] as { section: string }).section),
    ).toEqual(["home", "browser", "activity", "setup"]);
    expect(handler({ ...input, key: "," })).toBe(true);
    expect(calls.at(-1)).toEqual(["settings"]);
  });
  it("S35-TA-16 a fresh eventId is minted per publish, not reused", async () => {
    const source = await publisherSources();
    expect(source).toContain("eventId: randomUUID()");
    // One mint inside the publisher means every send differs; a constant or
    // a hoisted id would make two publishes indistinguishable.
    expect(source.match(/eventId: randomUUID\(\)/gu)).toHaveLength(1);
  });

  it("S35-TA-16 the auth-window path carries the generation of the window that closed", async () => {
    const source = await publisherSources();
    // Stamped when the window opens...
    expect(source).toContain(
      "setChatGptSignInGeneration(chatGptSignInGeneration() + 1)",
    );
    expect(source).toContain(
      "setChatGptSignInOpenGeneration(chatGptSignInGeneration())",
    );
    // ...and read back, then cleared, when ITS close is recorded, so a
    // delayed close from an older window reports the older number rather
    // than whatever is current.
    // `take` reads and clears in one step (apps/desktop/host/state.test.ts).
    expect(source).toContain("const closing = ports.openGeneration.take();");
    expect(source).toContain("void ports.recordSignInOutcome(closing, status)");
    expect(composition("recover")).toContain(
      "openGeneration: cells.signIn.openGeneration,",
    );
    expect(composition("recover")).toContain(
      "recordSignInOutcome: done.recordChatGptSignInOutcome,",
    );
    // The other three publishers carry no generation.
    expect(source).toContain(
      'publishShellAction("close-overlay", "overlay-dismissed")',
    );
  });
});
