import { commandAllowed } from "../../apps/desktop/renderer/command/admission/allowed";
import {
  actionFeedback,
  changeRefusal,
} from "../../apps/desktop/renderer/command/feedback/words";
import { describe, expect, it, vi } from "vitest";
import { act } from "react";
import type { Intent } from "../../apps/desktop/renderer/contract/intent";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import type { ProductSettings } from "../../apps/desktop/ipc/configuration/contract";
import { setupStepCheck } from "../../apps/desktop/renderer/pages/setup/gate";
import type { SetupCheckpoint } from "../../apps/desktop/renderer/checkpoint/model";
import {
  buildId,
  change,
  mount,
  published,
  readySettings,
  workspaceId,
} from "./setup-fixture";

const steps: readonly SetupCheckpoint[] = [
  "signin",
  "folders",
  "connection",
  "attachment",
];

it("reports an unavailable bundled helper without asking for a separate installation", async () => {
  const h = await mount({ step: "connection" });
  const snapshot = syntheticSnapshot(
    h.c.getSnapshot(),
    "connection",
    "refused",
  );
  if (snapshot.configuration?.status !== "ready")
    throw new Error("fixture unavailable");
  snapshot.configuration.settings.connectors.secureMcp.tunnelClient = null;
  const id = "settings:connector.discover-client:synthetic";
  const result = setupStepCheck(
    {
      ...snapshot,
      configuration: published(snapshot.configuration.settings),
      intents: {
        [id]: { id, state: "refused", code: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE" },
      },
    },
    "connection",
  );
  expect(result.allowed).toBe(false);
  expect(result.cause).toContain("bundled connection helper");
  expect(result.cause).not.toContain("Install tunnel-client");
  expect(result.action).toEqual({
    kind: "guide",
    label: "Read the installation guide",
    destination: "setup-guide",
  });
});
it("says that a refused step saved nothing", async () => {
  const h = await mount({ step: "connection" });
  const id = "settings:connector.save-and-connect:";
  const snapshot = syntheticSnapshot(
    h.c.getSnapshot(),
    "connection",
    "refused",
  );
  const result = setupStepCheck(
    {
      ...snapshot,
      intents: {
        [id]: { id, state: "refused", code: "SETTINGS_NOT_SAVED" },
      },
    },
    "connection",
  );
  // The earlier check of this step stands, so the refusal is under its action.
  expect(result.actionError?.cause).toBe(
    "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
  );
});
it.each([
  [
    "SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
    "Not saved: Farol stopped the connection for this change, but could not write its settings. Try again, then connect again.",
  ],
  [
    "SETTINGS_NOT_SAVED_KEY_SAVED",
    "Your connection details are saved, but Farol could not record the connection in its settings. Press Connect again.",
  ],
  [
    "SETTINGS_NOT_SAVED_FOLDER_SAVED",
    "The folder is saved, its check is not. Check it again.",
  ],
])(
  "says what had happened before a refused write (%s)",
  async (code, cause) => {
    const h = await mount({ step: "connection" });
    const id = "settings:connector.save-and-connect:";
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "connection",
      "refused",
    );
    const result = setupStepCheck(
      { ...snapshot, intents: { [id]: { id, state: "refused", code } } },
      "connection",
    );
    expect(result.actionError?.cause).toBe(cause);
  },
);
it.each(["start", "repair", "save-and-connect"])(
  "says a refused Connect was not made (%s)",
  async (kind) => {
    const id = `settings:connector.${kind}:`;
    const intent: Intent = {
      id,
      state: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    };
    const said =
      "Not connected: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.";
    const h = await mount({ step: "connection" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "connection",
      "missing",
    );
    expect(
      setupStepCheck({ ...snapshot, intents: { [id]: intent } }, "connection")
        .cause,
    ).toBe(said);
    // The ChatGPT check's gate leaves the connection's commands out; its page
    // shows their answer in these words.
    expect(actionFeedback(intent)).toBe(said);
  },
);
it("keeps the sentence of an access change refused beside another", () => {
  const id = `settings:computer.guide-folder:${workspaceId}`;
  const code = "AUTHORITY_CHANGE_IN_PROGRESS";
  expect(changeRefusal({ id, state: "refused", code })).toBe(
    "Not changed: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.",
  );
});
it("says when a start refused for the number made lately can be tried again", async () => {
  const h = await mount({ step: "connection" });
  // Nothing connected: a start that was refused leaves no check to stand on.
  const snapshot = syntheticSnapshot(
    h.c.getSnapshot(),
    "connection",
    "missing",
  );
  const id = "settings:connector.start:synthetic";
  const result = setupStepCheck(
    {
      ...snapshot,
      intents: {
        [id]: { id, state: "refused", code: "CONNECTOR_START_LIMIT" },
      },
    },
    "connection",
  );
  expect(result.state).toBe("refused");
  expect(result.cause).toContain("Wait up to ten minutes");
  // With the time Go named, rounded up to the minute, it says when.
  const at = Date.UTC(2030, 0, 1, 12, 4, 30);
  const timed = setupStepCheck(
    {
      ...snapshot,
      intents: {
        [id]: {
          id,
          state: "refused",
          code: "CONNECTOR_START_LIMIT",
          retryAtMillis: String(at),
        },
      },
    },
    "connection",
  );
  const shown = new Date(at + 30_000).toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
  expect(timed.cause).toContain(`Connect again at ${shown} or later.`);
});
// Whichever of the two the window holds first.
it.each([
  [
    "settings:connector.save-and-connect:465a9d2b-2080-4324-8d68-190efb462e01",
    "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
  ],
  [
    "settings:connector.start:",
    "The connection started, but its health check did not finish. The connection is not confirmed.",
  ],
])("says the newest of two refusals (%s)", async (newest, cause) => {
  const h = await mount({ step: "connection" });
  const keyed =
    "settings:connector.save-and-connect:465a9d2b-2080-4324-8d68-190efb462e01";
  const started = "settings:connector.start:";
  const snapshot = syntheticSnapshot(
    h.c.getSnapshot(),
    "connection",
    "refused",
  );
  const result = setupStepCheck(
    {
      ...snapshot,
      intents: {
        [keyed]: { id: keyed, state: "refused", code: "SETTINGS_NOT_SAVED" },
        [started]: {
          id: started,
          state: "refused",
          code: "CONNECTOR_POLLING_EXPIRED",
        },
      },
      setupCheckOrder: {
        [keyed]: newest === keyed ? 1002 : 1001,
        [started]: newest === started ? 1002 : 1001,
      },
    },
    "connection",
  );
  expect(result.actionError?.cause ?? result.cause).toBe(cause);
});
it.each([
  [
    "settings:connector.save-and-connect:465a9d2b-2080-4324-8d68-190efb462e01",
    "enter the key again",
  ],
  ["settings:connector.start:", "connect again"],
  ["settings:connector.repair:", "connect again"],
])("says what ends an unfinished stop to %s", async (id, next) => {
  const h = await mount({ step: "connection" });
  const result = setupStepCheck(
    {
      ...syntheticSnapshot(h.c.getSnapshot(), "connection", "refused"),
      intents: {
        [id]: { id, state: "refused", code: "AUTHORITY_STOP_UNFINISHED" },
      },
    },
    "connection",
  );
  expect(result.actionError?.cause ?? result.cause).toBe(
    `Not connected: an earlier change did not finish. Quit Farol, open it again and ${next}. If this stays, export a diagnostic for support.`,
  );
});
// The refusal of an engine that was replaced since, before what the new one says.
describe("an unfinished stop that a later command outlived", () => {
  const start = "settings:connector.start:";
  const keyed =
    "settings:connector.save-and-connect:465a9d2b-2080-4324-8d68-190efb462e01";
  const unfinished = "AUTHORITY_STOP_UNFINISHED";
  type Later = Partial<Intent> & Readonly<{ id: string }>;
  type Order = Readonly<Record<string, number>>;
  const said = async (
    later: Later,
    order: Order,
    step: SetupCheckpoint = "connection",
    earlier = start,
  ) => {
    const h = await mount({ step: "connection" });
    const result = setupStepCheck(
      {
        ...syntheticSnapshot(h.c.getSnapshot(), "connection", "refused"),
        intents: {
          [earlier]: { id: earlier, state: "refused", code: unfinished },
          [later.id]: { state: "refused", code: null, ...later },
        },
        setupCheckOrder: order,
      },
      step,
    );
    return `${result.cause} ${result.actionError?.cause ?? ""}`;
  };
  const newer = (id: string, earlier = start) => ({
    [earlier]: 1001,
    [id]: 1002,
  });
  const old = "an earlier change did not finish";

  it("lets the refusal of the next key speak", async () => {
    const text = await said(
      { id: keyed, code: "CONNECTOR_CREDENTIAL_STORE_FAILED" },
      newer(keyed),
    );
    expect(text).toContain("Farol could not use the key storage on this Mac.");
    expect(text).not.toContain(old);
  });

  it.each([
    ["settings:connector.stop:", start],
    ["settings:connector.repair:", start],
    [keyed, start],
    [start, "settings:connector.stop:"],
  ])("is over once %s was applied after %s", async (id, earlier) => {
    for (const step of ["connection", "folders"] as const)
      expect(
        await said({ id, state: "applied" }, newer(id, earlier), step, earlier),
      ).not.toContain(old);
  });

  it.each<[string, Later, Order]>([
    [
      "an older refusal",
      { id: keyed, code: "CONNECTOR_CREDENTIAL_STORE_FAILED" },
      { [start]: 1002, [keyed]: 1001 },
    ],
    [
      "a refusal of no known order",
      { id: keyed, code: "CONNECTOR_CREDENTIAL_STORE_FAILED" },
      { [keyed]: 1001 },
    ],
    ["the same refusal", { id: keyed, code: unfinished }, newer(keyed)],
    ["an unconfirmed one", { id: keyed, state: "unknown" }, newer(keyed)],
    ["a cancelled one", { id: keyed, cancelled: true }, newer(keyed)],
    [
      "one refused beside another change",
      { id: keyed, code: "AUTHORITY_CHANGE_IN_PROGRESS" },
      newer(keyed),
    ],
    [
      "one refused beside another command",
      { id: keyed, code: "CONNECTOR_ALREADY_RUNNING" },
      newer(keyed),
    ],
  ])("still speaks beside %s", async (_name, later, order) => {
    expect(await said(later, order)).toContain(old);
  });

  it("leaves a change that was not saved before what came later", async () => {
    const id = "settings:connector.start:";
    const h = await mount({ step: "connection" });
    const result = setupStepCheck(
      {
        ...syntheticSnapshot(h.c.getSnapshot(), "connection", "refused"),
        intents: {
          [id]: {
            id,
            state: "refused",
            code: "SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
          },
          [keyed]: {
            id: keyed,
            state: "refused",
            code: "CONNECTOR_CREDENTIAL_STORE_FAILED",
          },
        },
        setupCheckOrder: newer(keyed),
      },
      "connection",
    );
    expect(result.actionError?.cause ?? result.cause).toContain(
      "Not saved: Farol stopped the connection for this change",
    );
  });
});
const states = [
  "success-current",
  "success-stale",
  "unknown",
  "pending",
  "refused",
  "missing",
] as const;
type Case = (typeof states)[number];
type BindingMutation = Readonly<{
  name: string;
  step: SetupCheckpoint;
  expectedState: "missing" | "success" | "stale" | "unknown" | "pending";
  mutate: (
    snapshot: WindowSnapshot,
    settings: ProductSettings,
  ) => WindowSnapshot;
}>;
function expectedAction(state: Case) {
  if (state === "success-current") return null;
  return state === "unknown" || state === "pending"
    ? "Refresh status"
    : "Read the setup guide";
}

function intentId(step: SetupCheckpoint) {
  switch (step) {
    case "signin":
      return "settings:chatgpt.verify:synthetic";
    case "folders":
      return `settings:computer.guide-folder:${workspaceId}`;
    case "connection":
      return "settings:connector.check-health:synthetic";
    case "attachment":
      return "settings:connector.select-chatgpt-app:synthetic";
  }
}

function syntheticSnapshot(
  source: WindowSnapshot,
  step: SetupCheckpoint,
  state: Case,
): WindowSnapshot {
  const settings = readySettings(true);
  const binding = { documentGeneration: 7, sequence: 19 };
  let currentBuildId = buildId;
  let intents: WindowSnapshot["intents"] = {};
  let setupSignInCheck: WindowSnapshot["setupSignInCheck"] = {
    buildId,
    binding,
  };

  if (state === "success-stale") {
    currentBuildId = "4".repeat(64);
  } else if (state === "missing") {
    switch (step) {
      case "signin":
        settings.setup.chatgpt.verified = null;
        settings.setup.chatgpt.reachable = "unreachable";
        setupSignInCheck = null;
        break;
      case "folders":
        settings.computer.workspaces = [];
        settings.setup.computer.verified = null;
        break;
      case "connection":
        settings.setup.computer.verified = null;
        settings.connectors.secureMcp.runtime = null;
        break;
      case "attachment":
        settings.setup.connect.reachable = "unreachable";
        settings.connectors.secureMcp.confirmed = null;
        break;
    }
  } else if (
    state === "unknown" ||
    state === "pending" ||
    state === "refused"
  ) {
    if (step === "attachment") settings.connectors.secureMcp.confirmed = null;
    intents = {
      [intentId(step)]: {
        id: intentId(step),
        state,
        code: null,
      },
    };
  }
  return {
    ...source,
    status: "current",
    runtime: "ready",
    buildId: currentBuildId,
    configuration: published(settings, currentBuildId),
    intents,
    signInObservation: {
      observationId: "synthetic-observation",
      buildId,
      counter: 1,
      pending: false,
      state: "authenticated",
      binding,
    },
    setupSignInCheck,
  };
}

describe("rendered Setup gate", () => {
  it.each(
    steps.flatMap((step) => states.map((state) => [step, state] as const)),
  )(
    "%s renders the %s result and only permits a current confirmed success",
    async (step, state) => {
      const h = await mount({ step });
      const snapshot = syntheticSnapshot(h.c.getSnapshot(), step, state);
      const facade = new Proxy(h.c, {
        get(target, property) {
          if (property === "getSnapshot") return () => snapshot;
          const value = Reflect.get(target, property, target) as unknown;
          return typeof value === "function" ? value.bind(target) : value;
        },
      }) as unknown as RendererFacade;

      await h.renderSetup(snapshot, facade);

      // The app's page always offers its test until ChatGPT has called.
      if (step === "attachment" && state !== "success-current")
        expect(h.button("Start using Farol")).toBeUndefined();
      else {
        const advance = h.button(
          step === "attachment" ? "Start using Farol" : "Continue",
        );
        expect(advance).toBeTruthy();
        expect(advance!.disabled).toBe(state !== "success-current");
      }

      const status = h.host.querySelector<HTMLElement>(".setup-gate-status");
      const expected = setupStepCheck(
        snapshot,
        step,
        state === "success-stale",
      );
      const resultState =
        state === "success-current"
          ? "success"
          : state === "success-stale"
            ? "stale"
            : state;
      if (state === "success-current") {
        expect(status?.dataset.resultState).toBe(resultState);
        expect(status?.textContent).toContain(expected.cause);
        expect(status?.querySelectorAll("button")).toHaveLength(0);
      } else {
        expect(status?.dataset.resultState).toBe(resultState);
        const unrun = step === "attachment" && state === "missing";
        expect(status?.textContent).toContain(
          unrun ? "Add the app above, then send the test." : expected.cause,
        );
        expect(status?.querySelectorAll("button")).toHaveLength(unrun ? 0 : 1);
        expect(status?.querySelector("button")?.textContent?.trim()).toBe(
          unrun ? undefined : expectedAction(state),
        );
      }
    },
  );

  const nonConfirmingIds: Record<
    Exclude<SetupCheckpoint, "attachment">,
    string
  > = {
    signin: "settings:chatgpt.open-sign-in:",
    folders: `settings:computer.remove-workspace:${workspaceId}`,
    connection: "settings:connector.stop:",
  };
  const afterCheckCases = [
    { name: "refused action", state: "refused", expected: "success" },
    { name: "refused check", state: "refused", expected: "refused" },
    { name: "unknown action", state: "unknown", expected: "unknown" },
    { name: "pending action", state: "pending", expected: "pending" },
    {
      name: "unconfirmed write refusal",
      state: "refused",
      expected: "unknown",
      code: "SETTINGS_WRITE_FAILED",
    },
  ] as const;
  it.each(
    // The app's page has no check of its own: ChatGPT's call is what it reads.
    (["signin", "folders", "connection"] as const).flatMap((step) =>
      afterCheckCases.map((testCase) => ({ step, ...testCase })),
    ),
  )("$step handles a newer $name after a confirmed check", async (testCase) => {
    const { step, name, state, expected } = testCase;
    const h = await mount({ step });
    const confirmation = intentId(step);
    const id = name === "refused check" ? confirmation : nonConfirmingIds[step];
    const snapshot: WindowSnapshot = {
      ...syntheticSnapshot(h.c.getSnapshot(), step, "success-current"),
      intents: {
        [confirmation]: { id: confirmation, state: "applied", code: null },
        [id]: {
          id,
          state,
          code: "code" in testCase ? testCase.code : null,
        },
      },
      setupCheckOrder: { [confirmation]: 1, [id]: 2 },
    };
    const facade = new Proxy(h.c, {
      get(target, property) {
        if (property === "getSnapshot") return () => snapshot;
        const value = Reflect.get(target, property, target) as unknown;
        return typeof value === "function" ? value.bind(target) : value;
      },
    }) as unknown as RendererFacade;
    await h.renderSetup(snapshot, facade);

    expect(h.button("Continue")?.disabled).toBe(expected !== "success");
    const status = h.host.querySelector<HTMLElement>(".setup-gate-status");
    expect(status?.dataset.resultState).toBe(expected);
    const error = h.host.querySelector<HTMLElement>(".setup-action-error");
    if (expected === "success") {
      expect(status?.textContent).toContain(
        setupStepCheck(snapshot, step).cause,
      );
      expect(status?.querySelectorAll("button")).toHaveLength(0);
      expect(error?.textContent).toContain(
        "The action could not be completed.",
      );
      expect(error?.querySelectorAll("button")).toHaveLength(1);
      expect(error?.querySelector("button")?.textContent?.trim()).toBe(
        "Read the setup guide",
      );
      await h.click("Read the setup guide");
      expect(vi.mocked(h.f.api.configure).mock.calls.at(-1)?.[0]).toEqual({
        kind: "onboarding.open-help",
        destination: "setup-guide",
      });
    } else {
      expect(error).toBeNull();
      expect(status?.querySelectorAll("button")).toHaveLength(1);
      if (expected === "unknown" || expected === "pending") {
        const effects = () =>
          vi
            .mocked(h.f.api.configure)
            .mock.calls.filter(
              ([command]) => command.kind !== "chatgpt.observe-sign-in",
            );
        const submissions = effects().length;
        await h.click("Refresh status");
        expect(effects()).toHaveLength(submissions);
        await h.remount(snapshot, facade);
        expect(h.button("Continue")?.disabled).toBe(true);
        expect(
          h.host.querySelector<HTMLElement>(".setup-gate-status")?.dataset
            .resultState,
        ).toBe(expected);
        expect(effects()).toHaveLength(submissions);
      }
    }
  });

  it("keeps the confirmed connection and action error after Disconnect is refused", async () => {
    const h = await mount({ step: "connection" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "connection",
      "success-current",
    );
    const configure = vi.fn<RendererFacade["configure"]>(
      async (_command, id) => ({ id, state: "refused", code: null }),
    );
    const facade = new Proxy(h.c, {
      get(target, property) {
        if (property === "getSnapshot") return () => snapshot;
        if (property === "configure") return configure;
        const value = Reflect.get(target, property, target) as unknown;
        return typeof value === "function" ? value.bind(target) : value;
      },
    }) as unknown as RendererFacade;
    await h.renderSetup(snapshot, facade);
    await h.click("Disconnect");
    expect(configure).toHaveBeenCalledExactlyOnceWith(
      { kind: "connector.stop" },
      "settings:connector.stop:",
    );
    expect(h.button("Continue")?.disabled).toBe(false);
    expect(h.host.textContent).toContain("✓ Connected");
    expect(
      h.host.querySelector(".setup-action-error")?.querySelectorAll("button"),
    ).toHaveLength(1);
    // One refusal, one alert, and it stays the refusal's after a new render.
    const role = (name: string) =>
      h.host.querySelector(name)?.getAttribute("role");
    for (let render = 0; render < 2; render++) {
      expect(role(".setup-gate-status")).toBe("status");
      expect(role(".setup-action-error")).toBe("alert");
      await h.renderSetup({ ...snapshot }, facade);
    }
    await h.remount(snapshot, facade);
    expect(h.button("Continue")?.disabled).toBe(false);
    expect(h.host.textContent).toContain("✓ Connected");
    expect(h.host.querySelector(".setup-action-error")?.textContent).toContain(
      "The action could not be completed.",
    );
    expect(configure).toHaveBeenCalledTimes(1);
  });

  it.each(["refused", "unknown"] as const)(
    "a newer confirmed check supersedes an old %s only when its outcome is known",
    async (state) => {
      const h = await mount({ step: "connection" });
      const original = syntheticSnapshot(
        h.c.getSnapshot(),
        "connection",
        "success-current",
      );
      const old = "settings:connector.save-and-connect:old-attempt";
      const health = "settings:connector.check-health:";
      const snapshot: WindowSnapshot = {
        ...original,
        intents: {
          [old]: { id: old, state, code: null },
          [health]: { id: health, state: "applied", code: null },
        },
        setupCheckOrder: { [old]: 1, [health]: 2 },
      };
      const facade = new Proxy(h.c, {
        get(target, property) {
          if (property === "getSnapshot") return () => snapshot;
          const value = Reflect.get(target, property, target) as unknown;
          return typeof value === "function" ? value.bind(target) : value;
        },
      }) as unknown as RendererFacade;
      await h.renderSetup(snapshot, facade);
      expect(h.button("Continue")?.disabled).toBe(state === "unknown");
      expect(
        h.host.querySelector<HTMLElement>(".setup-gate-status")?.dataset
          .resultState,
      ).toBe(state === "unknown" ? "unknown" : "success");
    },
  );

  const bindingMutations: readonly BindingMutation[] = [
    {
      name: "sign-in rejects a changed document generation",
      step: "signin",
      expectedState: "stale",
      mutate: (snapshot) => ({
        ...snapshot,
        signInObservation: {
          ...snapshot.signInObservation!,
          binding: { documentGeneration: 8, sequence: 20 },
        },
      }),
    },
    {
      name: "sign-in accepts a newer sequence in the same document",
      step: "signin",
      expectedState: "success",
      mutate: (snapshot) => ({
        ...snapshot,
        signInObservation: {
          ...snapshot.signInObservation!,
          binding: { documentGeneration: 7, sequence: 20 },
        },
      }),
    },
    {
      name: "sign-in blocks a missing observation",
      step: "signin",
      expectedState: "stale",
      mutate: (snapshot) => ({ ...snapshot, signInObservation: null }),
    },
    {
      name: "sign-in needs a new status read after an inconclusive observation",
      step: "signin",
      expectedState: "missing",
      mutate: (snapshot) => ({
        ...snapshot,
        signInObservation: {
          ...snapshot.signInObservation!,
          state: "unknown",
          binding: null,
        },
      }),
    },
    {
      name: "sign-in blocks a pending observation",
      step: "signin",
      expectedState: "pending",
      mutate: (snapshot) => ({
        ...snapshot,
        signInObservation: {
          ...snapshot.signInObservation!,
          pending: true,
        },
      }),
    },
    {
      name: "workspaces require accessCheck for every current grant",
      step: "folders",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        const { accessCheck: _oldCheck, ...workspace } =
          settings.computer.workspaces[0]!;
        settings.computer.workspaces.push({
          ...workspace,
          workspaceId: "44444444-4444-4444-8444-444444444444",
          root: "/approved/second-project",
          label: "Second project",
        });
        return _snapshot;
      },
    },
    {
      name: "changed workspace access invalidates the computer generation",
      step: "folders",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.computer.workspaces[0]!.access = "write";
        settings.computer.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "connection rejects a changed connector generation",
      step: "connection",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "connection rejects a changed tunnel ID at a new generation",
      step: "connection",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.tunnelId = "changed-tunnel-id";
        settings.connectors.secureMcp.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "connection rejects a key replacement at a new generation",
      step: "connection",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "connection rejects a changed tunnel helper at a new generation",
      step: "connection",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.tunnelClient!.version = "2.0.0";
        settings.connectors.secureMcp.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "connection rejects a missing credential",
      step: "connection",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.credential = "missing";
        settings.connectors.secureMcp.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "connection rejects a missing tunnel helper",
      step: "connection",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.tunnelClient = null;
        settings.connectors.secureMcp.generation += 1;
        return _snapshot;
      },
    },
    {
      name: "attachment rejects a saved app-name change after its old proof is withdrawn",
      step: "attachment",
      expectedState: "missing",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.chatgptApp!.name = "Other";
        // The configuration service withdraws these proofs when it saves a new
        // name. A valid different name alone is no longer a stale binding.
        settings.connectors.secureMcp.confirmed = null;
        return _snapshot;
      },
    },
    {
      name: "attachment rejects a changed selected app tunnel",
      step: "attachment",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.chatgptApp!.tunnelId = "other-tunnel";
        return _snapshot;
      },
    },
    {
      name: "attachment rejects a changed selected app generation",
      step: "attachment",
      expectedState: "stale",
      mutate: (_snapshot, settings) => {
        settings.connectors.secureMcp.chatgptApp!.connectorGeneration += 1;
        return _snapshot;
      },
    },
  ];

  it.each(bindingMutations)(
    "$name",
    async ({ step, expectedState, mutate }) => {
      const h = await mount({ step });
      const snapshot = syntheticSnapshot(
        h.c.getSnapshot(),
        step,
        "success-current",
      );
      const configuration = snapshot.configuration;
      if (configuration?.status !== "ready")
        throw new Error("fixture not ready");
      const changed = mutate(snapshot, configuration.settings);
      const mutated = {
        ...changed,
        configuration: published(
          configuration.settings,
          changed.buildId ?? buildId,
        ),
      };
      const facade = new Proxy(h.c, {
        get(target, property) {
          if (property === "getSnapshot") return () => mutated;
          const current = Reflect.get(target, property, target) as unknown;
          return typeof current === "function" ? current.bind(target) : current;
        },
      }) as unknown as RendererFacade;
      await h.renderSetup(mutated, facade);

      const allowed = expectedState === "success";
      if (step !== "attachment")
        expect(h.button("Continue")?.disabled).toBe(!allowed);
      else expect(!!h.button("Start using Farol")).toBe(allowed);
      expect(
        h.host.querySelector<HTMLElement>(".setup-gate-status")?.dataset
          .resultState,
      ).toBe(expectedState);
    },
  );

  it("requires all four current checks before attachment can finish Setup", async () => {
    const h = await mount({ step: "attachment" });
    const snapshot = syntheticSnapshot(h.c.getSnapshot(), "signin", "missing");
    const facade = new Proxy(h.c, {
      get(target, property) {
        if (property === "getSnapshot") return () => snapshot;
        const value = Reflect.get(target, property, target) as unknown;
        return typeof value === "function" ? value.bind(target) : value;
      },
    }) as unknown as RendererFacade;
    await h.renderSetup(snapshot, facade);
    expect(setupStepCheck(snapshot, "attachment").allowed).toBe(true);
    expect(h.button("Test in ChatGPT")?.disabled).toBe(true);
  });

  it("refreshing an unknown result does not resubmit its original check", async () => {
    const h = await mount({ step: "connection" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "connection",
      "unknown",
    );
    const facade = new Proxy(h.c, {
      get(target, property) {
        if (property === "getSnapshot") return () => snapshot;
        const current = Reflect.get(target, property, target) as unknown;
        return typeof current === "function" ? current.bind(target) : current;
      },
    }) as unknown as RendererFacade;
    await h.renderSetup(snapshot, facade);
    const submissions = vi.mocked(h.f.api.configure).mock.calls.length;
    await h.click("Refresh status");
    expect(vi.mocked(h.f.api.configure)).toHaveBeenCalledTimes(submissions);
  });

  it("retains a thrown connection check as unknown across remount without retry", async () => {
    const h = await mount({ step: "connection", value: readySettings(true) });
    const base = syntheticSnapshot(
      h.c.getSnapshot(),
      "connection",
      "success-current",
    );
    const snapshot: WindowSnapshot = {
      ...base,
      intents: {
        "settings:connector.check-health:": {
          id: "settings:connector.check-health:",
          state: "refused",
          code: "CONNECTOR_POLLING_EXPIRED",
        },
      },
    };
    let healthAttempts = 0;
    let markAttempted!: () => void;
    const attempted = new Promise<void>((resolve) => {
      markAttempted = resolve;
    });
    const configure: RendererFacade["configure"] = async (
      command,
      intention,
    ) => {
      if (
        command.kind === "connector.save-and-connect" &&
        !command.runtimeKey
      ) {
        healthAttempts++;
        markAttempted();
        throw new Error("synthetic adapter loss");
      }
      return h.c.configure(command, intention);
    };
    const facade = new Proxy(h.c, {
      get(target, property) {
        if (property === "getSnapshot") return () => snapshot;
        if (property === "configure") return configure;
        const current = Reflect.get(target, property, target) as unknown;
        return typeof current === "function" ? current.bind(target) : current;
      },
    }) as unknown as RendererFacade;
    await h.renderSetup(snapshot, facade);
    expect(h.button("Connect")?.disabled).toBe(false);
    await h.click("Connect");
    await act(async () => {
      await attempted;
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(healthAttempts).toBe(1);
    expect(
      h.host.querySelector<HTMLElement>(".setup-gate-status")?.dataset
        .resultState,
    ).toBe("unknown");
    expect(h.button("Continue")?.disabled).toBe(true);

    await h.remount(snapshot, facade);
    expect(
      h.host.querySelector<HTMLElement>(".setup-gate-status")?.dataset
        .resultState,
    ).toBe("unknown");
    expect(h.button("Continue")?.disabled).toBe(true);
    expect(h.button("Connect")?.disabled).toBe(true);
    expect(healthAttempts).toBe(1);
  });

  it.each([
    ["Tunnel ID", "synthetic-tunnel-draft"],
    ["Key", "synthetic-key-draft"],
  ])(
    "marks a changed %s draft stale until connection is checked",
    async (label, value) => {
      const h = await mount({ step: "connection" });
      const snapshot = syntheticSnapshot(
        h.c.getSnapshot(),
        "connection",
        "success-current",
      );
      const facade = new Proxy(h.c, {
        get(target, property) {
          if (property === "getSnapshot") return () => snapshot;
          const current = Reflect.get(target, property, target) as unknown;
          return typeof current === "function" ? current.bind(target) : current;
        },
      }) as unknown as RendererFacade;
      await h.renderSetup(snapshot, facade);
      const input = [
        ...h.host.querySelectorAll<HTMLInputElement>("input"),
      ].find((item) =>
        item.closest("label")?.textContent?.trim().startsWith(label),
      );
      expect(input).toBeTruthy();
      await change(input!, value);
      const status = h.host.querySelector<HTMLElement>(".setup-gate-status");
      expect(status?.dataset.resultState).toBe("stale");
      expect(status?.textContent).toContain(
        setupStepCheck(snapshot, "connection", true).cause,
      );
      expect(status?.querySelectorAll("button")).toHaveLength(1);
      expect(status?.querySelector("button")?.textContent?.trim()).toBe(
        "Read the setup guide",
      );
      expect(h.button("Continue")?.disabled).toBe(true);
    },
  );
});

it("keeps an unknown Ping separate from settings admission", async () => {
  const h = await mount({ step: "attachment" });
  const snapshot = syntheticSnapshot(
    h.c.getSnapshot(),
    "attachment",
    "success-current",
  );
  const id = `connection-test:run:${crypto.randomUUID()}`;
  const previous = {
    id,
    state: "unknown" as const,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  };
  const withUnknown = { ...snapshot, intents: { [id]: previous } };
  expect(commandAllowed(withUnknown, "setup.progress")).toBe(true);
  expect(withUnknown.intents[id]).toBe(previous);
  const malformed = "connection-test:run:not-an-id";
  expect(
    commandAllowed(
      {
        ...snapshot,
        intents: { [malformed]: { ...previous, id: malformed } },
      },
      "setup.progress",
    ),
  ).toBe(false);
});

describe("workspace identity refusal takes precedence over stale green UI", () => {
  it.each(["", ":withdrawal"])(
    "a guide%s blocks stale success and explains the bounded owner action",
    async (suffix) => {
      const h = await mount({ step: "folders" });
      const snapshot = syntheticSnapshot(
        h.c.getSnapshot(),
        "folders",
        "success-current",
      );
      const id = `settings:computer.guide-folder:${workspaceId}${suffix}`;
      const result = setupStepCheck(
        {
          ...snapshot,
          intents: {
            [id]: { id, state: "refused", code: "WORKSPACE_ROOT_CHANGED" },
          },
        },
        "folders",
      );
      expect(result.state).toBe("refused");
      expect(result.allowed).toBe(false);
      expect(result.cause).toContain("folder or its saved settings changed");
      expect(result.cause).not.toContain("device number");
      expect(result.action).toEqual({
        kind: "guide",
        label: "Review workspace approval",
        destination: "setup-guide",
      });
    },
  );

  it("an unrelated, newer successful folder verification cannot clear the refusal", async () => {
    const h = await mount({ step: "folders" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "folders",
      "success-current",
    );
    const id = `settings:computer.guide-folder:${workspaceId}:withdrawal`;
    const other = "settings:computer.guide-folder:other-workspace";
    const result = setupStepCheck(
      {
        ...snapshot,
        intents: {
          [id]: { id, state: "refused", code: "WORKSPACE_ROOT_CHANGED" },
          [other]: { id: other, state: "applied", code: null },
        },
        setupCheckOrder: { [id]: 1, [other]: 2 },
      },
      "folders",
    );
    expect(result.state).toBe("refused");
    expect(result.allowed).toBe(false);
    expect(result.cause).toContain("Open Settings, check the folder");
  });

  it("missing event order cannot clear root refusal on the same workspace", async () => {
    const h = await mount({ step: "folders" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "folders",
      "success-current",
    );
    const id = `settings:computer.guide-folder:${workspaceId}:withdrawal`;
    const success = `settings:computer.guide-folder:${workspaceId}`;
    const result = setupStepCheck(
      {
        ...snapshot,
        intents: {
          [id]: { id, state: "refused", code: "WORKSPACE_ROOT_CHANGED" },
          [success]: { id: success, state: "applied", code: null },
        },
      },
      "folders",
    );
    expect(result.state).toBe("refused");
    expect(result.allowed).toBe(false);
  });

  it.each(["unknown", "pending"] as const)(
    "%s remains stronger than root-change recovery advice",
    async (state) => {
      const h = await mount({ step: "folders" });
      const snapshot = syntheticSnapshot(
        h.c.getSnapshot(),
        "folders",
        "success-current",
      );
      const id = `settings:computer.guide-folder:${workspaceId}:withdrawal`;
      const unrelatedId = "settings:computer.guide-folder:unsettled";
      const result = setupStepCheck(
        {
          ...snapshot,
          intents: {
            [id]: { id, state: "refused", code: "WORKSPACE_ROOT_CHANGED" },
            [unrelatedId]: { id: unrelatedId, state, code: null },
          },
        },
        "folders",
      );
      expect(result.state).toBe(state);
      expect(result.allowed).toBe(false);
      expect(result.action).toEqual({
        kind: "refresh",
        label: "Refresh status",
      });
    },
  );
});

describe("a refused workspace check names its reason", () => {
  it.each([
    ["WORKSPACE_NOT_FOUND", "no longer exists or was moved. Remove it"],
    ["WORKSPACE_PATH_REFUSED", "may belong to another user of this Mac"],
    ["WORKSPACE_READ_FAILED", "Farol could not check this workspace"],
    ["SETTINGS_UNAVAILABLE", "Farol could not use its settings just now"],
    ["WORKSPACE_PATH_EXCLUDED", "This path is excluded from the folder"],
  ])("%s", async (code, text) => {
    const h = await mount({ step: "folders" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "folders",
      "success-current",
    );
    const id = `settings:computer.guide-folder:${workspaceId}`;
    const result = setupStepCheck(
      { ...snapshot, intents: { [id]: { id, state: "refused", code } } },
      "folders",
    );
    expect(result.state).toBe("refused");
    expect(result.cause).toContain(text);
  });
});

describe("an add that found the folder list full says so", () => {
  it.each([
    ["success-current", "success"],
    ["success-stale", "refused"],
  ] as const)("over folders %s", async (base, state) => {
    const h = await mount({ step: "folders" });
    const snapshot = syntheticSnapshot(h.c.getSnapshot(), "folders", base);
    const id = "settings:computer.add-workspace:";
    const result = setupStepCheck(
      {
        ...snapshot,
        ...(base === "success-current"
          ? { configuration: published(readySettings(true)) }
          : {}),
        intents: {
          [id]: {
            id,
            state: "refused",
            code: "WORKSPACE_LIMIT_REACHED",
            addLimit: 39,
          },
        },
      },
      "folders",
      base === "success-stale",
    );
    expect(result.state).toBe(state);
    expect(result.actionError?.cause ?? result.cause).toBe(
      "Farol can hold 39 folders. Remove one first.",
    );
  });
});

describe("a saved caveat and what came after it", () => {
  const remove = `settings:computer.remove-workspace:${workspaceId}`;
  const add = "settings:computer.add-workspace:";
  const stop = "settings:connector.stop:";
  const unstopped =
    "Saved. Farol could not confirm that the connection stopped. Quit Farol and open it again.";
  const held =
    "Saved. Farol stopped serving the earlier access but could not record that.";
  type Row = readonly [
    id: string,
    state: "applied" | "refused" | "unknown",
    code: string | null,
  ];
  const saved: Row = [remove, "applied", "CONNECTOR_STOP_UNCONFIRMED"];
  const refused: Row = [add, "refused", "WORKSPACE_LIMIT_REACHED"];
  const stopped: Row = [stop, "applied", null];
  // What the folders step says of these, in the order they were answered.
  async function said(...rows: readonly Row[]) {
    const h = await mount({ step: "folders" });
    const snapshot = syntheticSnapshot(
      h.c.getSnapshot(),
      "folders",
      "success-current",
    );
    const result = setupStepCheck(
      {
        ...snapshot,
        intents: Object.fromEntries(
          rows.map(([id, state, code]) => [id, { id, state, code }]),
        ),
        setupCheckOrder: Object.fromEntries(
          rows.map(([id], at) => [id, at + 1]),
        ),
      },
      "folders",
    );
    return result.actionError?.cause ?? result.cause;
  }

  it("says a later refusal, and the caveat over an earlier one", async () => {
    const alone = await said(refused);
    expect(alone).not.toBe(unstopped);
    expect(await said(saved, refused)).toBe(alone);
    expect(await said(refused, saved)).toBe(unstopped);
  });

  it("drops an unconfirmed stop that a later Stop answered, not an earlier", async () => {
    expect(await said(saved, stopped)).not.toBe(unstopped);
    expect(await said(stopped, saved)).toBe(unstopped);
  });

  it("says that a restart may give the access back until the settings are kept", async () => {
    const lost: Row = [
      remove,
      "unknown",
      "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
    ];
    const kept: Row = ["settings:computer.keep-settings:", "applied", null];
    const restart = "a restart of Farol may give back the access you took away";
    expect(await said(lost)).toContain(restart);
    expect(await said(kept, lost)).toContain(restart);
    expect(await said(lost, kept)).not.toContain(restart);
    // A narrowing that a Stop of unknown end kept from being made says it too.
    const narrowed: Row = [
      `settings:computer.guide-folder:${workspaceId}`,
      "unknown",
      "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
    ];
    expect(await said(narrowed)).toContain(restart);
  });

  it("says the newest of two caveats", async () => {
    const before: Row = [
      `settings:computer.guide-folder:${workspaceId}`,
      "applied",
      "SETTINGS_SAVED_ACCESS_HELD",
    ];
    expect(await said(before, saved)).toBe(unstopped);
    expect(await said(saved, before)).toContain(held);
    // A Stop answers the unconfirmed stop and no access that is still held.
    expect(await said(before, saved, stopped)).toContain(held);
  });
});
