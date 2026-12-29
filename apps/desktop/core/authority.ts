import { randomUUID } from "node:crypto";
import type { Client } from "../bridge/client";
import { BridgeError } from "../bridge/errors";
import type { LedgerAnswer } from "../bridge/chat/operation";
import {
  validate,
  validUnicode,
  type Context,
  type Json,
  type ComputerAuthorityPublication,
  type ComputerSettingsListResponse,
} from "../bridge/wire";

// Wire entries are one native UTF-8 component, with a trailing slash only for
// a directory. Validate before any caller can persist verification evidence.
function settingsEntry(value: unknown): value is string {
  if (typeof value !== "string" || !validUnicode(value)) return false;
  const name = value.endsWith("/") ? value.slice(0, -1) : value;
  return (
    name.length > 0 &&
    name !== "." &&
    name !== ".." &&
    !/[\\/\u0000-\u001f\u007f]/u.test(name) &&
    Buffer.byteLength(name, "utf8") <= 255
  );
}

// Trusted desktop composition only. Go owns approval, its publication, live
// admission and durable effects. This adapter holds what the settings writer
// says is served and never reconstructs authority from settings after an
// unknown response or restarts the backend.
export class GoComputerAuthority {
  private blocked = false;
  private pending = false;
  private publication: ComputerAuthorityPublication | undefined;
  private ownerPublication: ComputerAuthorityPublication | undefined;
  private served = "";
  private settingsInFlight = false;
  private readonly context: Context;
  constructor(
    private readonly client: Pick<Client, "request">,
    context: Context,
  ) {
    if (!validate("Context", context))
      throw new BridgeError("refused", "invalid_core_context");
    this.context = Object.freeze({ ...context });
  }

  // What Go serves now. A state that names the same publication again restores
  // nothing: an admission uses one up. Another fence means the publication held
  // was withdrawn, whether or not a state saying so was read. An explicit empty
  // approval may connect and verify its catalogue, but is no Chat file-read
  // admission here.
  serve(
    served: string,
    publication: ComputerAuthorityPublication | undefined,
  ): void {
    const key =
      served === "none" || !publication
        ? ""
        : `${served}:${publication.fence}:${publication.publishOperationId}`;
    if (key === this.served) return;
    this.served = key;
    const known = key ? Object.freeze({ ...publication! }) : undefined;
    this.publication = served === "granted" ? known : undefined;
    this.ownerPublication = known;
  }

  // Lends the publication to the one admission Go makes under it, which uses it
  // up. After an unknown answer only a newer publication is lent: Go publishes
  // none while its own outcome is unknown, and takes back an intent it left
  // before it admits another. A lost answer ends the client, and one that threw
  // may have admitted: nothing else is asked of this authority then.
  async spend<T>(
    admit: (
      publication: ComputerAuthorityPublication,
    ) => Promise<LedgerAnswer<T>>,
  ): Promise<LedgerAnswer<T>> {
    if (this.blocked || this.pending || !this.publication)
      throw new BridgeError("unavailable", "computer_publication_unavailable");
    const publication = this.publication;
    this.pending = true;
    let answered = false;
    try {
      const answer = await admit({ ...publication });
      answered = true;
      return answer;
    } finally {
      this.pending = false;
      if (!answered) this.blocked = true;
      // A newer one served meanwhile stays usable.
      if (this.publication === publication) this.publication = undefined;
    }
  }

  // An explicit Settings read uses the known owner publication, without a
  // synthetic Chat admission or a renewed approval. Withdrawal remains able to
  // invalidate this call while native IO is in progress.
  async listSettings(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ): Promise<
    Omit<ComputerSettingsListResponse, "entries"> & { entries: string[] }
  > {
    return this.settingsWorkspace(
      computerGeneration,
      workspaceId,
      relativePath,
    );
  }

  // Pure observation after this producer's original publish returns. A known
  // inactive selection is distinct from pending/unknown publication; this does
  // not authorize a query or reconstruct an ACK from saved Settings.
  settingsReadState(computerGeneration: number): "available" | "inactive" {
    if (this.blocked || this.pending)
      throw new BridgeError("unknown", "computer_publication_unconfirmed");
    if (
      this.ownerPublication &&
      this.ownerPublication.generation !== String(computerGeneration)
    )
      throw new BridgeError("unknown", "crossed_computer_publication");
    return this.ownerPublication ? "available" : "inactive";
  }

  // Exact previously acknowledged publication for the trusted host adapter.
  // This performs no renewal, admission or transport and grants nothing locally.
  settingsMutationPublication(
    computerGeneration: number,
  ): ComputerAuthorityPublication {
    const publication = this.ownerPublication;
    if (
      this.blocked ||
      this.pending ||
      !publication ||
      publication.generation !== String(computerGeneration)
    )
      throw new BridgeError("unavailable", "computer_publication_unavailable");
    return { ...publication };
  }

  private async settingsWorkspace(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ): Promise<
    Omit<ComputerSettingsListResponse, "entries"> & { entries: string[] }
  > {
    const publication = this.ownerPublication;
    if (
      this.blocked ||
      this.pending ||
      this.settingsInFlight ||
      !publication ||
      publication.generation !== String(computerGeneration)
    )
      throw new BridgeError("unavailable", "computer_publication_unavailable");
    const body = { publication, workspaceId, relativePath };
    if (!validate("ComputerSettingsListRequest", body))
      throw new BridgeError("refused", "invalid_settings_workspace_request");
    this.settingsInFlight = true;
    try {
      const id = randomUUID();
      const outcome = await this.client.request(
        "computer.settings.list",
        body as unknown as Json,
        { id, timeoutMs: 16_000 },
      );
      if (
        !validate("Outcome", outcome) ||
        outcome.requestId !== id ||
        outcome.operationId !== undefined ||
        outcome.context.profileId !== this.context.profileId ||
        outcome.context.backendGeneration !== this.context.backendGeneration
      )
        throw new BridgeError("unknown", "crossed_settings_workspace_result");
      if (outcome.status !== "ok")
        throw new BridgeError(
          outcome.status,
          outcome.code ?? "settings_workspace_failed",
        );
      if (
        outcome.code !== undefined ||
        !validate("ComputerSettingsListResponse", outcome.data)
      )
        throw new BridgeError("unknown", "invalid_settings_workspace_result");
      const result = outcome.data as unknown as ComputerSettingsListResponse;
      const entries = result.entries;
      if (
        !Array.isArray(entries) ||
        entries.length > 500 ||
        !entries.every(settingsEntry) ||
        new Set(
          entries.map((entry: string) =>
            entry.endsWith("/") ? entry.slice(0, -1) : entry,
          ),
        ).size !== entries.length
      )
        throw new BridgeError("unknown", "invalid_settings_workspace_result");
      if (
        result.workspaceId !== workspaceId ||
        result.relativePath !== relativePath ||
        (
          Object.keys(publication) as (keyof ComputerAuthorityPublication)[]
        ).some((key) => result.publication[key] !== publication[key])
      )
        throw new BridgeError("unknown", "crossed_settings_workspace_result");
      if (this.ownerPublication !== publication || this.pending || this.blocked)
        throw new BridgeError("refused", "settings_workspace_withdrawn");
      return {
        ...result,
        publication: { ...result.publication },
        root: { ...result.root },
        entries: [...(entries as string[])],
      };
    } catch (error) {
      if (!(error instanceof BridgeError) || error.state === "unknown")
        this.blocked = true;
      throw error;
    } finally {
      this.settingsInFlight = false;
    }
  }
}
