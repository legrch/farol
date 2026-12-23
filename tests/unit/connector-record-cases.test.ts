import { readFileSync } from "node:fs";
import { isDeepStrictEqual } from "node:util";
import { describe, expect, it } from "vitest";

import {
  lastVerifiedAttachmentCapturable,
  withLastVerifiedAttachmentKept,
} from "../../apps/desktop/configuration/legacy";
import {
  ProductConfigurationService,
  type ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import {
  defaultSettings,
  invalidateStaleConnectorRuntime,
} from "../../src/apps/desktop/settings/rules";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import { expectGoldenTable } from "../support/golden";

// Golden rows for the connector record rules. The answers come from the current
// desktop owner: the public methods of ProductConfigurationService (admission,
// transform and commit together) over an in-memory store, and the exported pure
// functions where there is no method. modules/computer/domain/connector replays
// the same file. No disk, process, Go core, key store or provider takes part.

type Connector = ProductSettings["connectors"]["secureMcp"];
type Connect = ProductSettings["setup"]["connect"];
type Verification = ProductSettings["setup"]["computer"]["verified"];

/** The settings facts both sides read, in the names the Go rules use. */
type Facts = Readonly<{
  revision: number;
  computer: Readonly<{
    generation: number;
    workspaces: readonly Readonly<{ workspaceId: string }>[];
    verified: Verification;
  }>;
  connector: Connector;
  connect: Connect;
}>;

const NOW = "2026-12-23T10:00:00.000Z";
const EARLIER = "2026-12-22T09:00:00.000Z";
const uuid = "12345678-1234-4234-8234-123456789abc";
const workspaceId = "32345678-1234-4234-8234-123456789abc";
const otherWorkspaceId = "42345678-1234-4234-8234-123456789abc";
const challengeValue = "22345678-1234-4234-8234-123456789abc";
const sha = (character: string) => character.repeat(64);
const RUNTIME = sha("1");
const BUILD = sha("2");
const RECEIPT = sha("3");
// sha256 of challengeValue, as withSecureMcpChallenge computes it.
const CHALLENGE =
  "eb4b9770929a2b4263749867d680da9894e6c27b9c1bef026d09054c721e6c57";

const client = {
  executablePath: "/fixture/bin/tunnel-client",
  executableSha256: sha("a"),
  version: "1.2.3",
  protocol: "openai-tunnel-client/v1",
} as const;
const app = {
  name: "Farol Computer",
  tunnelId: "tunnel-1",
  connectorGeneration: 2,
};

const runtime = (overrides: Record<string, unknown> = {}) => ({
  state: "ready" as const,
  connectorGeneration: 2,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  observedAt: EARLIER,
  ...overrides,
});
const unknownRuntime = () => runtime({ state: "outcome_unknown" });
const challenge = (overrides: Record<string, unknown> = {}) => ({
  value: challengeValue,
  challengeSha256: CHALLENGE,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  preparedAt: EARLIER,
  ...overrides,
});
const attachment = (overrides: Record<string, unknown> = {}) => ({
  tunnelId: "tunnel-1",
  workspaceId: null,
  connectorGeneration: 2,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  challengeSha256: CHALLENGE,
  receiptSha256: RECEIPT,
  verifiedAt: EARLIER,
  ...overrides,
});
const verification = (overrides: Record<string, unknown> = {}) => ({
  profile: "farol",
  configRevision: 2,
  workspaceId: null,
  runtimeGeneration: RUNTIME,
  buildId: BUILD,
  protocol: client.protocol,
  verifiedAt: EARLIER,
  ...overrides,
});
const computerCheck = (overrides: Record<string, unknown> = {}) =>
  verification({ configRevision: 1, workspaceId, ...overrides });

type Change = Readonly<{
  revision?: number;
  computer?: Partial<Facts["computer"]>;
  connector?: Partial<Connector>;
  connect?: Partial<Connect>;
}>;

function facts(base: Facts, ...changes: Change[]): Facts {
  return changes.reduce<Facts>(
    (current, change) => ({
      revision: change.revision ?? current.revision,
      computer: { ...current.computer, ...change.computer },
      connector: { ...current.connector, ...change.connector },
      connect: { ...current.connect, ...change.connect },
    }),
    base,
  );
}

const defaults = defaultSettings(() => uuid);
const empty: Facts = {
  revision: 1,
  computer: { generation: 1, workspaces: [], verified: null },
  connector: defaults.connectors.secureMcp,
  connect: defaults.setup.connect,
};
const configured = facts(empty, {
  revision: 5,
  connector: {
    generation: 2,
    tunnelId: "tunnel-1",
    tunnelClient: { ...client, verifiedAt: EARLIER },
    credential: "stored",
  },
});
const ready = facts(configured, { connector: { runtime: runtime() } });
const challenged = facts(ready, { connector: { challenge: challenge() } });
const attached = facts(ready, {
  connector: {
    attachment: attachment(),
    lastVerifiedAttachment: attachment(),
  },
  connect: {
    visited: true,
    configured: true,
    reachable: "reachable",
    verified: verification(),
    needsAction: null,
  },
});
// The only proof an older profile holds: a live attachment with no copy.
const unkept = facts(attached, {
  connector: { lastVerifiedAttachment: null },
});
const unknownFlag = { connect: { outcomeUnknown: true } };
const unknownProcess: Change = {
  connector: { runtime: unknownRuntime() },
  connect: { outcomeUnknown: true },
};
const pendingApp: Change = {
  connector: { appVerificationPending: true },
  connect: { outcomeUnknown: true },
};
const folders = {
  computer: {
    workspaces: [{ workspaceId }],
    verified: computerCheck(),
  },
};

function product(value: Facts): ProductSettings {
  return ProductSettingsSchema.parse({
    ...defaults,
    revision: value.revision,
    computer: {
      ...defaults.computer,
      generation: value.computer.generation,
      workspaces: value.computer.workspaces.map((workspace, index) => ({
        workspaceId: workspace.workspaceId,
        root: `/fixture/workspaces/${index}`,
        label: `Folder ${index}`,
        access: "read",
        excludedPaths: [],
        rootIdentity: { device: "1", inode: String(index + 2) },
      })),
    },
    connectors: { secureMcp: value.connector },
    setup: {
      ...defaults.setup,
      computer: {
        ...defaults.setup.computer,
        verified: value.computer.verified,
      },
      connect: value.connect,
    },
  });
}

/** The fields that differ, in the shape of the Go Delta. */
function delta(before: ProductSettings, after: ProductSettings) {
  const was = before.connectors.secureMcp as Record<string, unknown>;
  const is = after.connectors.secureMcp as Record<string, unknown>;
  const connector = Object.fromEntries(
    Object.keys({ ...was, ...is })
      .filter((key) => !isDeepStrictEqual(was[key], is[key]))
      .map((key) => [key, is[key]]),
  );
  // A connector rule writes nothing outside these three places.
  expect({
    ...after,
    revision: 0,
    connectors: null,
    setup: { ...after.setup, connect: null },
  }).toEqual({
    ...before,
    revision: 0,
    connectors: null,
    setup: { ...before.setup, connect: null },
  });
  return {
    ...(before.revision === after.revision ? {} : { revision: after.revision }),
    ...(Object.keys(connector).length === 0 ? {} : { connector }),
    ...(isDeepStrictEqual(before.setup.connect, after.setup.connect)
      ? {}
      : { connect: after.setup.connect }),
  };
}

type Answer = Readonly<{ delta: object }> | Readonly<{ refusal: string }>;

type MutationResult = Awaited<
  ReturnType<ProductConfigurationService["updateGeneral"]>
>;

type Internals = {
  current: ProductSettings;
  commit(
    transform: () => ProductSettings,
    fence: object,
    freshTaskSource: boolean,
    provenPending: boolean,
  ): Promise<MutationResult>;
};

function owner(before: ProductSettings) {
  let written: ProductSettings | null = null;
  const store = {
    load: () => Promise.resolve(structuredClone(written ?? before)),
    save: async (
      settings: ProductSettings,
      fence: { beforeWrite?: () => Promise<void> } = {},
    ) => {
      await fence.beforeWrite?.();
      written = structuredClone(ProductSettingsSchema.parse(settings));
    },
  } as unknown as ProductSettingsStore;
  const service = new ProductConfigurationService(store, {
    now: () => NOW,
    id: () => uuid,
  });
  const internals = service as unknown as Internals;
  internals.current = structuredClone(before);
  return {
    service,
    internals,
    answer(result: MutationResult): Answer {
      if (!result.ok) {
        expect(written).toBeNull();
        return { refusal: result.error };
      }
      return { delta: delta(before, written ?? before) };
    },
  };
}

// Each method reads its own fields of a row's input.
type Input = Readonly<{
  credential: "missing" | "stored";
  tunnelId: string;
  generation: number;
  revision?: number;
  runtimeGeneration: string;
  refusal?: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE";
  purpose: "stop" | "update";
  next?: Facts;
  after?: Facts;
  provenPending?: boolean;
}>;

const methods: Record<
  string,
  (
    service: ProductConfigurationService,
    input: Input,
    internals: Internals,
  ) => Promise<MutationResult>
> = {
  selectClient: (service, input) => service.recordSecureMcpTunnelClient(input),
  selectTunnel: (service, input) => service.configureSecureMcpTunnel(input),
  recordCredential: (service, input) =>
    service.recordSecureMcpCredential(input.credential),
  beginCredential: (service) => service.beginSecureMcpCredentialChange(),
  completeCredential: (service, input) =>
    service.completeSecureMcpCredentialChange(
      { tunnelId: input.tunnelId },
      input.generation,
      input.revision,
    ),
  releaseCredential: (service, input) =>
    service.releaseSecureMcpCredentialChange(input as never),
  selectApp: (service, input) => service.selectSecureMcpChatGptApp(input),
  observeRuntime: (service, input) => service.recordSecureMcpRuntime(input),
  prepareChallenge: (service, input) => service.recordSecureMcpChallenge(input),
  attach: (service, input) => service.recordSecureMcpAttachment(input),
  recordPending: (service, input) =>
    service.recordSecureMcpAppPending(input.runtimeGeneration),
  clearPending: (service, input) =>
    service.clearSecureMcpAppPendingBeforeSubmit(input as never),
  publishStop: (service, input) =>
    service.recordSecureMcpStopped(
      input.refusal,
      input.purpose,
      input.revision,
    ),
  apply: (_service, input, owner) =>
    owner.commit(() => product(input.next!), {}, false, input.provenPending!),
};

type Case = Readonly<{
  name: string;
  op: string;
  settings: Facts;
  input: object;
}>;

async function answer(row: Case): Promise<Answer> {
  const before = product(row.settings);
  const input = row.input as Input;
  if (row.op === "invalidate")
    return { delta: delta(before, invalidateStaleConnectorRuntime(before)) };
  if (row.op === "retain") {
    const after = product(input.after!);
    return {
      delta: delta(after, withLastVerifiedAttachmentKept(before, after)),
    };
  }
  const retained = owner(before);
  if (row.op === "capture") {
    // Launch is the only caller: a valid live proof is kept before anything
    // can clear it.
    await retained.service.initialize();
    const snapshot = retained.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("not ready");
    expect(lastVerifiedAttachmentCapturable(snapshot.settings)).toBeNull();
    return { delta: delta(before, snapshot.settings) };
  }
  return retained.answer(
    await methods[row.op]!(retained.service, input, retained.internals),
  );
}

const cases: Case[] = [];
function row(name: string, op: string, settings: Facts, input: object = {}) {
  cases.push({ name, op, settings, input });
}

// Tunnel client, tunnel ID and stored-key record. All three refuse over an
// unknown outcome, even when nothing would change.
row("client: first choice", "selectClient", empty, client);
row("client: replaced under a proof", "selectClient", attached, {
  ...client,
  version: "1.2.4",
});
row("client: replaced path", "selectClient", ready, {
  ...client,
  executablePath: "/fixture/bin/other",
});
row("client: replaced digest", "selectClient", ready, {
  ...client,
  executableSha256: sha("b"),
});
row("client: the saved one", "selectClient", attached, client);
row(
  "client: unknown flag",
  "selectClient",
  facts(configured, unknownFlag),
  client,
);
row(
  "client: unknown process",
  "selectClient",
  facts(ready, unknownProcess),
  client,
);
row(
  "client: unknown process without the flag",
  "selectClient",
  facts(ready, { connector: { runtime: unknownRuntime() } }),
  client,
);
row(
  "client: a pending app check is not an unknown process",
  "selectClient",
  facts(challenged, pendingApp),
  { ...client, version: "1.2.4" },
);
row("tunnel: first ID", "selectTunnel", empty, { tunnelId: "tunnel-1" });
row("tunnel: replaced under a proof", "selectTunnel", attached, {
  tunnelId: "tunnel-2",
});
row("tunnel: the saved ID", "selectTunnel", attached, {
  tunnelId: "tunnel-1",
});
row("tunnel: unknown", "selectTunnel", facts(ready, unknownProcess), {
  tunnelId: "tunnel-2",
});
row("credential: missing", "recordCredential", attached, {
  credential: "missing",
});
row(
  "credential: stored again",
  "recordCredential",
  facts(configured, { connector: { credential: "missing" } }),
  { credential: "stored" },
);
row("credential: unchanged", "recordCredential", attached, {
  credential: "stored",
});
row("credential: unknown", "recordCredential", facts(ready, unknownProcess), {
  credential: "missing",
});

// The credential fence.
row("begin: fences a proven connector", "beginCredential", attached);
row(
  "begin: keeps a recovery and clears an unavailable reason",
  "beginCredential",
  facts(ready, {
    connect: { recovery: "rejoin_agent", unavailable: "FIXTURE_REASON" },
  }),
);
row("begin: unknown flag", "beginCredential", facts(ready, unknownFlag));
row(
  "begin: unknown process without the flag",
  "beginCredential",
  facts(ready, { connector: { runtime: unknownRuntime() } }),
);
row(
  "begin: pending app check",
  "beginCredential",
  facts(challenged, pendingApp),
);

const fenced = facts(configured, {
  revision: 6,
  connector: { generation: 3 },
  connect: {
    reachable: "unknown",
    needsAction: "Inspect the credential change before reconnecting.",
    outcomeUnknown: true,
  },
});
const completion = { tunnelId: "tunnel-2", generation: 3 };
row("complete: exact fence", "completeCredential", fenced, completion);
row("complete: exact revision", "completeCredential", fenced, {
  ...completion,
  revision: 6,
});
row(
  "complete: pending app check keeps the flag",
  "completeCredential",
  facts(fenced, { connector: { appVerificationPending: true } }),
  completion,
);
row("complete: older generation", "completeCredential", fenced, {
  ...completion,
  generation: 2,
});
row("complete: older revision", "completeCredential", fenced, {
  ...completion,
  revision: 5,
});
row("complete: no fence", "completeCredential", configured, {
  tunnelId: "tunnel-2",
  generation: 2,
});
row(
  "complete: unknown process",
  "completeCredential",
  facts(fenced, { connector: { runtime: unknownRuntime() } }),
  completion,
);
const exact = { generation: 3, revision: 6 };
row("release: exact fence", "releaseCredential", fenced, exact);
row(
  "release: missing key stays missing",
  "releaseCredential",
  facts(fenced, { connector: { credential: "missing" } }),
  exact,
);
row("release: older generation", "releaseCredential", fenced, {
  generation: 2,
  revision: 6,
});
row("release: moved revision", "releaseCredential", fenced, {
  generation: 3,
  revision: 5,
});
row(
  "release: pending app check",
  "releaseCredential",
  facts(fenced, { connector: { appVerificationPending: true } }),
  exact,
);
row(
  "release: unknown process",
  "releaseCredential",
  facts(fenced, { connector: { runtime: unknownRuntime() } }),
  exact,
);
row("release: no fence", "releaseCredential", configured, {
  generation: 2,
  revision: 5,
});

// ChatGPT app choice.
row("app: first choice", "selectApp", attached, app);
row(
  "app: another name",
  "selectApp",
  facts(attached, { connector: { chatgptApp: { ...app, name: "Other" } } }),
  app,
);
row(
  "app: same name keeps the proof",
  "selectApp",
  facts(attached, {
    connector: { chatgptApp: { ...app, connectorGeneration: 1 } },
  }),
  app,
);
row(
  "app: exactly the saved choice",
  "selectApp",
  facts(attached, { connector: { chatgptApp: app } }),
  app,
);
row(
  "app: a pending app check stays flagged",
  "selectApp",
  facts(ready, { connector: { appVerificationPending: true } }),
  app,
);
row("app: unknown flag", "selectApp", facts(ready, unknownFlag), app);
row("app: unknown process", "selectApp", facts(ready, unknownProcess), app);
row(
  "app: unknown process without the flag",
  "selectApp",
  facts(ready, { connector: { runtime: unknownRuntime() } }),
  app,
);
row("app: another tunnel", "selectApp", ready, {
  ...app,
  tunnelId: "tunnel-2",
});
row("app: no tunnel", "selectApp", empty, app);
row("app: another generation", "selectApp", ready, {
  ...app,
  connectorGeneration: 1,
});

// Runtime observations.
const observation = {
  state: "ready",
  runtimeGeneration: sha("4"),
  computerGeneration: 1,
  buildId: BUILD,
};
for (const state of ["ready", "unreachable", "outcome_unknown"]) {
  row(`runtime: ${state}`, "observeRuntime", attached, {
    ...observation,
    state,
  });
  row(
    `runtime: ${state} under a pending app check`,
    "observeRuntime",
    facts(challenged, pendingApp),
    { ...observation, state },
  );
  row(
    `runtime: ${state} over an unknown process`,
    "observeRuntime",
    facts(ready, unknownProcess),
    { ...observation, state },
  );
  row(
    `runtime: ${state} under an unknown flag`,
    "observeRuntime",
    facts(configured, unknownFlag),
    { ...observation, state },
  );
}
row("runtime: not configured", "observeRuntime", empty, observation);
row(
  "runtime: key missing",
  "observeRuntime",
  facts(configured, { connector: { credential: "missing" } }),
  observation,
);
row("runtime: other Computer generation", "observeRuntime", configured, {
  ...observation,
  computerGeneration: 2,
});

// Challenge.
const request = {
  challenge: challengeValue,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
};
row("challenge: ready runtime", "prepareChallenge", attached, request);
row(
  "challenge: pending app check",
  "prepareChallenge",
  facts(ready, pendingApp),
  request,
);
row(
  "challenge: unknown flag alone stays",
  "prepareChallenge",
  facts(ready, unknownFlag),
  request,
);
row("challenge: no runtime", "prepareChallenge", configured, request);
row(
  "challenge: unreachable runtime",
  "prepareChallenge",
  facts(configured, {
    connector: { runtime: runtime({ state: "unreachable" }) },
  }),
  request,
);
row(
  "challenge: unknown runtime",
  "prepareChallenge",
  facts(ready, unknownProcess),
  request,
);
row(
  "challenge: stale connector generation",
  "prepareChallenge",
  facts(configured, {
    connector: { runtime: runtime({ connectorGeneration: 1 }) },
  }),
  request,
);
for (const [field, value] of [
  ["runtimeGeneration", sha("9")],
  ["buildId", sha("9")],
  ["computerGeneration", 2],
] as const)
  row(`challenge: other ${field}`, "prepareChallenge", ready, {
    ...request,
    [field]: value,
  });
row(
  "challenge: Computer moved past the runtime",
  "prepareChallenge",
  facts(ready, { computer: { generation: 2 } }),
  request,
);

// Attachment.
const proof = {
  workspaceId: null,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  challengeSha256: CHALLENGE,
  receiptSha256: RECEIPT,
};
row("attach: without folders", "attach", challenged, proof);
row("attach: folder", "attach", facts(challenged, folders), {
  ...proof,
  workspaceId,
});
row(
  "attach: settles a pending app check",
  "attach",
  facts(challenged, pendingApp),
  proof,
);
row(
  "attach: settles an unknown flag",
  "attach",
  facts(challenged, unknownFlag),
  proof,
);
row(
  "attach: unknown runtime",
  "attach",
  facts(challenged, unknownProcess),
  proof,
);
row("attach: no challenge", "attach", ready, proof);
row(
  "attach: no tunnel",
  "attach",
  facts(challenged, { connector: { tunnelId: null } }),
  proof,
);
row(
  "attach: no client",
  "attach",
  facts(challenged, { connector: { tunnelClient: null } }),
  proof,
);
row(
  "attach: unreachable runtime",
  "attach",
  facts(challenged, {
    connector: { runtime: runtime({ state: "unreachable" }) },
  }),
  proof,
);
row(
  "attach: stale connector generation",
  "attach",
  facts(challenged, {
    connector: { runtime: runtime({ connectorGeneration: 1 }) },
  }),
  proof,
);
for (const [field, value] of [
  ["runtimeGeneration", sha("9")],
  ["buildId", sha("9")],
  ["computerGeneration", 2],
  ["challengeSha256", sha("9")],
] as const)
  row(`attach: other ${field}`, "attach", challenged, {
    ...proof,
    [field]: value,
  });
for (const [field, value] of [
  ["runtimeGeneration", sha("9")],
  ["buildId", sha("9")],
  ["computerGeneration", 2],
] as const)
  row(
    `attach: challenge of another ${field}`,
    "attach",
    facts(challenged, {
      connector: { challenge: challenge({ [field]: value }) },
    }),
    proof,
  );
row(
  "attach: Computer moved",
  "attach",
  facts(challenged, { computer: { generation: 2 } }),
  proof,
);
row(
  "attach: no folder while folders exist",
  "attach",
  facts(challenged, folders),
  proof,
);
row("attach: folder while none exists", "attach", challenged, {
  ...proof,
  workspaceId,
});
row("attach: unlisted folder", "attach", facts(challenged, folders), {
  ...proof,
  workspaceId: otherWorkspaceId,
});

// The pending app check.
row("pending: current runtime", "recordPending", challenged, {
  runtimeGeneration: RUNTIME,
});
row(
  "pending: over an unknown flag",
  "recordPending",
  facts(challenged, unknownFlag),
  { runtimeGeneration: RUNTIME },
);
row("pending: other runtime", "recordPending", challenged, {
  runtimeGeneration: sha("9"),
});
row("pending: no runtime", "recordPending", configured, {
  runtimeGeneration: RUNTIME,
});

const sent = facts(challenged, pendingApp);
const expectation = {
  tunnelId: "tunnel-1",
  connectorGeneration: 2,
  computerGeneration: 1,
  runtimeGeneration: RUNTIME,
  challengeSha256: CHALLENGE,
  buildId: BUILD,
  workspaceId: null,
};
row("clear: exact attempt without folders", "clearPending", sent, expectation);
row("clear: exact attempt for a folder", "clearPending", facts(sent, folders), {
  ...expectation,
  workspaceId,
});
row("clear: no unknown flag", "clearPending", challenged, expectation);
for (const [field, value] of [
  ["tunnelId", "tunnel-2"],
  ["connectorGeneration", 1],
  ["computerGeneration", 2],
  ["runtimeGeneration", sha("9")],
  ["challengeSha256", sha("9")],
  ["buildId", sha("9")],
  ["workspaceId", workspaceId],
] as const)
  row(`clear: other ${field}`, "clearPending", sent, {
    ...expectation,
    [field]: value,
  });
row(
  "clear: no tunnel",
  "clearPending",
  facts(sent, { connector: { tunnelId: null } }),
  expectation,
);
row(
  "clear: unreachable runtime",
  "clearPending",
  facts(sent, { connector: { runtime: runtime({ state: "unreachable" }) } }),
  expectation,
);
row(
  "clear: unknown runtime",
  "clearPending",
  facts(sent, { connector: { runtime: unknownRuntime() } }),
  expectation,
);
row(
  "clear: no challenge",
  "clearPending",
  facts(sent, { connector: { challenge: null } }),
  expectation,
);
row(
  "clear: challenge of another runtime",
  "clearPending",
  facts(sent, {
    connector: { challenge: challenge({ runtimeGeneration: sha("9") }) },
  }),
  expectation,
);
row(
  "clear: folders but none named",
  "clearPending",
  facts(sent, folders),
  expectation,
);
for (const [name, verified] of [
  ["unverified folders", null],
  ["a stale folder check", computerCheck({ configRevision: 2 })],
  ["a folder check without a folder", computerCheck({ workspaceId: null })],
  ["another verified folder", computerCheck({ workspaceId: otherWorkspaceId })],
] as const)
  row(
    `clear: ${name}`,
    "clearPending",
    facts(sent, folders, { computer: { verified } }),
    { ...expectation, workspaceId },
  );

// Stopped publication.
const stop = { purpose: "stop" };
const update = { purpose: "update" };
row("stop: withdraws the live records", "publishStop", attached, stop);
row("stop: keeps the only proof", "publishStop", unkept, stop);
row("stop: nothing live", "publishStop", configured, stop);
row(
  "stop: a challenge alone",
  "publishStop",
  facts(configured, {
    connector: { challenge: challenge() },
  }),
  stop,
);
row("stop: unknown process", "publishStop", facts(ready, unknownProcess), stop);
row("stop: unknown flag", "publishStop", facts(ready, unknownFlag), stop);
row(
  "stop: nothing live but unknown",
  "publishStop",
  facts(configured, unknownFlag),
  stop,
);
row("stop: pending app check", "publishStop", sent, stop);
row("stop: expected revision", "publishStop", ready, {
  ...stop,
  revision: 5,
});
row("stop: superseded revision", "publishStop", ready, {
  ...stop,
  revision: 4,
});
row(
  "stop: superseded before unknown",
  "publishStop",
  facts(ready, unknownProcess),
  { ...stop, revision: 4 },
);
row("update: keeps a resume intent", "publishStop", attached, update);
row("update: pending app check", "publishStop", sent, update);
row(
  "update: unreachable runtime is not kept",
  "publishStop",
  facts(configured, {
    connector: { runtime: runtime({ state: "unreachable" }) },
  }),
  update,
);
row(
  "update: stale connector generation",
  "publishStop",
  facts(configured, {
    connector: { runtime: runtime({ connectorGeneration: 1 }) },
  }),
  update,
);
row(
  "update: stale Computer generation",
  "publishStop",
  facts(ready, { computer: { generation: 2 } }),
  update,
);
row(
  "update: unknown process",
  "publishStop",
  facts(ready, unknownProcess),
  update,
);
for (const refusal of [
  "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
  "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
]) {
  row(`stop: ${refusal}`, "publishStop", configured, { ...stop, refusal });
  row(`update: ${refusal}`, "publishStop", ready, { ...update, refusal });
}

// Stale live records.
row("stale: nothing to withdraw", "invalidate", attached);
row(
  "stale: Computer moved",
  "invalidate",
  facts(attached, { computer: { generation: 2 } }),
);
row(
  "stale: connector moved",
  "invalidate",
  facts(attached, { connector: { generation: 3 } }),
);
row(
  "stale: runtime of an older connector",
  "invalidate",
  facts(configured, {
    connector: { runtime: runtime({ connectorGeneration: 1 }) },
  }),
);
row(
  "stale: challenge without a runtime",
  "invalidate",
  facts(configured, { connector: { challenge: challenge() } }),
);
row(
  "stale: challenge of an unreachable runtime",
  "invalidate",
  facts(challenged, {
    connector: { runtime: runtime({ state: "unreachable" }) },
  }),
);
for (const [field, value] of [
  ["runtimeGeneration", sha("9")],
  ["computerGeneration", 2],
  ["buildId", sha("9")],
] as const)
  row(
    `stale: challenge of another ${field}`,
    "invalidate",
    facts(challenged, {
      connector: { challenge: challenge({ [field]: value }) },
    }),
  );
for (const [field, value] of [
  ["connectorGeneration", 1],
  ["runtimeGeneration", sha("9")],
  ["computerGeneration", 2],
  ["buildId", sha("9")],
  ["tunnelId", "tunnel-2"],
] as const)
  row(
    `stale: attachment of another ${field}`,
    "invalidate",
    facts(ready, {
      connector: { attachment: attachment({ [field]: value }) },
    }),
  );
row(
  "stale: attachment of an unreachable runtime",
  "invalidate",
  facts(configured, {
    connector: {
      runtime: runtime({ state: "unreachable" }),
      attachment: attachment(),
    },
  }),
);
row(
  "stale: attachment without a tunnel",
  "invalidate",
  facts(attached, { connector: { tunnelId: null } }),
);
row(
  "stale: unknown flag is carried",
  "invalidate",
  facts(attached, unknownFlag, { computer: { generation: 2 } }),
);
row(
  "stale: pending app check is carried",
  "invalidate",
  facts(attached, {
    computer: { generation: 2 },
    connector: { appVerificationPending: true },
  }),
);

// The kept proof.
row("capture: live proof", "capture", unkept);
row("capture: already kept", "capture", attached);
row("capture: no attachment", "capture", ready);
row(
  "capture: live proof for a folder",
  "capture",
  facts(unkept, {
    computer: { workspaces: [{ workspaceId }] },
    connector: { attachment: attachment({ workspaceId }) },
    connect: { verified: verification({ workspaceId }) },
  }),
);
for (const [name, change] of [
  ["no connect verification", { connect: { verified: null } }],
  [
    "verification of another generation",
    { connect: { verified: verification({ configRevision: 1 }) } },
  ],
  [
    "verification of another folder",
    { connect: { verified: verification({ workspaceId }) } },
  ],
  [
    "verification of another runtime",
    { connect: { verified: verification({ runtimeGeneration: sha("9") }) } },
  ],
  [
    "verification of another build",
    { connect: { verified: verification({ buildId: sha("9") }) } },
  ],
  [
    "attachment of another tunnel",
    { connector: { attachment: attachment({ tunnelId: "tunnel-2" }) } },
  ],
  [
    "attachment of another generation",
    { connector: { attachment: attachment({ connectorGeneration: 1 }) } },
  ],
  [
    "attachment of another runtime",
    { connector: { attachment: attachment({ runtimeGeneration: sha("9") }) } },
  ],
  [
    "attachment of another build",
    { connector: { attachment: attachment({ buildId: sha("9") }) } },
  ],
  [
    "runtime of another Computer generation",
    { connector: { runtime: runtime({ computerGeneration: 2 }) } },
  ],
  ["Computer moved", { computer: { generation: 2 } }],
  ["folders appeared", { computer: { workspaces: [{ workspaceId }] } }],
] as const)
  row(`capture: ${name}`, "capture", facts(unkept, change));

const cleared: Change = { connector: { attachment: null } };
row("retain: a cleared live proof", "retain", unkept, {
  after: facts(unkept, cleared),
});
row("retain: the attachment stays", "retain", unkept, { after: unkept });
row("retain: already kept", "retain", attached, {
  after: facts(attached, cleared),
});
row("retain: another tunnel", "retain", unkept, {
  after: facts(unkept, cleared, { connector: { tunnelId: "tunnel-2" } }),
});
row("retain: another app", "retain", unkept, {
  after: facts(unkept, cleared, { connector: { chatgptApp: app } }),
});
row(
  "retain: the same app",
  "retain",
  facts(unkept, { connector: { chatgptApp: app } }),
  { after: facts(unkept, cleared, { connector: { chatgptApp: app } }) },
);
row("retain: nothing capturable", "retain", ready, {
  after: facts(ready, cleared),
});

// The commit fence: what a write may not erase, whichever rule produced it.
const apply = (next: Facts, provenPending = false) => ({ next, provenPending });
const unknown = facts(ready, unknownProcess);
const flagged = facts(ready, unknownFlag);
row("apply: unchanged", "apply", attached, apply(attached));
row(
  "apply: stale records leave with the write",
  "apply",
  attached,
  apply(facts(attached, { revision: 6, connector: { generation: 3 } })),
);
row(
  "apply: a withdrawal without a revision move is given one",
  "apply",
  attached,
  apply(facts(attached, { connector: { generation: 3 } })),
);
row("apply: a cleared proof is kept", "apply", unkept, {
  next: facts(unkept, { revision: 6, connector: { attachment: null } }),
  provenPending: false,
});
row(
  "apply: an unknown process survives an unrelated write",
  "apply",
  unknown,
  apply(facts(unknown, { revision: 6 })),
);
row(
  "apply: an authority change may not erase an unknown process",
  "apply",
  unknown,
  apply(facts(unknown, { revision: 6, connector: { generation: 3 } })),
);
row(
  "apply: an unknown process may not be replaced",
  "apply",
  unknown,
  apply(facts(unknown, { connector: { runtime: null } }), true),
);
row(
  "apply: an unknown process keeps its flag",
  "apply",
  unknown,
  apply(facts(unknown, { connect: { outcomeUnknown: false } }), true),
);
row(
  "apply: an unknown process without the flag may not be replaced",
  "apply",
  facts(ready, { connector: { runtime: unknownRuntime() } }),
  apply(ready, true),
);
row(
  "apply: a flag holds the runtime",
  "apply",
  flagged,
  apply(facts(flagged, { connector: { runtime: null } }), true),
);
row(
  "apply: a flag needs a proven settlement",
  "apply",
  flagged,
  apply(facts(flagged, { connect: { outcomeUnknown: false } })),
);
row(
  "apply: a proven settlement clears the flag",
  "apply",
  flagged,
  apply(facts(flagged, { connect: { outcomeUnknown: false } }), true),
);
row(
  "apply: a pending app check lets the runtime move",
  "apply",
  sent,
  apply(facts(sent, { connector: { runtime: null, challenge: null } })),
);
row(
  "apply: a pending app check may not be dropped with the runtime",
  "apply",
  sent,
  apply(
    facts(sent, {
      connector: { runtime: null, appVerificationPending: false },
    }),
  ),
);

describe("connector record cases", () => {
  it("answers every row as the current TypeScript owner does", async () => {
    const answered = [];
    for (const each of cases)
      answered.push({ ...each, answer: await answer(each) });
    expectGoldenTable(
      "connector-record-cases",
      "farol.connector-record-cases/1",
      answered,
    );
    // Every code the rules can answer appears in a row.
    expect(
      [
        ...new Set(
          answered.flatMap((each) =>
            "refusal" in each.answer ? [each.answer.refusal] : [],
          ),
        ),
      ].sort(),
    ).toEqual([
      "AUTHORITY_CHANGE_IN_PROGRESS",
      "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
      "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      "SETTINGS_INPUT_INVALID",
    ]);
  });

  // A new refusal in the owner must get a row here and a Go rule.
  it("knows every code the owner's connector rules name", () => {
    const source = (file: string) =>
      readFileSync(new URL(`../../${file}`, import.meta.url), "utf8");
    const product = source("apps/desktop/configuration/product.ts");
    const between = (from: string, to: string) => {
      const start = product.indexOf(from);
      const end = product.indexOf(to, start);
      expect(start).toBeGreaterThan(0);
      expect(end).toBeGreaterThan(start);
      return product.slice(start, end);
    };
    const text = [
      source("apps/desktop/configuration/tunnel.ts"),
      between(
        "async recordSecureMcpTunnelClient",
        "// Sole-writer, one-shot stopped publication",
      ),
      between("async recordSecureMcpStopped", "async addReadonlyWorkspace"),
      between(
        "async recordSecureMcpAppPending",
        "async recordFolderAccessCheck",
      ),
      between("private mutateConnector", "private fenceTaskSource"),
      between("const originalRuntime = before", "let storeCalled"),
    ].join("\n");
    expect(
      [
        ...new Set(
          [...text.matchAll(/"([A-Z]+(?:_[A-Z0-9]+)+)"/gu)].map(
            (match) => match[1],
          ),
        ),
      ].sort(),
    ).toEqual([
      "AUTHORITY_CHANGE_IN_PROGRESS",
      "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
      "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      // Not a refusal: the saved reason of a resumable update drain.
      "CONNECTOR_UPDATE_DRAINED",
      "SETTINGS_INPUT_INVALID",
      // Not a rule: the service holds no document to apply one to.
      "SETTINGS_UNAVAILABLE",
      "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
      "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
    ]);
  });
});
