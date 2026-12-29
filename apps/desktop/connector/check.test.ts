import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import type {
  ProductSettings,
  SeparateAppVerificationScope,
} from "../ipc/configuration/contract";
import { separateAppVerificationScopeCurrent } from "../ipc/configuration/verification";
import { currentConnectorAttachment } from "./wait";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import { validate } from "../bridge/wire";
import {
  connectorAppBinding,
  connectorAppScope,
  createConnectorCheck,
  type ConnectorAppVerificationBinding,
} from "./check";
import {
  openAdmission,
  openFacts,
} from "../../../tests/support/desktop-admission";

const challengeValue = "00000000-0000-4000-8000-000000000003";
const receiptSha256 = "f".repeat(64);

/** The settings of an app whose attachment has not been proven yet. */
function pendingSettings() {
  const settings = guidedSettingsFixture();
  const connector = settings.connectors.secureMcp;
  connector.chatgptApp = {
    name: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: connector.generation,
  };
  connector.appVerificationPending = false;
  settings.setup.connect.outcomeUnknown = false;
  connector.attachment = null;
  connector.challenge = {
    value: challengeValue,
    challengeSha256: createHash("sha256").update(challengeValue).digest("hex"),
    runtimeGeneration: connector.runtime!.runtimeGeneration,
    computerGeneration: 1,
    buildId: fixtureBuildId,
    preparedAt: "2026-01-01T00:00:00.000Z",
  };
  return settings;
}

function build() {
  const settings = pendingSettings();
  const connector = settings.connectors.secureMcp;
  const owner = {
    snapshot: vi.fn(() => ({ status: "ready" as const, settings })),
    // Go's answer: the attachment it records.
    attach: vi.fn(async (_body: Record<string, unknown>) => ({
      result: { ok: true, snapshot: owner.snapshot() },
      answer: {
        status: "done",
        evidence: {
          runtimeGeneration: connector.runtime!.runtimeGeneration,
          computerGeneration: "1",
          workspaceId: fixtureWorkspaceId,
          challengeSha256: connector.challenge!.challengeSha256,
          receiptSha256,
        },
      },
    })),
    custody: vi.fn((call: "attach", body: Record<string, unknown>): unknown =>
      owner[call](body),
    ),
  };
  const runtime = { isRunning: vi.fn(() => true) };
  const admission = openAdmission({ engineDown: () => false }, openFacts());
  const reservations: string[] = [];
  const reserveAdmitted = admission.reserveAdmitted.bind(admission);
  vi.spyOn(admission, "reserveAdmitted").mockImplementation((kind) => {
    reservations.push(kind);
    return reserveAdmitted(kind);
  });
  const fixture: Record<string, unknown> = {
    configuration: owner,
    secureMcpConnectorRuntime: runtime,
  };
  const check = createConnectorCheck({
    configuration: () => fixture.configuration as never,
    secureMcpConnectorRuntime: () => fixture.secureMcpConnectorRuntime as never,
    desktopAdmission: admission,
    configurationFailure: (error) => ({ ok: false, error }) as never,
  });
  return {
    check,
    fixture,
    connector,
    owner,
    runtime,
    admission,
    reservations,
  };
}

const failure = (error: string) => ({ ok: false, error });

afterEach(() => {
  vi.restoreAllMocks();
});

type Json = Record<string, unknown>;

// Go judges the binding of an app check before the claim; what this process
// still asks of it for the page has to answer the same.
// `apps/engine/modules/computer/domain/settings/binding_test.go` replays these rows too.
describe("the binding rules this process shares with Go", () => {
  const table = JSON.parse(
    readFileSync(
      new URL("../../../tests/fixtures/app-scope-cases.json", import.meta.url),
      "utf8",
    ),
  ) as {
    document: Json;
    scope: ConnectorAppVerificationBinding & { appName: string };
    bases: Record<string, Json>;
    cases: {
      name: string;
      base: string;
      set: Json;
      attachment: boolean;
      separate: boolean;
    }[];
  };

  it.each(table.cases)("$name", ({ base, set, ...answer }) => {
    const settings = structuredClone(table.document);
    for (const [path, value] of [
      ...Object.entries(table.bases[base]!),
      ...Object.entries(set),
    ]) {
      const names = path.split(".");
      const last = names.pop()!;
      const at = names.reduce((held, name) => held[name] as Json, settings);
      at[last] = structuredClone(value);
    }
    const saved = settings as unknown as ProductSettings;
    const separate: SeparateAppVerificationScope = {
      ...table.scope,
      ownerAuthorized: true,
    };
    const { buildId } = table.scope;
    expect({
      attachment: currentConnectorAttachment(saved, buildId) !== null,
      separate: separateAppVerificationScopeCurrent(saved, separate, buildId),
    }).toEqual({
      attachment: answer.attachment,
      separate: answer.separate,
    });
  });
});

describe("connectorAppBinding", () => {
  it.each([
    ["a folder", { workspaceId: fixtureWorkspaceId, appName: "Farol Dev" }],
    ["no folder", { workspaceId: null, appName: "Farol Dev" }],
    ["no app", { workspaceId: fixtureWorkspaceId }],
  ])("reads back the scope that was asked, with %s", (_name, part) => {
    const binding: ConnectorAppVerificationBinding = {
      tunnelId: "tunnel_fixture",
      connectorGeneration: 3,
      computerGeneration: 2,
      runtimeGeneration: "b".repeat(64),
      challengeSha256: "c".repeat(64),
      buildId: fixtureBuildId,
      ...part,
    };
    const scope = connectorAppScope(binding);
    expect(validate("ComputerCustodyScope", scope)).toBe(true);
    expect(connectorAppBinding(scope)).toEqual(binding);
  });
});

describe("checkSecureMcpAttachment", () => {
  it.each(["configuration", "secureMcpConnectorRuntime"])(
    "refuses a missing %s before reserving admission",
    async (name) => {
      const f = build();
      f.fixture[name] = null;
      expect(await f.check.checkSecureMcpAttachment()).toEqual(
        failure("SETTINGS_UNAVAILABLE"),
      );
      expect(f.reservations).toEqual([]);
    },
  );

  it("refuses while a connector task is running, and leaves that task's reservation alone", async () => {
    const f = build();
    const held = f.admission.reserveAdmitted("connector-task");
    f.reservations.length = 0;
    expect(await f.check.checkSecureMcpAttachment()).toEqual(
      failure("CONNECTOR_ALREADY_RUNNING"),
    );
    expect(f.reservations).toEqual([]);
    expect(f.admission.occupied("connector-task")).toBe(true);
    held.release();
  });

  it("holds connector admission while Go records and releases it afterwards", async () => {
    const f = build();
    let during: boolean | null = null;
    f.owner.attach.mockImplementationOnce((async () => {
      during = f.admission.occupied("connector-task");
      throw new Error("BRIDGE_THREW");
    }) as never);
    await expect(f.check.checkSecureMcpAttachment()).rejects.toThrow(
      "BRIDGE_THREW",
    );
    expect(during).toBe(true);
    expect(f.reservations).toEqual(["connector-task"]);
    expect(f.admission.occupied("connector-task")).toBe(false);
  });

  // Go reads the proof and judges it: the desktop only asks, with what it
  // alone knows.
  it("asks Go to record the attachment and returns its evidence", async () => {
    const f = build();
    const result = await f.check.checkSecureMcpAttachment();
    expect(f.owner.custody).toHaveBeenCalledExactlyOnceWith("attach", {});
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "connector.attachment",
        runtimeGeneration: f.connector.runtime!.runtimeGeneration,
        computerGeneration: 1,
        workspaceId: fixtureWorkspaceId,
        challengeSha256: f.connector.challenge!.challengeSha256,
        receiptSha256,
      },
    });
  });

  it("asks Go also where the tunnel is stopped", async () => {
    const f = build();
    f.runtime.isRunning.mockReturnValue(false);
    await f.check.checkSecureMcpAttachment();
    expect(f.owner.custody).toHaveBeenCalledExactlyOnceWith("attach", {});
  });

  it("returns Go's refusal, and reads an answer without evidence as none", async () => {
    const f = build();
    f.owner.attach.mockResolvedValueOnce({
      result: {
        ok: false,
        error: "CONNECTOR_ATTACHMENT_NOT_FOUND",
        snapshot: f.owner.snapshot(),
      },
      answer: { status: "refused" },
    } as never);
    expect(await f.check.checkSecureMcpAttachment()).toMatchObject(
      failure("CONNECTOR_ATTACHMENT_NOT_FOUND"),
    );
    f.owner.attach.mockResolvedValueOnce({
      result: { ok: true, snapshot: f.owner.snapshot() },
      answer: { status: "done" },
    } as never);
    expect(await f.check.checkSecureMcpAttachment()).toEqual(
      failure("CONNECTOR_ATTACHMENT_INVALID"),
    );
  });
});
