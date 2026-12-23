import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { ownerComputerConsentDigest } from "../../../src/modules/computer/infra/repo/consent";
import { defaultSettings } from "../../../src/apps/desktop/settings/rules";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import {
  originalStopAdmissible,
  originalStopCandidate as candidateOf,
  originalStopPlan,
  originalStopReadbackMatches as readbackMatches,
  originalStopReceipt,
  originalStopSelectionRefusal as selectionRefusal,
  settingsDocumentDigest,
  type OriginalStopSelection,
} from "./stop";
import { settingsCommand, settingsFacts, type SettingsRules } from "./policy";
import { ProductConfigurationService, ProductSettingsStore } from "./product";
import { goSettingsRules } from "../../../tests/support/rules";

const uuid = "12345678-1234-4234-8234-123456789abc";
const other = "22345678-1234-4234-8234-123456789abc";
const effect = "11111111-1111-4111-8111-111111111111";
const sha = (character: string) => character.repeat(64);
const NOW = "2026-11-26T10:00:00.000Z";

type Connector = ProductSettings["connectors"]["secureMcp"];
type Connect = ProductSettings["setup"]["connect"];

const base = (): ProductSettings => defaultSettings(() => uuid);

function withConnector(
  settings: ProductSettings,
  connector: Partial<Connector> = {},
  connect: Partial<Connect> = {},
): ProductSettings {
  return ProductSettingsSchema.parse({
    ...settings,
    connectors: {
      ...settings.connectors,
      secureMcp: { ...settings.connectors.secureMcp, ...connector },
    },
    setup: {
      ...settings.setup,
      connect: { ...settings.setup.connect, ...connect },
    },
  });
}

const runtimeRecord = (overrides: Record<string, unknown> = {}) => ({
  state: "ready" as const,
  connectorGeneration: 2,
  runtimeGeneration: sha("1"),
  computerGeneration: 1,
  buildId: sha("2"),
  observedAt: NOW,
  ...overrides,
});

const challengeRecord = () => ({
  value: other,
  challengeSha256: sha("4"),
  runtimeGeneration: sha("1"),
  computerGeneration: 1,
  buildId: sha("2"),
  preparedAt: NOW,
});

// Settings with a connected runtime: the state an original stop acts on.
const attachmentRecord = () => ({
  tunnelId: "tunnel-1",
  workspaceId: other,
  connectorGeneration: 2,
  runtimeGeneration: sha("1"),
  computerGeneration: 1,
  buildId: sha("2"),
  challengeSha256: sha("4"),
  receiptSha256: sha("5"),
  verifiedAt: NOW,
});

const connected = (): ProductSettings =>
  withConnector(
    base(),
    {
      generation: 2,
      runtime: runtimeRecord(),
      challenge: challengeRecord(),
      attachment: attachmentRecord(),
    },
    { outcomeUnknown: false, needsAction: null },
  );

const selectionFor = (
  settings: ProductSettings,
  overrides: Partial<OriginalStopSelection> = {},
): OriginalStopSelection => ({
  effectId: effect,
  expectedRevision: settings.revision,
  expectedDigest: settingsDocumentDigest(settings),
  computerGeneration: settings.computer.generation,
  connectorGeneration: settings.connectors.secureMcp.generation,
  consentDigest: ownerComputerConsentDigest(settings),
  ...overrides,
});

const callback = () => undefined;

// The service passes the Computer module's owner-consent digest in.
const originalStopSelectionRefusal = (
  settings: ProductSettings,
  selection: OriginalStopSelection,
) => selectionRefusal(settings, selection, ownerComputerConsentDigest);
// Go's stopped publication of the settings, as the service asks for it.
async function publication(settings: ProductSettings): Promise<string> {
  const ruling = await goSettingsRules(
    settings.revision,
    settingsFacts(settings),
    settingsCommand({
      kind: "publishStop",
      input: { purpose: "stop", revision: settings.revision },
    }),
  );
  if (ruling.status !== "answered") throw new Error(ruling.code);
  return ruling.patch;
}
const originalStopCandidate = async (
  settings: ProductSettings,
  selection: OriginalStopSelection,
) =>
  candidateOf(
    settings,
    selection,
    ownerComputerConsentDigest,
    await publication(settings),
  );
const originalStopReadbackMatches = (
  readback: ProductSettings,
  candidate: ProductSettings,
  plan: ReturnType<typeof originalStopPlan>,
  selection: OriginalStopSelection,
) =>
  readbackMatches(
    readback,
    candidate,
    plan,
    selection,
    ownerComputerConsentDigest,
  );

describe("originalStopAdmissible", () => {
  it("admits loaded, unfenced settings with both callbacks", () => {
    expect(originalStopAdmissible(connected(), false, callback, callback)).toBe(
      true,
    );
  });

  it.each<[string, ProductSettings | null, boolean, unknown, unknown]>([
    ["no settings loaded", null, false, callback, callback],
    ["a fenced delivery", connected(), true, callback, callback],
    ["no intent callback", connected(), false, undefined, callback],
    ["a non-function intent callback", connected(), false, "admit", callback],
    ["no currentness callback", connected(), false, callback, undefined],
    ["a non-function currentness callback", connected(), false, callback, {}],
  ])("refuses %s", (_, settings, fenced, admit, current) => {
    expect(originalStopAdmissible(settings, fenced, admit, current)).toBe(
      false,
    );
  });

  it("keeps a runtime whose outcome is unknown refused", () => {
    const settings = withConnector(base(), {
      generation: 2,
      runtime: runtimeRecord({ state: "outcome_unknown" }),
      challenge: challengeRecord(),
    });
    expect(originalStopAdmissible(settings, false, callback, callback)).toBe(
      false,
    );
  });

  it("keeps an unknown connect outcome refused unless it is a pending app check", () => {
    const unknown = withConnector(connected(), {}, { outcomeUnknown: true });
    expect(originalStopAdmissible(unknown, false, callback, callback)).toBe(
      false,
    );
    const pendingApp = withConnector(
      connected(),
      { appVerificationPending: true },
      { outcomeUnknown: true },
    );
    expect(originalStopAdmissible(pendingApp, false, callback, callback)).toBe(
      true,
    );
  });

  it("never calls either callback", () => {
    let calls = 0;
    const counted = () => {
      calls += 1;
    };
    originalStopAdmissible(connected(), false, counted, counted);
    expect(calls).toBe(0);
  });
});

describe("originalStopSelectionRefusal", () => {
  it("accepts a selection that names these exact settings", () => {
    const settings = connected();
    expect(
      originalStopSelectionRefusal(settings, selectionFor(settings)),
    ).toBeNull();
  });

  it.each<[string, Partial<OriginalStopSelection>]>([
    ["a fractional revision", { expectedRevision: 1.5 }],
    ["an unsafe revision", { expectedRevision: Number.MAX_SAFE_INTEGER + 1 }],
    ["a short document digest", { expectedDigest: "abc" }],
    ["an upper-case document digest", { expectedDigest: sha("A") }],
    ["a non-hex consent digest", { consentDigest: sha("g") }],
    ["an empty consent digest", { consentDigest: "" }],
  ])("refuses %s as an invalid selection", (_, overrides) => {
    const settings = connected();
    expect(
      originalStopSelectionRefusal(settings, selectionFor(settings, overrides)),
    ).toBe("selection_invalid");
  });

  it.each<[string, (s: ProductSettings) => Partial<OriginalStopSelection>]>([
    ["a stale revision", (s) => ({ expectedRevision: s.revision - 1 })],
    [
      "a stale Computer generation",
      (s) => ({ computerGeneration: s.computer.generation + 1 }),
    ],
    [
      "a stale connector generation",
      (s) => ({
        connectorGeneration: s.connectors.secureMcp.generation + 1,
      }),
    ],
  ])("refuses %s", (_, overrides) => {
    const settings = connected();
    expect(
      originalStopSelectionRefusal(
        settings,
        selectionFor(settings, overrides(settings)),
      ),
    ).toBe("selection_stale");
  });

  it("refuses a document digest of other bytes", () => {
    const settings = connected();
    expect(
      originalStopSelectionRefusal(
        settings,
        selectionFor(settings, { expectedDigest: sha("e") }),
      ),
    ).toBe("digest_mismatch");
  });

  it("refuses an owner-consent digest of other limits", () => {
    const settings = connected();
    expect(
      originalStopSelectionRefusal(
        settings,
        selectionFor(settings, { consentDigest: sha("f") }),
      ),
    ).toBe("digest_mismatch");
  });

  it("refuses a selection taken from the prior revision after settings moved", () => {
    const prior = connected();
    const moved = { ...prior, revision: prior.revision + 1 };
    expect(originalStopSelectionRefusal(moved, selectionFor(prior))).toBe(
      "selection_stale",
    );
  });
});

describe("originalStopCandidate", () => {
  it("drops the runtime, challenge and attachment and advances the revision", async () => {
    const settings = connected();
    expect(settings.connectors.secureMcp.attachment).not.toBeNull();
    const before = structuredClone(settings);
    const result = await originalStopCandidate(
      settings,
      selectionFor(settings),
    );
    expect(result.kind).toBe("candidate");
    if (result.kind !== "candidate") return;
    const next = result.settings;
    expect(next.revision).toBe(settings.revision + 1);
    expect(next.connectors.secureMcp.runtime).toBeNull();
    expect(next.connectors.secureMcp.challenge).toBeNull();
    expect(next.connectors.secureMcp.attachment).toBeNull();
    expect(next.setup.connect.unavailable).toBeNull();
    expect(next.connectors.secureMcp.generation).toBe(
      settings.connectors.secureMcp.generation,
    );
    expect(next.computer).toEqual(settings.computer);
    expect(ownerComputerConsentDigest(next)).toBe(
      ownerComputerConsentDigest(settings),
    );
    ProductSettingsSchema.parse(next);
    // The caller's settings are never mutated.
    expect(settings).toEqual(before);
  });

  it("keeps a setup-level fence it does not own", async () => {
    // Only a pending app check leaves a fenced connector stoppable.
    const settings = withConnector(
      connected(),
      { appVerificationPending: true },
      { outcomeUnknown: true },
    );
    const result = await originalStopCandidate(
      settings,
      selectionFor(settings),
    );
    expect(result.kind).toBe("candidate");
    if (result.kind !== "candidate") return;
    expect(result.settings.setup.connect.outcomeUnknown).toBe(true);
  });

  it("stops a connector that holds only a challenge", async () => {
    const settings = withConnector(connected(), { runtime: null });
    const result = await originalStopCandidate(
      settings,
      selectionFor(settings),
    );
    expect(result.kind).toBe("candidate");
  });

  it("refuses when there is nothing to stop", async () => {
    const settings = withConnector(connected(), {
      runtime: null,
      challenge: null,
      attachment: null,
    });
    expect(
      await originalStopCandidate(settings, selectionFor(settings)),
    ).toEqual({
      kind: "refused",
      cause: "nothing_to_stop",
    });
  });

  it("refuses a candidate the schema does not accept", async () => {
    const settings = { ...connected(), general: null } as never;
    expect(
      candidateOf(
        settings,
        selectionFor(connected()),
        ownerComputerConsentDigest,
        await publication(connected()),
      ),
    ).toEqual({ kind: "refused", cause: "candidate_invalid" });
  });

  it("refuses a candidate whose owner consent no longer matches the selection", async () => {
    const settings = connected();
    expect(
      await originalStopCandidate(
        settings,
        selectionFor(settings, { consentDigest: sha("f") }),
      ),
    ).toEqual({ kind: "refused", cause: "consent_changed" });
  });
});

describe("originalStopPlan and originalStopReceipt", () => {
  it("binds the original and next documents and the selection into the plan", async () => {
    const settings = connected();
    const selection = selectionFor(settings);
    const result = await originalStopCandidate(settings, selection);
    if (result.kind !== "candidate") throw new Error("candidate expected");
    const plan = originalStopPlan(settings, result.settings, selection);
    expect(plan).toEqual({
      effectId: effect,
      expectedRevision: String(settings.revision),
      expectedDigest: selection.expectedDigest,
      nextRevision: String(settings.revision + 1),
      nextDigest: settingsDocumentDigest(result.settings),
      computerGeneration: String(settings.computer.generation),
      connectorGeneration: String(settings.connectors.secureMcp.generation),
      consentDigest: selection.consentDigest,
    });
  });

  it("certifies exactly the admitted plan, field for field", async () => {
    const plan = {
      effectId: effect,
      expectedRevision: "3",
      expectedDigest: sha("a"),
      nextRevision: "4",
      nextDigest: sha("b"),
      computerGeneration: "1",
      connectorGeneration: "2",
      consentDigest: sha("c"),
    };
    expect(originalStopReceipt(plan)).toEqual({
      effectId: effect,
      revision: "4",
      documentDigest: sha("b"),
      computerGeneration: "1",
      connectorGeneration: "2",
      consentDigest: sha("c"),
    });
  });
});

describe("originalStopReadbackMatches", () => {
  async function admitted() {
    const settings = connected();
    const selection = selectionFor(settings);
    const result = await originalStopCandidate(settings, selection);
    if (result.kind !== "candidate") throw new Error("candidate expected");
    const plan = originalStopPlan(settings, result.settings, selection);
    return { candidate: result.settings, plan, selection };
  }

  it("accepts the exact admitted candidate read back", async () => {
    const { candidate, plan, selection } = await admitted();
    expect(
      originalStopReadbackMatches(
        structuredClone(candidate),
        candidate,
        plan,
        selection,
      ),
    ).toBe(true);
  });

  it("does not accept other bytes, so the service answers UNKNOWN", async () => {
    const { candidate, plan, selection } = await admitted();
    const crossed = structuredClone(candidate);
    crossed.general = { ...crossed.general, launchAtLogin: true } as never;
    expect(
      originalStopReadbackMatches(crossed, candidate, plan, selection),
    ).toBe(false);
  });

  it("does not accept a crossed owner-consent policy", async () => {
    const { candidate, plan, selection } = await admitted();
    const crossed = structuredClone(candidate);
    crossed.computer.commands =
      crossed.computer.commands === "none" ? "verification" : "none";
    expect(
      originalStopReadbackMatches(crossed, candidate, plan, selection),
    ).toBe(false);
  });

  it("does not accept a changed consent digest under a matching document digest", async () => {
    const { candidate, selection } = await admitted();
    const readback = structuredClone(candidate);
    readback.computer.commands =
      readback.computer.commands === "none" ? "verification" : "none";
    // The plan binds the readback bytes, so the document digest matches and
    // only the consent-digest comparison can refuse.
    const plan = originalStopPlan(connected(), readback, selection);
    expect(plan.nextDigest).toBe(settingsDocumentDigest(readback));
    expect(readback.revision).toBe(candidate.revision);
    expect(ownerComputerConsentDigest(readback)).not.toBe(
      selection.consentDigest,
    );
    expect(
      originalStopReadbackMatches(readback, candidate, plan, selection),
    ).toBe(false);
  });

  it("does not accept a revision other than the candidate's", async () => {
    const { candidate, selection } = await admitted();
    const readback = { ...structuredClone(candidate) };
    const shifted = { ...candidate, revision: candidate.revision + 1 };
    // The plan binds the readback bytes, so only the revision check can refuse.
    const plan = originalStopPlan(connected(), readback, selection);
    expect(
      originalStopReadbackMatches(readback, shifted, plan, selection),
    ).toBe(false);
  });

  it("does not accept a readback of the original bytes", async () => {
    const { candidate, plan, selection } = await admitted();
    expect(
      originalStopReadbackMatches(connected(), candidate, plan, selection),
    ).toBe(false);
  });
});

describe("an original stop without a ruling", () => {
  it.each<[string, SettingsRules]>([
    ["refused", async () => ({ status: "refused", code: "refused" })],
    ["not answered", () => Promise.reject(new Error("no core"))],
  ])("is not written and admits no intent when %s", async (_, rules) => {
    const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-stop-"));
    const store = new ProductSettingsStore({ root });
    await store.save(connected());
    const service = new ProductConfigurationService(store, {
      settingsRules: rules,
    });
    await service.initialize();
    const snapshot = service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    const before = await store.load();
    const admit = vi.fn(async () => undefined);

    expect(
      await service.commitOriginalStoppedSettings(
        selectionFor(snapshot.settings),
        admit,
        () => true,
      ),
    ).toEqual({ status: "not_written" });
    expect(admit).not.toHaveBeenCalled();
    expect(await store.load()).toEqual(before);
    await fs.rm(root, { recursive: true, force: true });
  });
});
