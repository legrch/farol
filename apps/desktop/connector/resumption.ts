import type {
  ProductConfigurationSnapshot,
  ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import { z } from "zod";
import {
  settingsCommand,
  settingsFacts,
  type SettingsRules,
} from "../configuration/policy";

/** Restore a confirmed, same-session update drain only after admission releases.
 * This never retries a task, a refused start, or an unknown stop/helper effect.
 * The normal connector start still checks the selected executable and grants.
 */
export function createUpdateAbortConnectorRecovery(
  ports: Readonly<{
    before: ProductConfigurationSnapshot;
    wasRunning: boolean;
    current(): ProductConfigurationSnapshot | null;
    releaseAdmission(): Promise<void>;
    resumeConnector(): Promise<void>;
  }>,
): Readonly<{
  recordDrained(snapshot: ProductConfigurationSnapshot): void;
  release(): Promise<void>;
}> {
  let drained: ProductConfigurationSnapshot | null = null;
  let releasing: Promise<void> | null = null;
  return {
    recordDrained(snapshot) {
      if (
        !ports.wasRunning ||
        ports.before.status !== "ready" ||
        snapshot.status !== "ready"
      )
        return;
      const before = ports.before.settings;
      const stopped = snapshot.settings;
      const prior = before.connectors.secureMcp.runtime;
      const runtime = stopped.connectors.secureMcp.runtime;
      if (
        prior?.state === "ready" &&
        prior.connectorGeneration === before.connectors.secureMcp.generation &&
        prior.computerGeneration === before.computer.generation &&
        !before.setup.connect.outcomeUnknown &&
        !before.setup.computer.outcomeUnknown &&
        before.computer.pendingEdit === null &&
        stopped.revision === before.revision + 1 &&
        stopped.setup.connect.unavailable === "CONNECTOR_UPDATE_DRAINED" &&
        runtime?.state === "unreachable" &&
        runtime.runtimeGeneration === prior.runtimeGeneration &&
        runtime.buildId === prior.buildId &&
        runtime.connectorGeneration === prior.connectorGeneration &&
        runtime.computerGeneration === prior.computerGeneration
      )
        drained = snapshot;
    },
    release: () =>
      (releasing ??= (async () => {
        await ports.releaseAdmission();
        const current = ports.current();
        if (drained?.status !== "ready" || current?.status !== "ready") return;
        const expected = drained.settings;
        const settings = current.settings;
        const runtime = settings.connectors.secureMcp.runtime;
        if (
          settings.revision === expected.revision &&
          settings.setup.connect.unavailable === "CONNECTOR_UPDATE_DRAINED" &&
          !settings.setup.connect.outcomeUnknown &&
          !settings.setup.computer.outcomeUnknown &&
          runtime?.state === "unreachable" &&
          runtime.runtimeGeneration ===
            expected.connectors.secureMcp.runtime?.runtimeGeneration &&
          runtime.connectorGeneration ===
            settings.connectors.secureMcp.generation &&
          runtime.computerGeneration === settings.computer.generation
        )
          await ports.resumeConnector();
      })()),
  };
}

/** A runtime Farol drained itself: unreachable, holding no proof, owed back. */
export function drainedRuntime(settings: ProductSettings): boolean {
  return (
    settings.connectors.secureMcp.runtime?.state === "unreachable" &&
    settings.setup.connect.unavailable === "CONNECTOR_UPDATE_DRAINED"
  );
}

// Whether a running connector could be given back: a previously ready or drained
// route with its saved selection intact.
export function connectorResumable(settings: ProductSettings): boolean {
  const connector = settings.connectors.secureMcp;
  return (
    settings.nativeHosts.taskRoute === null &&
    settings.computer.pendingEdit === null &&
    connector.credential === "stored" &&
    connector.tunnelId !== null &&
    connector.tunnelClient !== null &&
    (connector.runtime?.state === "ready" || drainedRuntime(settings)) &&
    connector.runtime?.connectorGeneration === connector.generation &&
    connector.runtime.computerGeneration === settings.computer.generation &&
    !connectorRuntimeUncertain(settings)
  );
}

/** What one launch knows about resuming the saved connection. */
export type ResumeLaunch = Readonly<{
  environment: "dev" | "preview" | "owner-preview";
  buildEnvironment: "dev" | "preview" | "owner-preview";
  previousRunClean: boolean;
  buildId: string;
  snapshot: ProductConfigurationSnapshot;
  /** Set once the marked folder has passed its check in this resume. */
  checked?: Readonly<{ restore: boolean }>;
}>;

const answered = z.strictObject({
  resume: z.boolean(),
  order: z.array(z.string()),
});

/**
 * Asks Go whether this launch resumes, and which folders it checks again
 * first, in order. A refused answer resumes nothing.
 */
export async function planConnectorResume(
  rules: SettingsRules,
  launch: ResumeLaunch,
): Promise<Readonly<{ resume: boolean; order: readonly string[] }>> {
  const none = { resume: false, order: [] };
  if (launch.snapshot.status !== "ready") return none;
  const settings = launch.snapshot.settings;
  const ruling = await rules(
    settings.revision,
    settingsFacts(settings),
    settingsCommand({
      kind: "resume",
      input: {
        environment: launch.environment,
        buildEnvironment: launch.buildEnvironment,
        previousRunClean: launch.previousRunClean,
        taskRoute: settings.nativeHosts.taskRoute !== null,
        pendingEdit: settings.computer.pendingEdit !== null,
        buildId: launch.buildId,
        checked: launch.checked ?? null,
      },
    }),
  );
  return ruling.status === "answered"
    ? answered.parse(JSON.parse(ruling.patch))
    : none;
}

// Re-verification can legitimately change effective Shell authority: workspaces
// still carrying the old build's check become stale. The settings owner advances
// both generations and withdraws the old runtime. Admit that single known write,
// while preserving every saved grant and connector selection. A concurrent Stop,
// settings edit or second write changes the revision and must win over resume.
// A separate intent fence also catches a no-op Stop after runtime withdrawal.
export function isOwnVerificationRefresh(
  before: ProductSettings,
  after: ProductSettings,
  workspaceId: string,
  buildId: string,
): boolean {
  const delta = after.computer.generation - before.computer.generation;
  const check = after.setup.computer.verified;
  const selected = after.computer.workspaces.find(
    (workspace) => workspace.workspaceId === workspaceId,
  );
  if (
    after.revision !== before.revision + 1 ||
    (delta !== 0 && delta !== 1) ||
    after.nativeHosts.taskRoute !== null ||
    after.computer.pendingEdit !== null ||
    connectorRuntimeUncertain(after) ||
    after.setup.computer.outcomeUnknown ||
    after.setup.computer.reachable !== "reachable" ||
    check?.workspaceId !== workspaceId ||
    check.buildId !== buildId ||
    check.configRevision !== after.computer.generation ||
    selected?.accessCheck?.buildId !== buildId ||
    selected.accessCheck.computerGeneration !== after.computer.generation ||
    JSON.stringify(selected.accessCheck.rootIdentity) !==
      JSON.stringify(selected.rootIdentity)
  )
    return false;
  const grants = (settings: ProductSettings) => {
    const {
      generation: _generation,
      workspaces,
      ...computer
    } = settings.computer;
    return {
      ...computer,
      workspaces: workspaces.map(
        ({ accessCheck: _check, ...workspace }) => workspace,
      ),
    };
  };
  const selection = (settings: ProductSettings) => {
    const {
      generation: _generation,
      runtime: _runtime,
      challenge: _challenge,
      attachment: _attachment,
      lastVerifiedAttachment: _lastVerified,
      ...connector
    } = settings.connectors.secureMcp;
    return connector;
  };
  if (
    JSON.stringify(grants(before)) !== JSON.stringify(grants(after)) ||
    JSON.stringify(selection(before)) !== JSON.stringify(selection(after))
  )
    return false;
  const prior = before.connectors.secureMcp;
  const current = after.connectors.secureMcp;
  // The last verified proof is unchanged, except for the one transition the
  // settings owner makes when this refresh clears a legacy live-only
  // attachment: the proof goes from null to exactly that attachment.
  const proofKept =
    JSON.stringify(current.lastVerifiedAttachment) ===
      JSON.stringify(prior.lastVerifiedAttachment) ||
    (prior.lastVerifiedAttachment === null &&
      prior.attachment !== null &&
      current.attachment === null &&
      JSON.stringify(current.lastVerifiedAttachment) ===
        JSON.stringify(prior.attachment));
  if (!proofKept) return false;
  // A drained runtime, which holds no live proof, moves with the generation.
  if (delta === 1 && current.runtime !== null && drainedRuntime(before))
    return (
      current.generation === prior.generation &&
      JSON.stringify(current.runtime) ===
        JSON.stringify({
          ...prior.runtime,
          computerGeneration: after.computer.generation,
        }) &&
      current.challenge === null &&
      current.attachment === null &&
      JSON.stringify(after.setup.connect) ===
        JSON.stringify(before.setup.connect)
    );
  if (delta === 0)
    return (
      current.generation === prior.generation &&
      JSON.stringify(current.runtime) === JSON.stringify(prior.runtime) &&
      JSON.stringify(current.challenge) === JSON.stringify(prior.challenge) &&
      JSON.stringify(current.attachment) === JSON.stringify(prior.attachment)
    );
  return (
    current.generation ===
      prior.generation + (prior.runtime === null ? 0 : 1) &&
    current.runtime === null &&
    current.challenge === null &&
    current.attachment === null &&
    after.setup.connect.configured &&
    after.setup.connect.reachable === "unknown" &&
    after.setup.connect.verified === null &&
    after.setup.connect.unavailable === null
  );
}

/** What the step over an unknown file mark left to the resume. Null: there is no
 * mark. A string ends the resume. Otherwise the marked folder passed its check,
 * and `restore` says that a running connector was stopped for it.
 */
export type MarkStep =
  | null
  | "skipped"
  | "waiting"
  | "check-failed"
  | Readonly<{ restore: boolean }>;

/** Compose the existing workspace check before a new-build connector start.
 * A saved unknown file mark is settled first, by its owner's step.
 * Exactly empty workspace configuration needs no file verification.
 * The check must return a known success; readback cannot repair a lost reply.
 * Refresh already bound workspaces only, with the selected workspace last.
 * Otherwise a stale secondary workspace would prevent the shared Shell scope.
 */
export async function resumeComputerConnector(
  input: ResumeLaunch,
  ports: Readonly<{
    checkMark?(): Promise<MarkStep>;
    rules: SettingsRules;
    current(): ProductConfigurationSnapshot;
    mayContinue(): boolean;
    verifyWorkspace(workspaceId: string): Promise<{ ok: boolean }>;
    start(): Promise<{ ok: boolean }>;
  }>,
): Promise<
  | "skipped"
  | "waiting"
  | "check-failed"
  | "passed"
  | "verification-refused"
  | "started"
  | "start-refused"
> {
  const mark = (await ports.checkMark?.()) ?? null;
  if (typeof mark === "string") return mark;
  // After a passed check a resume that has nothing to start is still a pass.
  const idle = mark ? "passed" : "skipped";
  const failed = mark ? "check-failed" : "verification-refused";
  if (!ports.mayContinue()) return idle;
  const launch = mark
    ? {
        ...input,
        snapshot: ports.current(),
        checked: { restore: mark.restore },
      }
    : input;
  const sent =
    launch.snapshot.status === "ready"
      ? launch.snapshot.settings.revision
      : null;
  const plan = await planConnectorResume(ports.rules, launch);
  if (
    !ports.mayContinue() ||
    !plan.resume ||
    launch.snapshot.status !== "ready"
  )
    return idle;
  // The plan is about the settings that were sent. A write since then, a task
  // route chosen meanwhile included, leaves nothing to check or start.
  const asked = ports.current();
  if (asked.status !== "ready" || asked.settings.revision !== sent) return idle;
  let before = structuredClone(launch.snapshot.settings);
  for (const workspaceId of plan.order) {
    const result = await ports.verifyWorkspace(workspaceId);
    if (!result.ok || !ports.mayContinue()) return failed;
    const current = ports.current();
    if (
      current.status !== "ready" ||
      !isOwnVerificationRefresh(
        before,
        current.settings,
        workspaceId,
        input.buildId,
      )
    )
      return failed;
    before = structuredClone(current.settings);
  }
  if (!ports.mayContinue()) return "start-refused";
  return (await ports.start()).ok ? "started" : "start-refused";
}
