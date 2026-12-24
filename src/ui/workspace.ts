import type {
  ProductConfigurationCommand,
  ProductSettings,
} from "../pkg/product-settings/contract";
import { folderAccessChecked } from "./access";
import { onboardingFacts } from "./onboarding";

export interface WorkspaceAccessPlan {
  readonly workspaceId: string;
  readonly access?: "read" | "write";
  readonly filePolicy?: "approved-roots-v1";
  readonly commands?: "none" | "verification" | "workspace";
  readonly gitHistoryApproved?: boolean;
  readonly includeGitWithCommands?: boolean;
  readonly connectWhenConfigured?: boolean;
  readonly previousRuntimeGeneration?: string;
}
export type WorkspaceCommandOutcome = "applied" | "refused" | "unknown";

export interface WorkspaceAccessPort {
  readonly settings: () => ProductSettings | null;
  readonly buildId: () => string;
  /** Supplied by the active UI adapter; absent legacy ports cannot recover unknown checks. */
  readonly issueCheckId?: () => string;
  readonly run: (
    command: ProductConfigurationCommand,
  ) => Promise<WorkspaceCommandOutcome>;
}
export type WorkspaceAccessResult =
  | Readonly<{ ok: true; reconnected: boolean }>
  | Readonly<{
      ok: false;
      reason: "busy" | "changed" | "unknown" | "failed";
      workspaceId?: string;
    }>;

function scopeIdentity(settings: ProductSettings): string {
  return JSON.stringify([
    settings.computer.computerId,
    settings.computer.workspaces.map((workspace) => [
      workspace.workspaceId,
      workspace.root,
      workspace.rootIdentity,
      workspace.excludedPaths,
    ]),
  ]);
}

function savedAccessIdentity(
  settings: ProductSettings,
  clearRevokedMetadataFor?: string,
  bindApprovedPrimaryFor?: string,
): string {
  return JSON.stringify([
    settings.computer.commands,
    settings.computer.filePolicy,
    settings.computer.workspaces.map((workspace) => [
      workspace.workspaceId,
      workspace.access,
      workspace.gitHistoryApproved,
      workspace.workspaceId === clearRevokedMetadataFor &&
      workspace.gitHistoryApproved !== true
        ? undefined
        : workspace.workspaceId === bindApprovedPrimaryFor &&
            workspace.gitHistoryApproved === true &&
            workspace.gitMetadata === undefined
          ? {
              gitDirectory: `${workspace.root.replace(/\/$/u, "")}/.git`,
              commonDirectory: `${workspace.root.replace(/\/$/u, "")}/.git`,
            }
          : workspace.gitMetadata,
    ]),
  ]);
}

function reconnectedRuntimeCurrent(
  settings: ProductSettings,
  buildId: string,
  previousRuntimeGeneration: string | null,
): boolean {
  const runtime = settings.connectors.secureMcp.runtime;
  return (
    onboardingFacts(settings, buildId).runtimeCurrent &&
    runtime !== null &&
    runtime.runtimeGeneration !== previousRuntimeGeneration
  );
}

export type WorkspaceReadbackBinding = Readonly<{
  command: ProductConfigurationCommand;
  buildId: string;
  generation: number;
  scope: string;
  connectionIdentity: string;
  previousRuntimeGeneration: string | null;
  previousCheckId: string | null;
}>;
export function workspaceReadbackBinding(
  settings: ProductSettings,
  buildId: string,
  command: ProductConfigurationCommand,
): WorkspaceReadbackBinding {
  return {
    command,
    buildId,
    generation: settings.computer.generation,
    scope: scopeIdentity(settings),
    connectionIdentity: onboardingFacts(settings, buildId).connectionIdentity,
    previousRuntimeGeneration:
      settings.connectors.secureMcp.runtime?.runtimeGeneration ?? null,
    previousCheckId:
      "workspaceId" in command
        ? (settings.computer.workspaces.find(
            (workspace) => workspace.workspaceId === command.workspaceId,
          )?.accessCheck?.checkId ?? null)
        : null,
  };
}
export function workspaceReadbackConfirms(
  pending: WorkspaceReadbackBinding | null,
  settings: ProductSettings,
  buildId: string,
): boolean {
  if (
    !pending ||
    buildId !== pending.buildId ||
    settings.computer.generation !== pending.generation ||
    scopeIdentity(settings) !== pending.scope ||
    onboardingFacts(settings, buildId).connectionIdentity !==
      pending.connectionIdentity ||
    onboardingFacts(settings, buildId).outcomeUnknown
  )
    return false;
  const command = pending.command;
  const target =
    "workspaceId" in command
      ? settings.computer.workspaces.find(
          (workspace) => workspace.workspaceId === command.workspaceId,
        )
      : undefined;
  // All consumers, including the retained onboarding adapter, share this
  // restriction. Matching state cannot settle a mutation or connection effect.
  if (
    command.kind !== "computer.verify-workspace" &&
    command.kind !== "computer.check-folder"
  )
    return false;
  return (
    target !== undefined &&
    command.checkId !== undefined &&
    command.checkId !== pending.previousCheckId &&
    target.accessCheck?.checkId === command.checkId &&
    folderAccessChecked(settings, target, buildId) &&
    (command.kind === "computer.check-folder" ||
      (settings.setup.computer.verified?.workspaceId === command.workspaceId &&
        settings.setup.computer.verified.configRevision ===
          settings.computer.generation &&
        settings.setup.computer.verified.buildId === buildId &&
        settings.setup.computer.reachable === "reachable" &&
        !settings.setup.computer.outcomeUnknown))
  );
}

// Go bounds a folder's read at twenty seconds and the bridge waits thirty. Past
// this, a check whose record did not come cannot land any more.
const CHECK_LAPSE_MS = 60_000;

// An explicit UI approval is a plan, not a grant. Every effect still goes
// through the existing backend admission, verification and settings owner.
export class GuidedWorkspaceAccess {
  private busy = false;
  private unconfirmed: WorkspaceReadbackBinding | null = null;
  private unconfirmedSince = 0;
  private lapsed = false;

  // When an unconfirmed folder check stops being waited for. A check changes no
  // grant, so letting it go admits nothing; any other effect stays held.
  checkLapsesAt(): number | null {
    const kind = this.unconfirmed?.command.kind;
    return kind === "computer.verify-workspace" ||
      kind === "computer.check-folder"
      ? this.unconfirmedSince + CHECK_LAPSE_MS
      : null;
  }

  // Called after a read of the saved settings that did not confirm the check.
  lapseCheck(): boolean {
    const at = this.checkLapsesAt();
    if (at === null || Date.now() < at) return false;
    this.unconfirmed = null;
    this.lapsed = true;
    return true;
  }

  checkLapsed(): boolean {
    return this.lapsed;
  }

  requiresReadback(): boolean {
    return this.unconfirmed !== null;
  }

  pendingReadback(): WorkspaceReadbackBinding | null {
    return this.unconfirmed;
  }

  // No read of the settings can answer a lost Stop. The owner's later Stop,
  // once confirmed, does. Any other unknown effect stays held.
  stopConfirmed(): void {
    if (this.unconfirmed?.command.kind === "connector.stop")
      this.unconfirmed = null;
  }

  // A read of the saved settings answered the write this flow holds over.
  answeredByRead(): void {
    this.unconfirmed = null;
  }

  // Only an explicit request-owned native read may supply this snapshot.
  reconcileReadback(settings: ProductSettings, buildId: string): boolean {
    const confirmed = workspaceReadbackConfirms(
      this.unconfirmed,
      settings,
      buildId,
    );
    if (confirmed) this.unconfirmed = null;
    return confirmed;
  }

  async run(
    port: WorkspaceAccessPort,
    plan: WorkspaceAccessPlan,
    consent: Readonly<{ authority: string; connectionIdentity: string }>,
  ): Promise<WorkspaceAccessResult> {
    if (this.busy) return { ok: false, reason: "busy" };
    if (this.unconfirmed) return { ok: false, reason: "unknown" };
    this.lapsed = false;
    const initial = port.settings();
    const facts = onboardingFacts(initial, port.buildId());
    const gitApproval =
      plan.gitHistoryApproved ??
      (plan.includeGitWithCommands && plan.commands === "workspace"
        ? true
        : undefined);
    if (
      !initial ||
      facts.authority !== consent.authority ||
      facts.connectionIdentity !== consent.connectionIdentity ||
      !initial.computer.workspaces.some(
        (workspace) => workspace.workspaceId === plan.workspaceId,
      )
    )
      return { ok: false, reason: "changed" };
    if (facts.outcomeUnknown) return { ok: false, reason: "unknown" };
    const scope = scopeIdentity(initial);
    const previousRuntimeGeneration =
      plan.previousRuntimeGeneration ??
      initial.connectors.secureMcp.runtime?.runtimeGeneration ??
      null;
    let generation = initial.computer.generation;
    const current = (): ProductSettings | null => {
      const settings = port.settings();
      if (
        !settings ||
        settings.computer.generation !== generation ||
        scopeIdentity(settings) !== scope ||
        onboardingFacts(settings, port.buildId()).connectionIdentity !==
          consent.connectionIdentity ||
        onboardingFacts(settings, port.buildId()).outcomeUnknown
      )
        return null;
      return settings;
    };
    const run = async (
      command: ProductConfigurationCommand,
      delta = 0,
    ): Promise<boolean> => {
      const before = current();
      if (!before) return false;
      const savedAccess = savedAccessIdentity(before);
      const clearedRevokedMetadata = savedAccessIdentity(
        before,
        command.kind === "computer.verify-workspace" ||
          command.kind === "computer.check-folder"
          ? command.workspaceId
          : undefined,
      );
      const boundApprovedPrimary = savedAccessIdentity(
        before,
        undefined,
        command.kind === "computer.verify-workspace" ||
          command.kind === "computer.check-folder"
          ? command.workspaceId
          : undefined,
      );
      if (
        (command.kind === "computer.verify-workspace" ||
          command.kind === "computer.check-folder") &&
        port.issueCheckId
      )
        command = { ...command, checkId: port.issueCheckId() };
      const pending = {
        command,
        buildId: port.buildId(),
        generation: generation + delta,
        scope,
        connectionIdentity: consent.connectionIdentity,
        previousRuntimeGeneration,
        previousCheckId:
          "workspaceId" in command
            ? (before.computer.workspaces.find(
                (workspace) => workspace.workspaceId === command.workspaceId,
              )?.accessCheck?.checkId ?? null)
            : null,
      };
      let outcome: WorkspaceCommandOutcome;
      try {
        outcome = await port.run(command);
      } catch {
        outcome = "unknown";
      }
      if (outcome === "unknown") {
        this.unconfirmed = pending;
        this.unconfirmedSince = Date.now();
      }
      if (outcome !== "applied") return false;
      generation += delta;
      const checked = port.settings();
      // A fresh check can reactivate already selected command access. The
      // owner seals that effective policy with one additional generation.
      // Admit only this acknowledged check's receipt and unchanged saved grants.
      if (
        delta === 0 &&
        checked?.computer.generation === generation + 1 &&
        (savedAccessIdentity(checked) === savedAccess ||
          savedAccessIdentity(checked) === clearedRevokedMetadata ||
          savedAccessIdentity(checked) === boundApprovedPrimary) &&
        workspaceReadbackConfirms(
          { ...pending, generation: generation + 1 },
          checked,
          port.buildId(),
        )
      )
        generation += 1;
      return current() !== null;
    };
    this.busy = true;
    try {
      if (facts.runtime !== "stopped") {
        if (
          !(await run({ kind: "connector.stop" })) ||
          onboardingFacts(current(), port.buildId()).runtime !== "stopped"
        )
          return { ok: false, reason: this.unconfirmed ? "unknown" : "failed" };
      }
      if (
        plan.access !== undefined &&
        current()?.computer.workspaces.find(
          (workspace) => workspace.workspaceId === plan.workspaceId,
        )?.access !== plan.access
      ) {
        if (
          !(await run(
            {
              kind: "computer.update-access",
              workspaceId: plan.workspaceId,
              access: plan.access,
            },
            1,
          ))
        )
          return { ok: false, reason: this.unconfirmed ? "unknown" : "failed" };
      }
      if (
        plan.filePolicy !== undefined &&
        current()?.computer.filePolicy !== plan.filePolicy
      ) {
        if (
          !(await run(
            {
              kind: "computer.update-file-policy",
              filePolicy: plan.filePolicy,
            },
            1,
          ))
        )
          return { ok: false, reason: this.unconfirmed ? "unknown" : "failed" };
      }
      if (
        plan.commands !== undefined &&
        current()?.computer.commands !== plan.commands
      ) {
        if (
          !(await run(
            { kind: "computer.update-commands", commands: plan.commands },
            1,
          ))
        )
          return { ok: false, reason: this.unconfirmed ? "unknown" : "failed" };
      }
      // Revocation must land even when the folder can no longer be opened.
      if (
        gitApproval === false &&
        current()?.computer.workspaces.find(
          (workspace) => workspace.workspaceId === plan.workspaceId,
        )?.gitHistoryApproved === true
      ) {
        if (
          !(await run(
            {
              kind: "computer.update-git-history",
              workspaceId: plan.workspaceId,
              approved: false,
            },
            1,
          ))
        )
          return { ok: false, reason: this.unconfirmed ? "unknown" : "failed" };
      }
      if (
        !(await run({
          kind: "computer.verify-workspace",
          workspaceId: plan.workspaceId,
        }))
      )
        return {
          ok: false,
          reason: this.unconfirmed ? "unknown" : "failed",
          workspaceId: plan.workspaceId,
        };
      const target = current()?.computer.workspaces.find(
        (workspace) => workspace.workspaceId === plan.workspaceId,
      );
      if (
        !target ||
        (plan.access !== undefined && target.access !== plan.access) ||
        (plan.commands !== undefined &&
          current()?.computer.commands !== plan.commands) ||
        !folderAccessChecked(current()!, target, port.buildId())
      )
        return { ok: false, reason: "changed" };
      if (
        gitApproval !== undefined &&
        (target.gitHistoryApproved === true) !== gitApproval
      ) {
        if (
          !(await run(
            {
              kind: "computer.update-git-history",
              workspaceId: plan.workspaceId,
              approved: gitApproval,
            },
            1,
          )) ||
          !(await run({
            kind: "computer.verify-workspace",
            workspaceId: plan.workspaceId,
          }))
        )
          return {
            ok: false,
            reason: this.unconfirmed ? "unknown" : "failed",
            workspaceId: plan.workspaceId,
          };
      }
      const after = current();
      const verified = after?.computer.workspaces.find(
        (workspace) => workspace.workspaceId === plan.workspaceId,
      );
      if (
        !after ||
        !verified ||
        (gitApproval !== undefined &&
          (verified.gitHistoryApproved === true) !== gitApproval) ||
        !folderAccessChecked(after, verified, port.buildId())
      )
        return { ok: false, reason: "changed" };
      if (
        gitApproval === true &&
        plan.includeGitWithCommands &&
        plan.commands === "workspace"
      ) {
        for (const workspace of after.computer.workspaces) {
          if (workspace.workspaceId === plan.workspaceId) continue;
          const saved = current()?.computer.workspaces.find(
            (item) => item.workspaceId === workspace.workspaceId,
          );
          if (saved?.gitHistoryApproved === true) continue;
          if (
            !(await run({
              kind: "computer.verify-workspace",
              workspaceId: workspace.workspaceId,
            })) ||
            !(await run(
              {
                kind: "computer.update-git-history",
                workspaceId: workspace.workspaceId,
                approved: true,
              },
              1,
            ))
          )
            return {
              ok: false,
              reason: this.unconfirmed ? "unknown" : "failed",
              workspaceId: workspace.workspaceId,
            };
        }
      }
      for (const workspace of after.computer.workspaces) {
        if (
          !folderAccessChecked(current()!, workspace, port.buildId()) &&
          !(await run({
            kind: "computer.check-folder",
            workspaceId: workspace.workspaceId,
          }))
        )
          return {
            ok: false,
            reason: this.unconfirmed ? "unknown" : "failed",
            workspaceId: workspace.workspaceId,
          };
        const settings = current();
        const checked = settings?.computer.workspaces.find(
          (item) => item.workspaceId === workspace.workspaceId,
        );
        if (
          !settings ||
          !checked ||
          !folderAccessChecked(settings, checked, port.buildId())
        )
          return {
            ok: false,
            reason: "changed",
            workspaceId: workspace.workspaceId,
          };
      }
      if (
        facts.runtime === "ready" ||
        (plan.connectWhenConfigured === true &&
          // A route set aside by an earlier host generation is not in use.
          after.nativeHosts.taskRoute?.hostGeneration !==
            after.nativeHosts.generation &&
          facts.client &&
          facts.credentialStored &&
          facts.tunnelId !== null)
      ) {
        if (!(await run({ kind: "connector.start" })))
          return { ok: false, reason: this.unconfirmed ? "unknown" : "failed" };
        const reconnected = current();
        if (
          !reconnected ||
          !reconnectedRuntimeCurrent(
            reconnected,
            port.buildId(),
            previousRuntimeGeneration,
          )
        )
          return { ok: false, reason: "failed" };
        return { ok: true, reconnected: true };
      }
      return { ok: true, reconnected: false };
    } catch {
      return { ok: false, reason: "unknown" };
    } finally {
      this.busy = false;
    }
  }
}

// Describe only the requested changes. Git-only consent never grants file edits.
export function workspaceAccessConfirmation(
  plan: WorkspaceAccessPlan,
  name: string,
  paused: boolean,
): Readonly<{ copy: string; button: string }> {
  const localWork =
    plan.access === "write" &&
    plan.commands === "workspace" &&
    plan.gitHistoryApproved === true;
  const changes: string[] = [];
  if (plan.access !== undefined)
    changes.push(
      plan.access === "write"
        ? "Allow reading and editing this folder's files."
        : "Use read-only file access.",
    );
  if (plan.commands !== undefined)
    changes.push(
      `Command mode becomes ${plan.commands} for all listed approved folders; their file permissions stay in place.`,
    );
  if (plan.gitHistoryApproved === true)
    changes.push(
      "Allow complete Git metadata, history and hooks for this folder and your Git settings (including Git includes and hooks). They may include sensitive data or past excluded files.",
    );
  if (plan.gitHistoryApproved === false)
    changes.push(
      "Revoke full Git history and user-settings approval for this folder.",
    );
  if (changes.length === 0)
    changes.push(
      "Check this folder's existing access without granting new permissions.",
    );
  return {
    copy: `${localWork ? "Allow edits & commands" : "Update access"} in ${name}? ${changes.join(" ")}${paused ? " The connection will pause while access is checked." : ""} No files are deleted and no ChatGPT message is sent.`,
    button: localWork ? "Allow edits & commands" : "Apply and check",
  };
}
