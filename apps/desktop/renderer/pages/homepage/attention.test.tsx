import { afterEach, expect, it } from "vitest";
import { act } from "react";
import { task } from "../../../../../tests/renderer/fixture";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import {
  event,
  mount,
  unmount,
  working,
} from "../../../../../tests/renderer/home-fixture";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(unmount);

it("keeps task attention and routes the same task without activating or retrying it", async () => {
  const failed = {
    ...task(),
    provider: "chatgpt" as const,
    lifecycle: "failed" as const,
  };
  const h = await mount({
    ...working(),
    tasks: { revision: 1, tasks: [failed] },
  });
  expect(h.host.querySelector(".home-attention")?.textContent).toContain(
    "Task 1",
  );
  // Latest controller state must still contain the same exact task.
  await act(async () => h.f.emit("tasks", { revision: 1, tasks: [failed] }));
  await act(async () =>
    h.host.querySelector<HTMLButtonElement>(".home-attention button")!.click(),
  );
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "chatgpt",
    taskId: failed.taskId,
  });
  expect(h.f.api.task).not.toHaveBeenCalled();
});
it.each([
  ["connection-test:run", "Ping did not go through"],
  ["deep-test:run", "An action could not finish"],
])(
  "drops a refused %s attempt once a later one is applied",
  async (kind, row) => {
    const attempt = (n: number, state: "applied" | "refused") => {
      const id = `${kind}:${String(n).repeat(8)}-1111-4111-8111-111111111111`;
      return { [id]: { id, state, code: null } };
    };
    const answered = await mount({
      ...working(),
      intents: { ...attempt(1, "refused"), ...attempt(2, "applied") },
    });
    expect(answered.host.textContent).not.toContain(row);
    const open = await mount({
      ...working(),
      intents: { ...attempt(1, "applied"), ...attempt(2, "refused") },
    });
    expect(open.host.textContent).toContain(row);
  },
);
it.each([
  "settings:connector.discover-client:",
  "settings:connector.start:",
  "settings:connector.repair:",
])("drops a refused %s while its setup step passes", async (id) => {
  const intents = { [id]: { id, state: "refused" as const, code: null } };
  const h = await mount({ ...working(), intents });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).not.toContain("An action could not finish");
});
it("drops a refused check after a newer guide confirms the folders but retains a refused change", async () => {
  const id = "settings:computer.guide-folder:app";
  const later = id + ":withdrawal";
  for (const guideCheckOnly of [true, false]) {
    const h = await mount({
      ...working(),
      intents: {
        [id]: { id, state: "refused", code: null, guideCheckOnly },
        [later]: { id: later, state: "applied", code: null },
      },
      setupCheckOrder: { [id]: 1, [later]: 2 },
    });
    expect(h.host.textContent?.includes("An action could not finish")).toBe(
      !guideCheckOnly,
    );
  }
});
// The step still passes when a change the owner asked for did not happen.
it.each([
  "settings:connector.stop:",
  "settings:computer.remove-workspace:app",
  "settings:computer.guide-folder:app",
  "settings:computer.update-exclusions:app",
  "settings:computer.add-workspace:",
  "settings:connector.save-and-connect:",
  "settings:connector.select-chatgpt-app:",
])("keeps a refused %s although setup passes", async (id) => {
  const intents = { [id]: { id, state: "refused" as const, code: null } };
  const h = await mount({ ...working(), intents });
  expect(h.host.textContent).toContain("An action could not finish");
});
it("keeps a refused action whose setup step does not pass, or has none", async () => {
  const refused = (id: string) => ({
    [id]: { id, state: "refused" as const, code: null },
  });
  const value = working();
  const settings = (
    value.configuration as { settings: ReturnType<typeof readySettings> }
  ).settings;
  settings.connectors.secureMcp.attachment = null;
  for (const intents of [
    refused("settings:connector.verify-app:"),
    refused("settings:support.export:"),
  ]) {
    const h = await mount({ ...value, intents });
    expect(h.host.textContent).toContain("An action could not finish");
  }
});
it("says what stopped a refused Ping instead of sending to Setup", async () => {
  const id = "connection-test:run:11111111-1111-4111-8111-111111111111";
  const h = await mount({
    ...working(),
    intents: {
      [id]: { id, state: "refused", code: "CONNECTION_CHECK_BLOCKED" },
    },
  });
  expect(h.host.textContent).toContain("Ping did not go through");
  expect(h.host.textContent).toContain(
    "Farol's check record refused this ping.",
  );
  expect(h.host.textContent).not.toContain("Review setup");
  const row = [...h.host.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("Ping did not go through"),
  )!;
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination.area).toBe("activity");
});
it("routes unresolved update evidence to the existing sheet from working Home", async () => {
  const h = await mount({
    ...working(),
    update: {
      phase: "failed",
      code: "UPDATE_UNCONFIRMED",
      recoveryRequired: true,
    },
  });
  expect(h.host.querySelector(".home-attention")?.textContent).toContain(
    "Update recovery",
  );
  await act(async () =>
    h.host.querySelector<HTMLButtonElement>(".home-attention button")!.click(),
  );
  expect(h.c.getSnapshot().overlay).toBe("unresolved-actions");
  expect(h.f.api.installedUpdate).not.toHaveBeenCalledWith(
    expect.objectContaining({ kind: "restart-confirmed" }),
  );
});

it("keeps recorded unknown history out of Home without clearing it", async () => {
  const events = ["one", "two", "three"].map((id) => ({
    ...event(id, 1),
    kind: "hub.lifecycle",
    outcome: "unknown" as const,
    phase: "outcome_unknown" as const,
  }));
  const h = await mount({ ...working(), activity: events });
  expect(h.host.querySelector(".home-attention")).toBeNull();
  expect(h.host.textContent).not.toContain("Review history");
  expect(events.every((e) => e.outcome === "unknown")).toBe(true);
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

// Nothing was sent and the work ends by itself; the Ping button says it where
// it was pressed.
it.each(["CHATGPT_TASK_IN_PROGRESS", "CONNECTION_CHECK_PENDING"])(
  "keeps no row for a Ping refused as busy: %s",
  async (code) => {
    const id = "connection-test:run:11111111-1111-4111-8111-111111111111";
    const h = await mount({
      ...working(),
      intents: { [id]: { id, state: "refused", code } },
    });
    expect(h.host.textContent).not.toContain("Ping did not go through");
  },
);
it("sends a refusal it cannot name to Setup, as its words say", async () => {
  const id = "settings:general.update:";
  const h = await mount({
    ...working(),
    intents: { [id]: { id, state: "refused", code: null } },
  });
  const row = [...h.host.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("Review setup before trying again"),
  )!;
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination.area).toBe("setup");
});
it.each([
  ["settings:connector.stop:", "Disconnecting", "setup"],
  ["settings:computer.remove-workspace:app", "Removing a workspace", "setup"],
  ["settings:support.export:", "Exporting the support file", "activity"],
  [
    "deep-test:run:11111111-1111-4111-8111-111111111111",
    "The Full check",
    "activity",
  ],
  [
    "deep-test:status:11111111-1111-4111-8111-111111111111",
    "Reading the Full check results",
    "activity",
  ],
  [
    "deep-test:ack:11111111-1111-4111-8111-111111111111",
    "Confirming the Full check result",
    "activity",
  ],
])("names the refused action of %s", async (id, name, area) => {
  const h = await mount({
    ...working(),
    intents: { [id]: { id, state: "refused", code: null } },
  });
  const row = [...h.host.querySelectorAll("button")].find((button) =>
    button.textContent?.includes(`${name} did not go through.`),
  )!;
  expect(row.textContent).toContain("An action could not finish");
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination.area).toBe(area);
});
it.each([
  null,
  // Any fault reading the key at the start: the key itself is saved.
  "CONNECTOR_CREDENTIAL_STORE_FAILED",
])("says the key is saved when connecting then failed (%s)", async (code) => {
  const id = "settings:connector.save-and-connect:";
  const h = await mount({
    ...working(),
    intents: {
      [id]: {
        id,
        state: "refused",
        code,
        connectorSetup: {
          kind: "connector.save-and-connect",
          operationId: "11111111-1111-4111-8111-111111111111",
          buildId: "a".repeat(64),
          state: "refused",
          stoppedAt: "connect",
          credentials: "saved",
          connection: "refused",
          code,
          externalVerification: "not-proven",
        } as never,
      },
    },
  });
  expect(h.host.textContent).toContain(
    "The key is saved, but Farol did not connect.",
  );
  expect(h.host.textContent).not.toContain("did not go through");
  expect(h.host.textContent).not.toContain("key storage");
});
