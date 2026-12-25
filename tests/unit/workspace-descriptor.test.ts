import { describe, expect, it } from "vitest";

import {
  ProductSettingsSchema,
  type ProductSettings,
  type WorkspaceRootIdentity,
} from "../../src/pkg/product-settings/contract";
import { workspaceDeniedPaths } from "../../src/apps/desktop/workspace-descriptor";

// S35-TA-4. Which paths of a workspace are denied. The adapters underneath have
// thorough tests, but each of them builds its own descriptor, so none of them
// would notice a composition that denied the wrong paths. This file drives the
// production function, with the states enumerated rather than sampled.

const WORKSPACE_ID = "00000000-0000-4000-8000-000000000001";
const COMPUTER_ID = "00000000-0000-4000-8000-000000000010";
const ROOT = "/workspace/primary";
const IDENTITY: WorkspaceRootIdentity = { device: "16777232", inode: "4242" };

function readiness() {
  return {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown" as const,
    verified: null,
    needsAction: "Complete this step.",
    unavailable: null,
    outcomeUnknown: false,
  };
}

type WorkspaceOverrides = Readonly<{
  workspaceId?: string;
  root?: string;
  excludedPaths?: readonly string[];
  rootIdentity?: WorkspaceRootIdentity | undefined;
  gitMetadata?: Readonly<{ gitDirectory: string; commonDirectory: string }>;
}>;

/** A real, schema-validated workspace: no hand-built shape bypasses the contract. */
function workspaceOf(overrides: WorkspaceOverrides = {}) {
  const identity =
    "rootIdentity" in overrides ? overrides.rootIdentity : IDENTITY;
  return {
    workspaceId: overrides.workspaceId ?? WORKSPACE_ID,
    root: overrides.root ?? ROOT,
    label: "Primary",
    access: "read" as const,
    // The contract's array is mutable; copy so a readonly case table fits it.
    excludedPaths: [...(overrides.excludedPaths ?? [])],
    ...(identity ? { rootIdentity: identity } : {}),
    ...(overrides.gitMetadata ? { gitMetadata: overrides.gitMetadata } : {}),
  };
}

/** Settings parsed by the real schema. */
function settingsOf(
  options: Readonly<{
    workspaces?: readonly ReturnType<typeof workspaceOf>[];
  }> = {},
): ProductSettings {
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: COMPUTER_ID,
      generation: 7,
      name: "This Mac",
      workspaces: options.workspaces ?? [workspaceOf()],
    },
    nativeHosts: { generation: 1, codex: null },
    setup: {
      journey: { currentStep: "verify", dismissed: false },
      chatgpt: readiness(),
      computer: readiness(),
      connect: readiness(),
      hosts: readiness(),
      verify: readiness(),
    },
  });
}

describe("workspace denied paths", () => {
  // The whole shape space of `excludedPaths` against a root. The rule is one
  // sentence: an exclusion is carried as the part of it below `<root>/`, and
  // anything that is not below `<root>/` is not carried at all.
  const cases: ReadonlyArray<
    Readonly<{
      name: string;
      root: string;
      excluded: readonly string[];
      denied: readonly string[];
    }>
  > = [
    { name: "no exclusions", root: ROOT, excluded: [], denied: [] },
    {
      name: "a direct child",
      root: ROOT,
      excluded: [`${ROOT}/secrets`],
      denied: ["secrets"],
    },
    {
      name: "a nested path keeps its whole relative prefix",
      root: ROOT,
      excluded: [`${ROOT}/a/b/c`],
      denied: ["a/b/c"],
    },
    {
      name: "several exclusions keep their order",
      root: ROOT,
      excluded: [`${ROOT}/b`, `${ROOT}/a`],
      denied: ["b", "a"],
    },
    {
      name: "a sibling that merely shares the root's prefix is not carried",
      // `/workspace/primary-notes` starts with `/workspace/primary` but is a
      // different folder; only the `<root>/` form may match.
      root: ROOT,
      excluded: ["/workspace/primary-notes"],
      denied: [],
    },
    {
      name: "a path outside the root is not carried",
      root: ROOT,
      excluded: ["/etc/hosts"],
      denied: [],
    },
    {
      name: "the filesystem root carries its children without a doubled slash",
      root: "/",
      excluded: ["/etc"],
      denied: ["etc"],
    },
  ];

  for (const testCase of cases) {
    it(`S35-TA-4 ${testCase.name}`, () => {
      expect(
        workspaceDeniedPaths(
          workspaceOf({
            root: testCase.root,
            excludedPaths: testCase.excluded,
          }),
        ),
      ).toEqual(testCase.denied);
    });
  }

  // The gap this file used to record, now closed at its source. An exclusion
  // equal to the approved root matches no `<root>/` prefix, so a descriptor
  // built from it denied nothing — a workspace saying "exclude everything"
  // reading as "exclude nothing". The schema no longer accepts it, so the
  // state cannot reach the consumer at all: settings carrying one are refused
  // as invalid, exactly like any other invalid state, rather than loaded and
  // silently read as permissive.
  it("S35-TA-4 settings that exclude the approved root itself are invalid", () => {
    expect(() =>
      settingsOf({ workspaces: [workspaceOf({ excludedPaths: [ROOT] })] }),
    ).toThrow(/exclusion escapes root/u);
    // And the ordinary shapes it must not catch: a path below the root, and
    // the filesystem root excluding one of its children.
    expect(() =>
      settingsOf({
        workspaces: [workspaceOf({ excludedPaths: [`${ROOT}/a`] })],
      }),
    ).not.toThrow();
    expect(() =>
      settingsOf({
        workspaces: [workspaceOf({ root: "/", excludedPaths: ["/etc"] })],
      }),
    ).not.toThrow();
  });

  // S35-TA-10 (R4 P1). The refusal above was incomplete, and the filesystem
  // root is where it leaked. For any other root the prefix carries a trailing
  // slash, so `<root>` never starts with `<root>/` and the exclusion is
  // refused. For `root: "/"` the prefix IS "/", so `"/".startsWith("/")` is
  // true and the exclusion was accepted — the one case where excluding the
  // approved root validated.
  //
  // What that would have meant downstream, stated so the refusal's purpose is
  // legible: `workspaceDeniedPaths` slices the prefix off, so `"/"` became the
  // empty string and the descriptor carried `deniedPaths: [""]` — an exclusion
  // naming nothing, for a workspace whose settings said to exclude everything.
  // The schema now refuses it, so that value cannot reach the consumer.
  it("S35-TA-10 settings that exclude the filesystem root itself are invalid", () => {
    expect(() =>
      settingsOf({
        workspaces: [workspaceOf({ root: "/", excludedPaths: ["/"] })],
      }),
    ).toThrow(/exclusion escapes root/u);
  });

  it("S35-TA-10 settings whose exclusion escapes the root entirely are invalid", () => {
    // The other half of the same guard. Found by mutation, not by review:
    // removing the prefix test and keeping only the root-equality test left
    // every row above green, because nothing here had ever asked the SCHEMA
    // about a path that simply is not under the root.
    expect(() =>
      settingsOf({
        workspaces: [workspaceOf({ excludedPaths: ["/etc/hosts"] })],
      }),
    ).toThrow(/exclusion escapes root/u);
    // And the sibling that merely shares the root's textual prefix.
    expect(() =>
      settingsOf({
        workspaces: [workspaceOf({ excludedPaths: ["/workspace/primary-x"] })],
      }),
    ).toThrow(/exclusion escapes root/u);
  });

  it("S35-TA-10 the filesystem root is still a supported root that can exclude its children", () => {
    // The control for the row above: this must keep working, or the fix has
    // made `/` unusable rather than made one exclusion invalid.
    expect(() =>
      settingsOf({
        workspaces: [
          workspaceOf({ root: "/", excludedPaths: ["/etc", "/private/var"] }),
        ],
      }),
    ).not.toThrow();
    expect(
      workspaceDeniedPaths(
        workspaceOf({ root: "/", excludedPaths: ["/etc", "/private/var"] }),
      ),
    ).toEqual(["etc", "private/var"]);
  });
});
