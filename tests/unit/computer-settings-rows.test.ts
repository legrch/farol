// Golden rows for the Go settings rules (modules/computer/domain/settings).
// This file drives the current TypeScript settings service over a case table and
// records each answer as a refusal, "unchanged" or the changed fields, in
// tests/fixtures/computer-settings-cases.json, which the Go test replays. Never
// edit the fixture by hand: a run with FAROL_WRITE_FIXTURES=1 records it.
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import { afterAll, describe, expect, it } from "vitest";
import {
  ProductConfigurationService,
  ProductSettingsStore,
  workspaceCheckEvidence,
} from "../../apps/desktop/configuration/product";
import type { WorkspaceRefusal } from "../../apps/desktop/configuration/folders";
import { WORKSPACE_DRIFT_NEEDS_ACTION } from "../../apps/desktop/configuration/input";
import { HOME_CREDENTIAL_STORES } from "../../src/modules/computer/infra/native/secrets";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import {
  SetupReadinessSchema,
  SetupVerificationSchema,
} from "../../src/pkg/product-settings/setup";
import { ApprovedProductWorkspaceSchema } from "../../src/pkg/product-settings/workspace";
import { guidedSettingsFixture } from "../fixtures/guided-onboarding";
import { expectGoldenTable } from "../support/golden";

type Saved = ProductSettings["computer"]["workspaces"][number];
type Json = Record<string, unknown>;
type Change = (settings: ProductSettings) => void;
type Command = Readonly<{ kind: string } & Json>;

const id = (n: number) => `00000000-0000-4000-8000-0000000000${n}`;
const work = id(10);
const other = id(20);
const added = id(30);
const absent = id(99);
const home = "/Users/owner";
const at = "2026-12-01T10:00:00.000Z";
const build = "a".repeat(64);
const runtimeGeneration = "b".repeat(64);
const identity = { device: "1", inode: "2" };
const metadata = (root: string) => ({
  gitDirectory: `${root}/.git`,
  commonDirectory: `${root}/.git`,
});
const linked = {
  gitDirectory: "/synthetic/main/.git/worktrees/work",
  commonDirectory: "/synthetic/main/.git",
};

// Two verified folders under verification commands, and no connector record, so
// only the Computer rules decide what changes.
function base(): ProductSettings {
  const settings = guidedSettingsFixture();
  settings.revision = 5;
  settings.computer.generation = 3;
  settings.computer.commands = "verification";
  const check = {
    checkId: id(40),
    buildId: build,
    computerGeneration: 3,
    verifiedAt: "2026-01-01T00:00:00.000Z",
    rootIdentity: identity,
  };
  settings.computer.workspaces = [
    {
      workspaceId: work,
      root: "/synthetic/work",
      label: "Work",
      access: "read",
      excludedPaths: ["/synthetic/work/private"],
      rootIdentity: identity,
      gitHistoryApproved: false,
      accessCheck: check,
    },
    {
      workspaceId: other,
      root: "/synthetic/other",
      label: "Other",
      access: "write",
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "3" },
    },
  ];
  settings.setup.computer.verified = {
    ...settings.setup.computer.verified!,
    workspaceId: work,
    configRevision: 3,
  };
  settings.connectors.secureMcp.runtime = null;
  settings.connectors.secureMcp.attachment = null;
  return settings;
}

const first = (s: ProductSettings) => s.computer.workspaces[0]!;
const second = (s: ProductSettings) => s.computer.workspaces[1]!;
// A Computer whose check of the first folder makes Shell available.
const shell: Change = (s) => {
  s.computer.commands = "workspace";
  s.computer.filePolicy = "approved-roots-v1";
};
const empty: Change = (s) => {
  s.computer.workspaces = [];
  s.setup.computer.verified = null;
};
const unknownEffect: Change = (s) => {
  s.setup.computer.outcomeUnknown = true;
  s.setup.computer.unavailable = "Computer is unavailable.";
};
const runtime =
  (state: "ready" | "unreachable" | "outcome_unknown"): Change =>
  (s) => {
    s.connectors.secureMcp.runtime = {
      state,
      connectorGeneration: 1,
      runtimeGeneration,
      computerGeneration: 3,
      buildId: build,
      observedAt: at,
    };
  };
const all =
  (...changes: Change[]): Change =>
  (s) =>
    changes.forEach((change) => change(s));

type Case = readonly [name: string, command: Command, change?: Change];

const add = (root: string, extra: Json = {}): Command => ({
  kind: "add",
  root,
  label: "Added",
  access: "read",
  id: added,
  home,
  ...extra,
});
const exclude = (excludedPaths: string[], workspaceId = work): Command => ({
  kind: "exclude",
  workspaceId,
  excludedPaths,
});
const history = (approved: boolean, workspaceId = work): Command => ({
  kind: "history",
  workspaceId,
  approved,
});
const check = (extra: Json = {}): Command => ({
  kind: "check",
  workspaceId: work,
  expectedGeneration: 3,
  buildId: build,
  rootIdentity: identity,
  success: true,
  ...extra,
});
const bind = (extra: Json = {}): Command => ({
  kind: "bind",
  workspaceId: work,
  expectedRevision: 5,
  expectedRoot: "/synthetic/work",
  rootIdentity: { device: "7", inode: "8" },
  ...extra,
});
const verify = (extra: Json = {}): Command => ({
  kind: "verify",
  workspaceId: work,
  profile: "computer.local.read/1",
  runtimeGeneration,
  buildId: build,
  protocol: "readonly-workspace/1",
  rootIdentity: identity,
  ...extra,
});
// `observe` changes the settings the drift was observed in, so a row can carry
// an observation that no longer matches.
type Drift = Readonly<{ kind: "drift"; ids: string[]; observe: Change }>;
const drift = (ids: string[], observe: Change = () => {}): Drift => ({
  kind: "drift",
  ids,
  observe,
});
const isDrift = (input: Command | Drift): input is Drift =>
  input.kind === "drift";

const unbound: Change = (s) => {
  delete first(s).rootIdentity;
  delete first(s).accessCheck;
  s.setup.computer.verified = null;
};
const history_ = (value: boolean | undefined): Change =>
  value === undefined
    ? (s) => void delete first(s).gitHistoryApproved
    : (s) => void (first(s).gitHistoryApproved = value);
const linkedSaved: Change = (s) => void (first(s).gitMetadata = linked);
const primary = metadata("/synthetic/work");

// Where Go answers otherwise than the desktop on purpose. The row keeps the
// desktop's answer, and settings_test.go of the Go rules holds Go's.
type Difference =
  // A new owner choice or verification drops an unknown file effect on the
  // desktop. Go keeps it until the original operation's outcome is confirmed.
  | "change-keeps-unknown-effect"
  // So the desktop's verification also makes Shell available again and moves
  // the generation, and Go's does neither.
  | "unknown-effect-withholds-shell";

const cases: ReadonlyArray<
  readonly [
    name: string,
    input: Command | Drift,
    change?: Change,
    difference?: Difference,
  ]
> = [
  ["add a first read folder", add("/synthetic/new"), empty],
  [
    "add a write folder with its identity",
    add("/synthetic/new", { access: "write", rootIdentity: identity }),
  ],
  [
    "add keeps the unavailable reason",
    add("/synthetic/new"),
    unknownEffect,
    "change-keeps-unknown-effect",
  ],
  ["add an approved root again", add("/synthetic/work")],
  ["add with an unknown access", add("/synthetic/new", { access: "admin" })],
  [
    "an unknown access is refused before protection",
    add(`${home}/.ssh`, { access: "admin" }),
  ],
  ...HOME_CREDENTIAL_STORES.map((store): Case => [
    `add the store ${store}`,
    add(`${home}/${store}`),
  ]),
  ["add inside a store", add(`${home}/.aws/sso/cache`)],
  ["add a store in another case", add("/users/OWNER/.SSH")],
  ["add a store spelled with a long s", add(`${home}/.\u017fsh`)],
  ["add a store spelled with a sharp s", add(`${home}/.\u00dfh`)],
  ["add a store spelled with a Kelvin sign", add(`${home}/.\u212aube/config`)],
  [
    "add a store spelled with a ligature",
    add(`${home}/.docker/con\ufb01g.json`),
  ],
  ["add the home folder that encloses stores", add(home)],
  ["add a neighbor of a store", add(`${home}/.sshx`)],
  ["add a store name outside home", add("/synthetic/.ssh")],
  ["add a relative root", add("synthetic/new")],
  ["add a root with a parent step", add("/synthetic/work/../new")],
  ["add a root with a trailing slash", add("/synthetic/new/")],
  ["add an approved root with a trailing slash", add("/synthetic/work/")],
  [
    "a store with a trailing slash is refused as protected",
    add(`${home}/.ssh/`),
  ],
  ["remove one of two folders", { kind: "remove", workspaceId: work }],
  [
    "remove the last folder",
    { kind: "remove", workspaceId: work },
    all((s) => void s.computer.workspaces.pop(), unknownEffect),
    "change-keeps-unknown-effect",
  ],
  ["remove an unknown folder", { kind: "remove", workspaceId: absent }],
  [
    "new restrictions",
    exclude(["/synthetic/work/a", "/synthetic/work/b"]),
    all(history_(true), unknownEffect),
    "change-keeps-unknown-effect",
  ],
  ["the same restrictions", exclude(["/synthetic/work/private"])],
  [
    "reordered restrictions",
    exclude(["/synthetic/work/b", "/synthetic/work/a"]),
    (s) =>
      void (first(s).excludedPaths = [
        "/synthetic/work/a",
        "/synthetic/work/b",
      ]),
  ],
  ["no restrictions", exclude([])],
  [
    "thirty two restrictions",
    exclude(Array.from({ length: 32 }, (_, i) => `/synthetic/work/${i}`)),
  ],
  [
    "thirty three restrictions",
    exclude(Array.from({ length: 33 }, (_, i) => `/synthetic/work/${i}`)),
  ],
  [
    "too many restrictions for no folder",
    exclude(Array(33).fill("/x"), absent),
  ],
  ["restrictions of an unknown folder", exclude([], absent)],
  ["a restriction of the root itself", exclude(["/synthetic/work"])],
  ["a restriction outside the root", exclude(["/synthetic/other/a"])],
  ["a restriction beside the root", exclude(["/synthetic/workspace"])],
  [
    "a repeated restriction",
    exclude(["/synthetic/work/a", "/synthetic/work/a"]),
  ],
  ["a restriction with a parent step", exclude(["/synthetic/work/../other"])],
  ["a restriction with a trailing slash", exclude(["/synthetic/work/a/"])],
  [
    "a restriction under the volume root",
    exclude(["/a"]),
    (s) => {
      first(s).root = "/";
      first(s).excludedPaths = [];
    },
  ],
  [
    "the volume root as its own restriction",
    exclude(["/"]),
    (s) => {
      first(s).root = "/";
      first(s).excludedPaths = [];
    },
  ],
  [
    "write access",
    { kind: "access", workspaceId: work, access: "write" },
    all(history_(true), unknownEffect),
    "change-keeps-unknown-effect",
  ],
  ["read access", { kind: "access", workspaceId: other, access: "read" }],
  ["the same access", { kind: "access", workspaceId: work, access: "read" }],
  [
    "access of an unknown folder",
    { kind: "access", workspaceId: absent, access: "read" },
  ],
  [
    "an unknown access value",
    { kind: "access", workspaceId: work, access: "admin" },
  ],
  ["grant Git history", history(true), shell],
  [
    "grant Git history over an unstated choice",
    history(true),
    all(shell, history_(undefined)),
  ],
  ["grant Git history again", history(true), all(shell, history_(true))],
  ["grant Git history without workspace commands", history(true)],
  [
    "grant Git history to an unbound folder",
    history(true),
    all(shell, unbound),
  ],
  ["grant Git history to an unverified folder", history(true, other), shell],
  [
    "grant Git history after an older verification",
    history(true),
    all(shell, (s) => void (s.setup.computer.verified!.configRevision = 2)),
  ],
  [
    "grant Git history with nothing verified",
    history(true),
    all(shell, (s) => void (s.setup.computer.verified = null)),
  ],
  [
    "an ungrantable folder refuses even a held grant",
    history(true),
    history_(true),
  ],
  ["grant Git history of an unknown folder", history(true, absent), shell],
  ["withdraw Git history", history(false), history_(true)],
  ["withdraw a history never granted", history(false)],
  ["withdraw an unstated history", history(false), history_(undefined)],
  [
    "a history grant over an unknown file effect",
    history(true),
    all(shell, unknownEffect),
    "change-keeps-unknown-effect",
  ],
  [
    "a history withdrawal over an unknown file effect",
    history(false),
    all(history_(true), unknownEffect, (s) => {
      s.setup.computer.verified = null;
    }),
    "change-keeps-unknown-effect",
  ],
  [
    "a held history grant keeps an unknown file effect",
    history(true),
    all(shell, history_(true), unknownEffect),
  ],
  [
    "a withheld history keeps an unknown file effect",
    history(false),
    unknownEffect,
  ],
  [
    "rename with folders",
    { kind: "rename", name: "Studio Mac" },
    unknownEffect,
    "change-keeps-unknown-effect",
  ],
  ["rename without folders", { kind: "rename", name: "Studio Mac" }, empty],
  ["rename to the same name", { kind: "rename", name: "Fixture computer" }],
  [
    "workspace commands",
    { kind: "commands", commands: "workspace" },
    all(history_(true), unknownEffect),
    "change-keeps-unknown-effect",
  ],
  ["no commands", { kind: "commands", commands: "none" }],
  [
    "verification commands without folders",
    { kind: "commands", commands: "verification" },
    all(empty, (s) => void (s.computer.commands = "none")),
  ],
  ["the same commands", { kind: "commands", commands: "verification" }],
  ["unknown commands", { kind: "commands", commands: "all" }],
  [
    "root scoped file policy",
    { kind: "policy", filePolicy: "approved-roots-v1" },
    unknownEffect,
    "change-keeps-unknown-effect",
  ],
  [
    "root scoped file policy without folders",
    { kind: "policy", filePolicy: "approved-roots-v1" },
    empty,
  ],
  ["legacy file policy over an absent one", { kind: "policy", filePolicy: "" }],
  [
    "legacy file policy over root scoped",
    { kind: "policy", filePolicy: "" },
    shell,
  ],
  [
    "the same file policy",
    { kind: "policy", filePolicy: "approved-roots-v1" },
    shell,
  ],
  ["unknown file policy", { kind: "policy", filePolicy: "open" }],
  ["a successful check", check({ checkId: id(41) })],
  ["a check without an identifier", check()],
  ["a check that sees others may write", check({ writableByOthers: true })],
  [
    "a clean check after others could write",
    check(),
    (s) => void (first(s).accessCheck!.writableByOthers = true),
  ],
  ["a failed check", check({ success: false })],
  [
    "a failed check of a folder never checked",
    check({ success: false, workspaceId: other }),
  ],
  [
    "a check measuring another pair",
    check({ rootIdentity: { device: "9", inode: "9" } }),
  ],
  ["a check keeps an unknown file effect", check(), all(shell, unknownEffect)],
  [
    "a check that renews Shell advances the generation",
    check(),
    all(shell, (s) => {
      first(s).accessCheck!.buildId = "f".repeat(64);
      second(s).accessCheck = structuredClone(first(s).accessCheck!);
      second(s).accessCheck!.rootIdentity = { device: "1", inode: "3" };
    }),
  ],
  [
    "a failed check that removes Shell advances the generation",
    check({ success: false }),
    all(shell, (s) => {
      second(s).accessCheck = {
        ...structuredClone(first(s).accessCheck!),
        computerGeneration: 2,
      };
      s.setup.computer.verified!.configRevision = 3;
    }),
  ],
  [
    "an advance leaves older evidence behind",
    bind({ workspaceId: other, expectedRoot: "/synthetic/other" }),
    (s) => {
      delete second(s).rootIdentity;
      first(s).accessCheck!.computerGeneration = 2;
      s.setup.computer.verified!.configRevision = 2;
    },
  ],
  ["a check of an unknown folder", check({ workspaceId: absent })],
  ["a check of another generation", check({ expectedGeneration: 2 })],
  ["a check of an unbound folder", check(), unbound],
  ["bind an unbound folder", bind(), unbound],
  ["bind at another revision", bind({ expectedRevision: 4 }), unbound],
  ["bind another root", bind({ expectedRoot: "/synthetic/else" }), unbound],
  ["bind a bound folder", bind()],
  ["bind an unknown folder", bind({ workspaceId: absent })],
  [
    "verify a bound folder",
    verify(),
    unknownEffect,
    "change-keeps-unknown-effect",
  ],
  [
    "verify keeps the saved pair",
    verify({ rootIdentity: { device: "9", inode: "9" }, checkId: id(41) }),
  ],
  [
    "verify binds an unbound folder",
    verify({ rootIdentity: { device: "7", inode: "8" } }),
    unbound,
  ],
  [
    "verify for the expected generation and root",
    verify({ expectedGeneration: 3, expectedRoot: "/synthetic/work" }),
  ],
  ["verify for another generation", verify({ expectedGeneration: 2 })],
  ["verify for another root", verify({ expectedRoot: "/synthetic/else" })],
  ["verify an unknown folder", verify({ workspaceId: absent })],
  [
    "verify a folder others may write",
    verify({ writableByOthers: true, workspaceId: other }),
  ],
  [
    "verify without measuring metadata",
    verify(),
    all(linkedSaved, history_(true)),
  ],
  [
    "verify the same linked metadata",
    verify({ gitMetadata: linked }),
    all(linkedSaved, history_(true)),
  ],
  [
    "verify changed linked metadata",
    verify({ gitMetadata: { ...linked, gitDirectory: "/synthetic/x" } }),
    all(linkedSaved, history_(true)),
  ],
  [
    "verify a changed common directory",
    verify({ gitMetadata: { ...linked, commonDirectory: "/synthetic/x" } }),
    all(linkedSaved, history_(true)),
  ],
  [
    "verify metadata now inside the root",
    verify({ gitMetadata: null }),
    all(linkedSaved, history_(true)),
  ],
  [
    "verify no metadata where none was",
    verify({ gitMetadata: null }),
    history_(true),
  ],
  [
    "a first primary measurement keeps the history grant",
    verify({ gitMetadata: primary }),
    history_(true),
  ],
  [
    "a first primary measurement without a grant",
    verify({ gitMetadata: primary }),
  ],
  [
    "a first measurement over an unstated choice",
    verify({ gitMetadata: primary }),
    history_(undefined),
  ],
  [
    "a first linked measurement withdraws the grant",
    verify({ gitMetadata: linked }),
    history_(true),
  ],
  [
    "a primary layout over a linked one withdraws the grant",
    verify({ gitMetadata: primary }),
    all(linkedSaved, history_(true)),
  ],
  [
    "a half primary measurement withdraws the grant",
    verify({
      gitMetadata: { ...primary, commonDirectory: "/synthetic/x" },
    }),
    history_(true),
  ],
  [
    "a primary checkout at the volume root",
    verify({
      gitMetadata: { gitDirectory: "/.git", commonDirectory: "/.git" },
    }),
    all(history_(true), (s) => {
      first(s).root = "/";
      first(s).excludedPaths = [];
    }),
  ],
  [
    "verify that makes Shell available",
    verify(),
    all(shell, (s) => {
      s.setup.computer.verified = null;
    }),
  ],
  ["verify again with Shell already available", verify(), shell],
  [
    "verify with Shell configured over an unknown file effect",
    verify(),
    all(shell, unknownEffect, (s) => {
      s.setup.computer.verified = null;
    }),
    "unknown-effect-withholds-shell",
  ],
  ["an uncertain file effect", { kind: "uncertain", workspaceId: work }, shell],
  [
    "an uncertain effect in an unknown folder",
    { kind: "uncertain", workspaceId: absent },
  ],
  ["drift of the verified folder", drift([work]), runtime("ready")],
  ["drift of another folder", drift([other]), runtime("unreachable")],
  ["drift of both folders", drift([work, other])],
  ["drift that removes Shell", drift([work]), shell],
  [
    "drift with an unknown connector runtime",
    drift([work]),
    runtime("outcome_unknown"),
  ],
  [
    "drift with an unknown connection outcome",
    drift([work]),
    all(runtime("ready"), (s) => void (s.setup.connect.outcomeUnknown = true)),
  ],
  [
    "drift with a pending app check",
    drift([work]),
    all(runtime("ready"), (s) => {
      s.setup.connect.outcomeUnknown = true;
      s.connectors.secureMcp.appVerificationPending = true;
    }),
  ],
  [
    "drift with an unknown outcome and no runtime",
    drift([work]),
    (s) => void (s.setup.connect.outcomeUnknown = true),
  ],
  [
    "drift already withdrawn",
    drift([other]),
    (s) => {
      s.setup.computer.reachable = "unknown";
      s.setup.computer.needsAction = WORKSPACE_DRIFT_NEEDS_ACTION;
    },
  ],
  [
    "drift withdrawn but the runtime remains",
    drift([other]),
    all(runtime("ready"), (s) => {
      s.setup.computer.reachable = "unknown";
      s.setup.computer.needsAction = WORKSPACE_DRIFT_NEEDS_ACTION;
    }),
  ],
  [
    "drift withdrawn but the folder is checked",
    drift([work]),
    (s) => {
      s.setup.computer.verified = null;
      s.setup.computer.reachable = "unknown";
      s.setup.computer.needsAction = WORKSPACE_DRIFT_NEEDS_ACTION;
    },
  ],
  ["drift of nothing", drift([])],
  ["drift of an unknown folder", drift([absent])],
  [
    "drift observed at another root",
    drift([work], (s) => void (first(s).root = "/synthetic/else")),
  ],
  [
    "drift observed on another device",
    drift([work], (s) => void (first(s).rootIdentity!.device = "9")),
  ],
  [
    "drift observed on another inode",
    drift([work], (s) => void (first(s).rootIdentity!.inode = "9")),
  ],
  [
    "drift of a folder that lost its identity",
    drift([work], () => {}),
    unbound,
  ],
  [
    "drift observed before a newer check",
    drift([work], (s) => void (first(s).accessCheck!.checkId = id(42))),
  ],
  [
    "drift observed before another verification",
    drift([other], (s) => void (s.setup.computer.verified = null)),
  ],
  [
    "one stale observation refuses the whole drift",
    drift([work, other], (s) => void (second(s).root = "/synthetic/else")),
  ],
  ["load bound settings", { kind: "load" }],
  ["load keeps an unknown file effect", { kind: "load" }, unknownEffect],
  [
    "load a verification of an unbound folder",
    { kind: "load" },
    (s) => {
      delete first(s).rootIdentity;
      delete first(s).accessCheck;
    },
  ],
  [
    "load a verification of a removed folder",
    { kind: "load" },
    (s) => void s.computer.workspaces.shift(),
  ],
  [
    "load a verification that names no folder",
    { kind: "load" },
    (s) => void (s.setup.computer.verified!.workspaceId = null),
  ],
];

const roots: string[] = [];
afterAll(async () => {
  await Promise.all(
    roots.map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

function folder(workspace: Saved): Json {
  const { continuity: _continuity, ...rest } = workspace;
  return { ...rest, accessCheck: workspace.accessCheck ?? null };
}

// The saved values the Go rules read.
function state(s: ProductSettings) {
  const step = s.setup.computer;
  return {
    revision: s.revision,
    computer: {
      computerId: s.computer.computerId,
      generation: s.computer.generation,
      name: s.computer.name,
      commands: s.computer.commands,
      filePolicy: s.computer.filePolicy,
      workspaces: s.computer.workspaces.map(folder),
    },
    step: {
      configured: step.configured,
      reachable: step.reachable,
      verified: step.verified,
      needsAction: step.needsAction,
      unavailable: step.unavailable,
      outcomeUnknown: step.outcomeUnknown,
    },
  };
}

function changed(before: Json, after: Json, skip: string[] = []): Json {
  const patch: Json = {};
  for (const key of new Set([...Object.keys(before), ...Object.keys(after)]))
    if (!skip.includes(key) && !isDeepStrictEqual(before[key], after[key]))
      patch[key] = after[key] ?? null;
  return patch;
}

function patch(before: ProductSettings, after: ProductSettings): Json {
  const a = state(before),
    b = state(after);
  const was = new Map(a.computer.workspaces.map((w) => [w.workspaceId, w]));
  const is = new Set(b.computer.workspaces.map((w) => w.workspaceId));
  const out: Json = {
    ...changed(a, b, ["computer", "step"]),
    ...changed(a.computer, b.computer, ["workspaces"]),
  };
  const folders: Json[] = [];
  for (const workspace of b.computer.workspaces) {
    const previous = was.get(workspace.workspaceId);
    if (!previous) out.added = workspace;
    else {
      const fields = changed(previous as Json, workspace as Json);
      if (Object.keys(fields).length)
        folders.push({ workspaceId: workspace.workspaceId, ...fields });
    }
  }
  const removed = a.computer.workspaces.find((w) => !is.has(w.workspaceId));
  if (removed) out.removed = removed.workspaceId;
  if (folders.length) out.folders = folders;
  const step = changed(a.step, b.step);
  if (Object.keys(step).length) out.step = step;

  // Nothing outside the sections these rules own may move. The only connector
  // field a settings rule touches is the runtime that drift withdraws.
  const rest = (s: ProductSettings) => ({
    ...s,
    revision: 0,
    computer: null,
    setup: { ...s.setup, computer: null },
    connectors: {
      secureMcp: { ...s.connectors.secureMcp, runtime: null },
    },
  });
  expect(rest(after)).toEqual(rest(before));
  if (before.connectors.secureMcp.runtime !== null) {
    if (after.connectors.secureMcp.runtime === null) out.dropRuntime = true;
    else
      expect(after.connectors.secureMcp.runtime).toEqual(
        before.connectors.secureMcp.runtime,
      );
  }
  return out;
}

async function row([name, input, change = () => {}]: (typeof cases)[number]) {
  const draft = base();
  change(draft);
  const seed = ProductSettingsSchema.parse(draft);
  const directory = await fs.mkdtemp(
    path.join(os.tmpdir(), "farol-settings-rows-"),
  );
  roots.push(directory);
  const store = new ProductSettingsStore({ root: directory });
  await store.save(seed);
  // Every reading is later than the one before it, so a time recorded from the
  // wrong reading shows.
  const readings: string[] = [];
  const service = new ProductConfigurationService(store, {
    now: () => {
      const next = new Date(Date.parse(at) + readings.length).toISOString();
      readings.push(next);
      return next;
    },
    id: () => added,
    homeDirectory: home,
  });
  await service.initialize();
  const current = () => {
    const snapshot = service.snapshot();
    if (snapshot.status !== "ready") throw new Error(`${name}: not ready`);
    return snapshot.settings;
  };
  if (input.kind === "load") {
    const outcome = patch(seed, current());
    return {
      name,
      state: state(seed),
      command: input,
      ...(Object.keys(outcome).length
        ? { patch: outcome }
        : { unchanged: true }),
    };
  }
  const before = current();
  expect(before, name).toEqual(seed);

  let command: Command;
  let result;
  const mark = readings.length;
  if (isDrift(input)) {
    const observed = structuredClone(seed);
    input.observe(observed);
    const drifted = input.ids.map((workspaceId) => {
      const workspace = observed.computer.workspaces.find(
        (item) => item.workspaceId === workspaceId,
      );
      return {
        workspaceId,
        root: workspace?.root ?? "/synthetic/gone",
        // A folder with no saved identity cannot have been observed with one;
        // the caller still names the pair it measured.
        rootIdentity: workspace?.rootIdentity ?? identity,
        observed: workspaceCheckEvidence(observed, workspaceId),
      };
    });
    command = {
      kind: "drift",
      drifted: drifted.map(({ observed: evidence, ...item }) => ({
        ...item,
        evidence: JSON.parse(evidence) as unknown,
      })),
      connector: {
        runtime: seed.connectors.secureMcp.runtime?.state ?? "",
        connectUnknown: seed.setup.connect.outcomeUnknown,
        appPending: seed.connectors.secureMcp.appVerificationPending === true,
      },
    };
    result = await service.withdrawDriftedWorkspaceChecks(drifted);
  } else {
    command = input;
    result = await run(service, input);
  }

  // The times a rule records are the ones the service read, in order.
  const read = readings.slice(mark);
  if (command.kind === "check" && read.length > 0) {
    expect(read, name).toHaveLength(1);
    command = { ...command, at: read[0] };
  }
  if (command.kind === "verify" && read.length > 0) {
    expect(read, name).toHaveLength(2);
    command = { ...command, checkedAt: read[0], verifiedAt: read[1] };
  }

  const after = current();
  if (!result.ok) {
    expect(after, name).toEqual(before);
    expect(
      ProductConfigurationResultSchema.options[1].shape.error.options,
    ).toContain(result.error);
    return { name, state: state(before), command, refusal: result.error };
  }
  const outcome = patch(before, after);
  return {
    name,
    state: state(before),
    command,
    ...(Object.keys(outcome).length ? { patch: outcome } : { unchanged: true }),
  };
}

// The arguments a row may carry, as the service takes them.
type Arguments = Readonly<{
  root: string;
  label: string;
  rootIdentity: Readonly<{ device: string; inode: string }>;
  access: "read" | "write";
  workspaceId: string;
  excludedPaths: string[];
  approved: boolean;
  name: string;
  commands: string;
  filePolicy: string;
  expectedGeneration: number;
  expectedRevision: number;
  expectedRoot: string;
  buildId: string;
  success: boolean;
  checkId?: string;
  writableByOthers?: true;
}>;

function run(service: ProductConfigurationService, c: Command) {
  const value = c as unknown as Arguments;
  switch (c.kind) {
    case "add":
      return service.addWorkspace(
        {
          root: value.root,
          label: value.label,
          ...(value.rootIdentity ? { rootIdentity: value.rootIdentity } : {}),
        },
        value.access,
      );
    case "remove":
      return service.removeWorkspace(value.workspaceId);
    case "exclude":
      return service.updateWorkspaceExclusions(
        value.workspaceId,
        value.excludedPaths,
      );
    case "access":
      return service.updateWorkspaceAccess(value.workspaceId, value.access);
    case "history":
      return service.updateWorkspaceGitHistory(
        value.workspaceId,
        value.approved,
      );
    case "rename":
      return service.renameComputer(value.name);
    case "commands":
      return service.updateComputerCommands(value.commands);
    case "policy":
      return service.updateComputerFilePolicy(value.filePolicy);
    case "check":
      return service.recordFolderAccessCheck(
        value.workspaceId,
        value.expectedGeneration,
        value.buildId,
        value.rootIdentity,
        value.success,
        value.checkId,
        value.writableByOthers,
      );
    case "bind":
      return service.bindWorkspaceRootIdentity(
        value.workspaceId,
        value.expectedRevision,
        value.expectedRoot,
        value.rootIdentity,
      );
    case "verify": {
      const {
        kind: _kind,
        workspaceId,
        profile,
        runtimeGeneration: runtimeOf,
        buildId,
        protocol,
        ...observed
      } = c;
      return service.recordComputerVerification(
        workspaceId as string,
        { profile, runtimeGeneration: runtimeOf, buildId, protocol },
        observed as never,
      );
    }
    case "uncertain":
      return service.recordComputerMutationOutcomeUnknown(value.workspaceId);
    default:
      throw new Error(`unknown command ${c.kind}`);
  }
}

describe("Computer settings golden rows", () => {
  it("are what the current TypeScript decides", async () => {
    const rows: (Awaited<ReturnType<typeof row>> & {
      difference?: Difference;
    })[] = [];
    for (const entry of cases) {
      const answered = await row(entry);
      const difference = entry[3];
      // Every row where the desktop drops the mark names Go's difference.
      const step = ("patch" in answered ? answered.patch?.step : undefined) as
        Json | undefined;
      expect(step?.outcomeUnknown === false, answered.name).toBe(
        difference !== undefined,
      );
      rows.push(difference ? { ...answered, difference } : answered);
    }
    expectGoldenTable(
      "computer-settings-cases",
      "farol.computer-settings-cases/1",
      rows,
    );

    // Exhaustiveness. Every refusal these rules can give is in a row; a new
    // workspace refusal fails to type-check here until it is added.
    const folderRefusals: Record<WorkspaceRefusal, true> = {
      WORKSPACE_NOT_FOUND: true,
      WORKSPACE_ROOT_CHANGED: true,
    };
    expect(
      new Set(
        rows.flatMap((value) => ("refusal" in value ? [value.refusal] : [])),
      ),
    ).toEqual(
      new Set([
        ...Object.keys(folderRefusals),
        "SETTINGS_INPUT_INVALID",
        "WORKSPACE_SELECTION_PROTECTED",
        "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      ]),
    );
    // A new saved field has to be classified: carried into Go or ignored.
    const fields = (shape: object, expected: string[]) =>
      expect(Object.keys(shape).sort()).toEqual(expected.sort());
    fields(ApprovedProductWorkspaceSchema.shape, [
      "access",
      "accessCheck",
      "continuity", // never changed by these rules
      "excludedPaths",
      "gitHistoryApproved",
      "gitMetadata",
      "label",
      "root",
      "rootIdentity",
      "workspaceId",
    ]);
    fields(
      ApprovedProductWorkspaceSchema.shape.accessCheck.unwrap().unwrap().shape,
      [
        "buildId",
        "checkId",
        "computerGeneration",
        "rootIdentity",
        "verifiedAt",
        "writableByOthers",
      ],
    );
    fields(SetupVerificationSchema.shape, [
      "buildId",
      "configRevision",
      "profile",
      "protocol",
      "runtimeGeneration",
      "verifiedAt",
      "workspaceId",
    ]);
    fields(SetupReadinessSchema.shape, [
      "configured",
      "needsAction",
      "outcomeUnknown",
      "reachable",
      "recovery", // the verify step's, not Computer's
      "skipped",
      "unavailable",
      "verified",
      "visited",
    ]);
  });
});
