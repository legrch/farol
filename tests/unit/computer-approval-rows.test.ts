// Golden rows for the Go approval rules (modules/computer/domain/approval).
// This file drives the current TypeScript derivation, publisher and consent
// digest, and its output is tests/fixtures/computer-approval-cases.json, which
// the Go test replays. Never edit the fixture by hand: regenerate it with
// `npx vitest run tests/unit/computer-approval-rows.test.ts -u`.
import { describe, expect, it, vi } from "vitest";
import { GoComputerAuthority } from "../../apps/desktop/core/authority";
import type { Client } from "../../apps/desktop/bridge/client";
import type { Json } from "../../apps/desktop/bridge/wire";
import type { ComputerApproval } from "../../src/modules/computer/domain/authority";
import {
  ownerComputerConsentDigest,
  ownerComputerConsentProjection,
} from "../../src/modules/computer/infra/repo/consent";
import { ownerSettingsComputerApproval } from "../../src/modules/computer/infra/repo/settings";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import { SetupReadinessSchema } from "../../src/pkg/product-settings/setup";
import { ApprovedProductWorkspaceSchema } from "../../src/pkg/product-settings/workspace";
import { guidedSettingsFixture } from "../fixtures/guided-onboarding";

type Saved = ProductSettings["computer"]["workspaces"][number];
type Change = (settings: ProductSettings) => void;

const id = (n: number) => `00000000-0000-4000-8000-0000000000${n}`;

function base(): ProductSettings {
  const settings = guidedSettingsFixture();
  settings.computer.commands = "workspace";
  settings.computer.filePolicy = "approved-roots-v1";
  const workspace = settings.computer.workspaces[0]!;
  workspace.root = "/synthetic/work";
  workspace.access = "write";
  workspace.excludedPaths = ["/synthetic/work/private"];
  workspace.gitHistoryApproved = true;
  workspace.gitMetadata = {
    gitDirectory: "/synthetic/work/.git",
    commonDirectory: "/synthetic/work/.git",
  };
  return settings;
}

const first = (settings: ProductSettings) => settings.computer.workspaces[0]!;

function second(settings: ProductSettings, patch: Partial<Saved> = {}): Saved {
  const workspace: Saved = {
    workspaceId: id(10),
    root: "/synthetic/second",
    label: "Second",
    access: "read",
    excludedPaths: ["/synthetic/second/private"],
    rootIdentity: { device: "1", inode: "3" },
    ...patch,
  };
  settings.computer.workspaces.push(workspace);
  return workspace;
}

// Names the workspace schema must still have. A new one has to be classified
// here and, if it is an owner choice or evidence, carried into Go.
const workspaceFacts = [
  "access",
  "accessCheck",
  "excludedPaths",
  "gitHistoryApproved",
  "gitMetadata",
  "root",
  "rootIdentity",
  "workspaceId",
];
const workspaceIgnored = ["continuity", "label"];

// Text a path may hold that JSON spells differently between languages, and two
// names whose UTF-16 order differs from their byte order.
const odd = 'quote"back\\slash<&>';
const controls = "\b\t\n\f\r\u0001\u001f\u007f\u2028\u2029é";
const belowSurrogates = "\ue000";
const astral = "\u{10000}";

const cases: ReadonlyArray<readonly [string, Change, number?]> = [
  ["fresh shell with write, exclusion and history", () => {}],
  ["moment zero", () => {}, 0],
  ["a late moment", () => {}, 1_900_000_000_123],
  ["legacy file policy", (s) => void (s.computer.filePolicy = "")],
  ["absent file policy", (s) => void delete s.computer.filePolicy],
  ["no commands", (s) => void (s.computer.commands = "none")],
  ["verification commands", (s) => void (s.computer.commands = "verification")],
  ["read access", (s) => void (first(s).access = "read")],
  [
    "setup reachability unknown",
    (s) => void (s.setup.computer.reachable = "unknown"),
  ],
  [
    "setup unreachable",
    (s) => void (s.setup.computer.reachable = "unreachable"),
  ],
  ["outcome unknown", (s) => void (s.setup.computer.outcomeUnknown = true)],
  ["never verified", (s) => void (s.setup.computer.verified = null)],
  [
    "verification of another generation",
    (s) => {
      s.computer.generation = 2;
      first(s).accessCheck!.computerGeneration = 2;
    },
  ],
  [
    "access check of another generation",
    (s) => void (first(s).accessCheck!.computerGeneration = 2),
  ],
  [
    "verification and check of an older generation",
    (s) => void (s.computer.generation = 2),
  ],
  [
    "access check of another build",
    (s) => void (first(s).accessCheck!.buildId = "f".repeat(64)),
  ],
  [
    "another device since the check",
    (s) => void (first(s).rootIdentity!.device = "9"),
  ],
  [
    "another inode since the check",
    (s) => void (first(s).rootIdentity!.inode = "9"),
  ],
  ["access check cleared", (s) => void (first(s).accessCheck = null)],
  ["access check absent", (s) => void delete first(s).accessCheck],
  ["history unstated", (s) => void delete first(s).gitHistoryApproved],
  ["history refused", (s) => void (first(s).gitHistoryApproved = false)],
  ["no git metadata", (s) => void delete first(s).gitMetadata],
  ["no exclusions", (s) => void (first(s).excludedPaths = [])],
  ["a second unchecked folder", (s) => void second(s)],
  [
    "only the second folder is checked",
    (s) => {
      second(s, {
        accessCheck: structuredClone(first(s).accessCheck!),
      }).accessCheck!.rootIdentity = { device: "1", inode: "3" };
      first(s).accessCheck = null;
    },
  ],
  [
    "only the second folder may be written",
    (s) => {
      first(s).access = "read";
      second(s, { access: "write" });
    },
  ],
  [
    "a saved folder without identity is left out",
    (s) => {
      first(s).access = "read";
      delete second(s, { access: "write" }).rootIdentity;
    },
  ],
  [
    "no saved folder has an identity",
    (s) => {
      delete first(s).rootIdentity;
    },
  ],
  [
    "unbound folders with commands off",
    (s) => {
      s.computer.commands = "none";
      delete first(s).rootIdentity;
    },
  ],
  ["no folders", (s) => void (s.computer.workspaces = [])],
  [
    "no folders, legacy policy and no commands",
    (s) => {
      s.computer.workspaces = [];
      s.computer.commands = "none";
      delete s.computer.filePolicy;
    },
  ],
  [
    "folders out of identifier order",
    (s) => {
      first(s).workspaceId = id(30);
      second(s);
      second(s, { workspaceId: id(20), root: "/synthetic/third" });
      s.computer.workspaces[2]!.excludedPaths = [
        "/synthetic/third/z",
        "/synthetic/third/a",
        "/synthetic/third/B",
      ];
    },
  ],
  [
    "text that must be spelled exactly",
    (s) => {
      const workspace = first(s);
      workspace.root = `/synthetic/${odd}${controls}`;
      workspace.excludedPaths = [
        `${workspace.root}/${astral}`,
        `${workspace.root}/${belowSurrogates}`,
        `${workspace.root}/😀`,
        `${workspace.root}/a`,
      ];
      delete workspace.gitMetadata;
    },
  ],
];

async function published(settings: ProductSettings, now: number) {
  let sent: unknown;
  const request = vi.fn<Client["request"]>(async (method, body, options) => {
    const input = body as Record<string, Json>;
    if (method === "computer.authority.publish") sent = input.approval;
    return {
      requestId: options!.id!,
      operationId: options!.operationId!,
      context: { profileId: "profile", backendGeneration: "backend" },
      status: "ok",
      data:
        method === "computer.authority.deactivate"
          ? { fence: "1", storeRevision: "0" }
          : {
              fence: input.fence!,
              storeRevision: "1",
              settingsRevision: input.settingsRevision!,
              generation: String(
                (input.approval as Record<string, Json>).generation,
              ),
              approvalDigest: "a".repeat(64),
              publishOperationId: options!.operationId!,
            },
    } as never;
  });
  const owner = new GoComputerAuthority(
    { request },
    { profileId: "profile", backendGeneration: "backend" },
    () => now,
    "computer",
  );
  await (await owner.withdraw()).publish(settings);
  return sent;
}

async function row([name, change, now = 1_000]: (typeof cases)[number]) {
  const draft = base();
  change(draft);
  const settings = ProductSettingsSchema.parse(draft);
  const approval = ownerSettingsComputerApproval(settings, now);
  const sent = await published(settings, now);
  if (sent !== undefined) expect(sent).toEqual(approval);
  const { computer, setup } = settings;
  return {
    name,
    now,
    computer: {
      computerId: computer.computerId,
      generation: computer.generation,
      commands: computer.commands,
      filePolicy: computer.filePolicy,
      workspaces: computer.workspaces.map(
        ({ label: _label, continuity: _continuity, accessCheck, ...rest }) => ({
          ...rest,
          accessCheck: accessCheck && {
            buildId: accessCheck.buildId,
            computerGeneration: accessCheck.computerGeneration,
            rootIdentity: accessCheck.rootIdentity,
          },
        }),
      ),
    },
    readiness: {
      reachable: setup.computer.reachable,
      outcomeUnknown: setup.computer.outcomeUnknown,
      verified: setup.computer.verified && {
        configRevision: setup.computer.verified.configRevision,
        buildId: setup.computer.verified.buildId,
      },
    },
    published: sent !== undefined,
    approval: JSON.stringify(approval),
    consent: JSON.stringify(ownerComputerConsentProjection(settings)),
    consentDigest: ownerComputerConsentDigest(settings),
  };
}

describe("Computer approval golden rows", () => {
  it("are what the current TypeScript derives", async () => {
    const rows = [];
    for (const entry of cases) rows.push(await row(entry));
    await expect(
      `[\n${rows.map((value) => JSON.stringify(value)).join(",\n")}\n]\n`,
    ).toMatchFileSnapshot("../fixtures/computer-approval-cases.json");

    // Exhaustiveness: every value the settings schema and the approval admit is
    // in a row, and no schema field appears without being classified.
    const computer = rows.map((value) => value.computer);
    const approvals = rows.map(
      (value) => JSON.parse(value.approval) as ComputerApproval,
    );
    const every = (values: Iterable<unknown>, expected: readonly unknown[]) =>
      expect(new Set(values)).toEqual(new Set(expected));
    every(
      computer.map((value) => value.commands),
      ["none", "verification", "workspace"],
    );
    every(
      computer.map((value) => value.filePolicy),
      [undefined, "", "approved-roots-v1"],
    );
    every(
      rows.map((value) => value.readiness.reachable),
      SetupReadinessSchema.shape.reachable.options,
    );
    every(
      computer.flatMap((value) => value.workspaces.map((w) => w.access)),
      ApprovedProductWorkspaceSchema.shape.access.options,
    );
    const capabilities: Record<ComputerApproval["capabilities"][number], true> =
      {
        "workspace.list": true,
        "workspace.read": true,
        "workspace.search": true,
        "verification.run": true,
        "workspace.write": true,
        "workspace.shell": true,
      };
    every(
      approvals.flatMap((value) => value.capabilities),
      Object.keys(capabilities),
    );
    every(Object.keys(ApprovedProductWorkspaceSchema.shape), [
      ...workspaceFacts,
      ...workspaceIgnored,
    ]);
    every(Object.keys(ProductSettingsSchema.shape.computer.shape), [
      "computerId",
      "generation",
      "name",
      "commands",
      "filePolicy",
      "workspaces",
      "pendingEdit",
    ]);
  });
});
