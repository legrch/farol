// What the Settings service does with Go's answer: applied to the revision it
// was computed from or not at all, and nothing written without an answer.
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { goSettingsRules } from "../../../tests/support/rules";
import { defaultSettings } from "../../../src/apps/desktop/settings/rules";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import { guidedSettingsFixture } from "../../../tests/fixtures/guided-onboarding";
import { BridgeError, RequestNotSentError } from "../bridge/client";
import { settingsFacts, withPatch, type SettingsRules } from "./policy";
import { ProductConfigurationService, ProductSettingsStore } from "./product";

const COMPUTER_ID = "5f7c2b0e-3a1d-4e8b-9c6a-0d4f1e2b3a45";
const sha = (digit: string) => digit.repeat(64);

const roots: string[] = [];
afterEach(async () => {
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

// A service over a real file whose rules are Go's until a test says otherwise.
async function host() {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-policy-"));
  roots.push(root);
  const store = new ProductSettingsStore({ root });
  const port = { ask: goSettingsRules as SettingsRules };
  let id = 0;
  const service = new ProductConfigurationService(store, {
    id: () => `00000000-0000-4000-8000-${String(++id).padStart(12, "0")}`,
    homeDirectory: "/synthetic/home",
    settingsRules: (...args) => port.ask(...args),
  });
  await service.initialize();
  const save = vi.spyOn(store, "save");
  const document = () => {
    const snapshot = service.snapshot();
    if (snapshot.status !== "ready") throw new Error("not ready");
    return snapshot.settings;
  };
  return { store, port, service, save, document };
}

type Host = Awaited<ReturnType<typeof host>>;

const lost = () =>
  Promise.reject(new BridgeError("unavailable", "host_settings_policy_lost"));

// One command of each group.
const commands: ReadonlyArray<
  readonly [string, (h: Host) => Promise<{ ok: boolean }>]
> = [
  [
    "folder",
    (h) =>
      h.service.addReadonlyWorkspace({
        root: "/synthetic/work",
        label: "Work",
      }),
  ],
  ["machine", (h) => h.service.updateComputerCommands("verification")],
  [
    "connector",
    (h) => h.service.configureSecureMcpTunnel({ tunnelId: "tunnel-1" }),
  ],
];

describe("a settings change Go decides", () => {
  it.each(commands)(
    "writes an answered %s change and nothing for any other",
    async (_group, change) => {
      const h = await host();
      const before = h.document();
      const answers: ReadonlyArray<readonly [SettingsRules, string]> = [
        [
          async () => ({ status: "refused", code: "WORKSPACE_NOT_FOUND" }),
          "WORKSPACE_NOT_FOUND",
        ],
        [
          async () => ({ status: "refused", code: "invalid_ingress_request" }),
          "SETTINGS_UNAVAILABLE",
        ],
        [
          () =>
            Promise.reject(
              new BridgeError("unknown", "settings_policy_response_context"),
            ),
          "SETTINGS_UNAVAILABLE",
        ],
        // The core is gone before the answer is computed, and after it.
        [lost, "SETTINGS_UNAVAILABLE"],
        [
          async (...args) => {
            await goSettingsRules(...args);
            return lost();
          },
          "SETTINGS_UNAVAILABLE",
        ],
      ];
      for (const [ask, error] of answers) {
        h.port.ask = ask;
        expect(await change(h)).toMatchObject({ ok: false, error });
      }
      expect(h.save).not.toHaveBeenCalled();
      expect(h.document()).toEqual(before);
      expect(await h.store.load()).toEqual(before);

      // A core lost after the answer takes nothing back.
      h.port.ask = goSettingsRules;
      expect(await change(h)).toMatchObject({ ok: true });
      h.port.ask = lost;
      expect(h.document().revision).toBe(before.revision + 1);
      expect(await h.store.load()).toEqual(h.document());
    },
  );

  it("is refused without the rules", async () => {
    const h = await host();
    const bare = new ProductConfigurationService(h.store);
    await bare.initialize();
    expect(await bare.renameComputer("Studio")).toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(h.save).not.toHaveBeenCalled();
  });

  it("computes the second of two commands from the first's result", async () => {
    const h = await host();
    const asked: number[] = [];
    h.port.ask = (revision, facts, command) => {
      asked.push(revision);
      return goSettingsRules(revision, facts, command);
    };
    const first = h.document().revision;
    const results = await Promise.all([
      h.service.addReadonlyWorkspace({ root: "/synthetic/a", label: "A" }),
      h.service.addReadonlyWorkspace({ root: "/synthetic/b", label: "B" }),
    ]);
    expect(results.map((result) => result.ok)).toEqual([true, true]);
    expect(asked).toEqual([first, first + 1]);
    expect(h.document().computer.workspaces.map((w) => w.label)).toEqual([
      "A",
      "B",
    ]);
  });

  it("keeps an unknown runtime outcome when its rule cannot be asked", async () => {
    const h = await host();
    h.port.ask = lost;
    const before = h.document();
    const runtime = {
      runtimeGeneration: sha("1"),
      computerGeneration: before.computer.generation,
      buildId: sha("2"),
    };
    // A known outcome is only refused: the record stays as it was.
    await h.service.recordSecureMcpRuntime({ ...runtime, state: "ready" });
    expect(h.save).not.toHaveBeenCalled();
    expect(
      await h.service.recordSecureMcpRuntime({
        ...runtime,
        state: "outcome_unknown",
      }),
    ).toMatchObject({ ok: false, error: "SETTINGS_UNAVAILABLE" });
    const saved = (await h.store.load())!;
    expect(saved.setup.connect.outcomeUnknown).toBe(true);
    expect(saved.connectors.secureMcp.runtime).toMatchObject({
      state: "outcome_unknown",
      connectorGeneration: before.connectors.secureMcp.generation,
    });
    // Said again it writes nothing more.
    h.save.mockClear();
    await h.service.recordSecureMcpRuntime({
      ...runtime,
      state: "outcome_unknown",
    });
    expect(h.save).not.toHaveBeenCalled();
  });

  it("keeps an unknown start over a pending app check after a restart", async () => {
    const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-policy-"));
    roots.push(root);
    const seeded = guidedSettingsFixture();
    seeded.connectors.secureMcp.appVerificationPending = true;
    seeded.setup.connect.outcomeUnknown = true;
    await new ProductSettingsStore({ root }).save(seeded);
    const service = new ProductConfigurationService(
      new ProductSettingsStore({ root }),
      {
        settingsRules: () =>
          Promise.reject(new RequestNotSentError("backpressure")),
      },
    );
    await service.initialize();

    await service.recordSecureMcpRuntime({
      state: "outcome_unknown",
      runtimeGeneration: sha("9"),
      computerGeneration: seeded.computer.generation,
      buildId: sha("2"),
    });

    const restarted = new ProductConfigurationService(
      new ProductSettingsStore({ root }),
    );
    await restarted.initialize();
    const after = restarted.snapshot();
    if (after.status !== "ready") throw new Error("not ready");
    expect(connectorRuntimeUncertain(after.settings)).toBe(true);
    expect(after.settings.connectors.secureMcp).toMatchObject({
      appVerificationPending: true,
      runtime: {
        state: "outcome_unknown",
        runtimeGeneration: sha("9"),
        connectorGeneration: seeded.connectors.secureMcp.generation,
      },
    });
  });

  it.each([
    ["is not answered", lost],
    [
      "cannot read the request",
      async () => ({
        status: "refused" as const,
        code: "invalid_ingress_request",
      }),
    ],
  ])("keeps an unknown file effect when its rule %s", async (_name, ask) => {
    const h = await host();
    h.port.ask = ask;
    await h.service.recordComputerMutationOutcomeUnknown("any");
    expect((await h.store.load())!.setup.computer.outcomeUnknown).toBe(true);
  });
});

describe("the desktop's side of the rules", () => {
  const settings = () => defaultSettings(() => COMPUTER_ID);
  const folder = {
    workspaceId: "00000000-0000-4000-8000-000000000001",
    root: "/synthetic/work",
    label: "Work",
    access: "read" as const,
    excludedPaths: [],
    gitMetadata: { gitDirectory: "/g", commonDirectory: "/c" },
  };

  it("keeps a folder's continuity and the pending edit to their owners", () => {
    const current = settings();
    current.computer.workspaces = [
      { ...folder, continuity: { marker: true } as never },
    ];
    current.computer.pendingEdit = { operationId: "a" } as never;
    const facts = settingsFacts(current);
    expect(facts).not.toContain("continuity");
    expect(facts).not.toContain("pendingEdit");
  });

  it.each([
    ["a list", "[]"],
    ["an unknown field", '{"extra":1}'],
    ["an unknown step field", '{"step":{"visited":true}}'],
    ["a wrong type", '{"generation":"2"}'],
    ["a skipped revision", '{"revision":3}'],
    ["a changed folder it does not hold", '{"folders":[{"workspaceId":"a"}]}'],
    ["a removed folder it does not hold", '{"removed":"a"}'],
  ])("refuses %s", (_, patch) => {
    expect(() => withPatch(settings(), patch)).toThrow();
  });

  it("writes an answer's fields and leaves the rest", () => {
    const current = settings();
    expect(withPatch(current, "{}")).toBe(current);
    const added = withPatch(
      current,
      JSON.stringify({ revision: 2, added: { ...folder, accessCheck: null } }),
    );
    expect(added.computer.workspaces).toEqual([folder]);
    const changed = withPatch(
      added,
      JSON.stringify({
        folders: [
          {
            workspaceId: folder.workspaceId,
            gitMetadata: null,
            rootIdentity: { device: "1", inode: "2" },
          },
        ],
      }),
    ).computer.workspaces[0]!;
    expect(changed).not.toHaveProperty("gitMetadata");
    expect(changed.accessCheck).toBeNull();
    expect(
      withPatch(added, JSON.stringify({ removed: folder.workspaceId })).computer
        .workspaces,
    ).toEqual([]);
    expect(added.computer.workspaces).toHaveLength(1);
  });
});
