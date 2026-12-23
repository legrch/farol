import { randomUUID } from "node:crypto";
import { taskSettingsFacts } from "../bridge/current";
import {
  BridgeError,
  RequestNotSentError,
  type Client,
} from "../bridge/client";
import { parseComputerSearchMatches } from "../bridge/computer";
import {
  validate,
  validUnicode,
  type Context,
  type Json,
  type ComputerAuthorityDeactivateResponse,
  type ComputerAuthorityPublication,
  type ChatComputerAdmissionRequest,
  type ChatComputerAdmissionResponse,
  type ComputerSettingsListResponse,
  type ComputerSettingsInspectResponse,
  type ComputerSettingsSnapshotResponse,
  type ComputerSettingsSearchResponse,
  type ComputerSearchMatch,
} from "../bridge/wire";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { ownerSettingsComputerApproval } from "../../../src/modules/computer/infra/repo/settings";
import type { ComputerSettingsPublication } from "../configuration/product";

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

export type SettingsSearchResult = Omit<
  ComputerSettingsSearchResponse,
  "matches"
> & {
  readonly matches: readonly ComputerSearchMatch[];
};

// Trusted desktop composition only. Go owns approval, live admission and durable
// effects. This adapter retains exact acknowledgements and never reconstructs
// authority from settings after an unknown response or restarts the backend.
/** What the owner approves in these settings, apart from when it is read. */
export function standingApproval(settings: ProductSettings) {
  return ownerSettingsComputerApproval(settings, 0);
}

export class GoComputerAuthority {
  private blocked = false;
  private pending = false;
  private publication: ComputerAuthorityPublication | undefined;
  private ownerPublication: ComputerAuthorityPublication | undefined;
  private settingsInFlight = false;
  private readonly context: Context;
  constructor(
    private readonly client: Pick<Client, "request">,
    context: Context,
    private readonly now: () => number = Date.now,
    private readonly publicationScope:
      "computer-and-task" | "computer" = "computer-and-task",
  ) {
    if (!["computer-and-task", "computer"].includes(publicationScope))
      throw new BridgeError("refused", "invalid_computer_publication_scope");
    if (!validate("Context", context))
      throw new BridgeError("refused", "invalid_core_context");
    this.context = Object.freeze({ ...context });
  }

  async withdraw(): Promise<ComputerSettingsPublication> {
    if (this.blocked || this.pending)
      throw new BridgeError("unavailable", "computer_publication_unavailable");
    this.pending = true;
    this.publication = undefined;
    this.ownerPublication = undefined;
    const receipt = await this.effect<ComputerAuthorityDeactivateResponse>(
      "computer.authority.deactivate",
      {},
      "ComputerAuthorityDeactivateResponse",
    );
    let consumed = false;
    return Object.freeze({
      publish: async (settings: ProductSettings): Promise<void> => {
        if (consumed || this.blocked)
          throw new BridgeError("refused", "computer_publication_consumed");
        consumed = true;
        try {
          const now = this.now();
          // Capture raw/defaulted facts before any publication await. Go owns
          // saved-source eligibility and exact read selection in the same call.
          const taskCurrentSettings =
            this.publicationScope === "computer-and-task"
              ? {
                  snapshot: JSON.stringify(taskSettingsFacts(settings)),
                  nowMillis: String(now),
                }
              : undefined;
          const approval = ownerSettingsComputerApproval(settings, now);
          // Configured but unbound folders are not an explicit empty selection.
          // Keep them inactive until their physical identities are verified.
          if (
            settings.computer.workspaces.length > 0 &&
            approval.workspaces.length === 0
          ) {
            this.pending = false;
            return;
          }
          const request = {
            fence: receipt.fence,
            expectedStoreRevision: receipt.storeRevision,
            settingsRevision: String(settings.revision),
            approval,
            // This producer projects persisted owner settings until their
            // explicit withdrawal; unrelated bounded grants remain finite.
            renewableOwnerConsent: true,
            ...(taskCurrentSettings ? { taskCurrentSettings } : {}),
          };
          if (!validate("ComputerAuthorityPublishRequest", request))
            throw new BridgeError("refused", "invalid_computer_publication");
          const operation = randomUUID();
          const published = await this.effect<ComputerAuthorityPublication>(
            "computer.authority.publish",
            request as unknown as Json,
            "ComputerAuthorityPublication",
            operation,
          );
          if (
            published.fence !== receipt.fence ||
            BigInt(published.storeRevision) !==
              BigInt(receipt.storeRevision) + 1n ||
            published.settingsRevision !== request.settingsRevision ||
            published.generation !== String(approval.generation) ||
            published.publishOperationId !== operation
          )
            throw new BridgeError("unknown", "crossed_computer_publication");
          const known = Object.freeze({ ...published });
          // An explicit empty approval may connect and verify its catalogue,
          // but cannot become a Chat file-read admission in this adapter.
          this.publication =
            approval.workspaces.length === 0 ? undefined : known;
          this.ownerPublication = known;
          this.pending = false;
        } catch (error) {
          this.blocked = true;
          throw error;
        }
      },
    });
  }

  async admitRead(
    intent: Omit<ChatComputerAdmissionRequest, "publication">,
  ): Promise<ChatComputerAdmissionResponse> {
    if (this.blocked || this.pending || !this.publication)
      throw new BridgeError("unavailable", "computer_publication_unavailable");
    const request = {
      ...intent,
      workspaceIds: [...intent.workspaceIds],
      publication: this.publication,
    };
    if (!validate("ChatComputerAdmissionRequest", request))
      throw new BridgeError("refused", "invalid_read_intent");
    this.pending = true;
    try {
      const operation = randomUUID();
      const admitted = await this.effect<ChatComputerAdmissionResponse>(
        "chat.turn",
        request as unknown as Json,
        "ChatComputerAdmissionResponse",
        operation,
      );
      if (
        admitted.ownerId !== "owner-desktop" ||
        admitted.sessionId !== request.sessionId ||
        admitted.taskId !== request.taskId ||
        admitted.turnId !== request.turnId ||
        admitted.taskEpoch !== "1" ||
        admitted.generation !== "1" ||
        admitted.admissionOperationId !== operation ||
        BigInt(admitted.storeRevision) !==
          BigInt(request.publication.storeRevision) + 1n
      )
        throw new BridgeError("unknown", "crossed_computer_admission");
      // This acknowledgement describes the actual Go-created owner. It does not
      // grant authority locally; each subsequent Computer call is checked in Go.
      this.pending = false;
      this.publication = undefined;
      return Object.freeze({ ...admitted });
    } catch (error) {
      this.blocked = true;
      throw error;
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
      "list",
      computerGeneration,
      workspaceId,
      relativePath,
    ) as Promise<
      Omit<ComputerSettingsListResponse, "entries"> & { entries: string[] }
    >;
  }

  async inspectSettings(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ): Promise<ComputerSettingsInspectResponse> {
    // Recheck only a pure inspection that was not dispatched, or wait for the
    // current local publication/read to settle. Refused/unknown host results,
    // withdrawal and changed generations never select this path.
    for (let attempt = 0; ; attempt++) {
      try {
        return (await this.settingsWorkspace(
          "inspect",
          computerGeneration,
          workspaceId,
          relativePath,
        )) as ComputerSettingsInspectResponse;
      } catch (error) {
        const notSent =
          error instanceof RequestNotSentError && error.code === "backpressure";
        const locallyBusy =
          error instanceof BridgeError &&
          error.state === "unavailable" &&
          error.code === "computer_publication_unavailable" &&
          !this.blocked &&
          (this.pending || this.settingsInFlight);
        if (attempt === 2 || (!notSent && !locallyBusy)) throw error;
        await new Promise<void>((resolve) =>
          setTimeout(resolve, attempt === 0 ? 100 : 250),
        );
      }
    }
  }

  snapshotSettings(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ): Promise<ComputerSettingsSnapshotResponse> {
    return this.settingsWorkspace(
      "snapshot",
      computerGeneration,
      workspaceId,
      relativePath,
    ) as Promise<ComputerSettingsSnapshotResponse>;
  }

  searchSettings(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
    pattern: string,
  ): Promise<SettingsSearchResult> {
    return this.settingsWorkspace(
      "search",
      computerGeneration,
      workspaceId,
      relativePath,
      pattern,
    ) as Promise<SettingsSearchResult>;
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
    kind: "list" | "snapshot" | "search" | "inspect",
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
    pattern?: string,
  ): Promise<
    | (Omit<ComputerSettingsListResponse, "entries"> & { entries: string[] })
    | ComputerSettingsSnapshotResponse
    | ComputerSettingsInspectResponse
    | SettingsSearchResult
  > {
    const schema = {
      list: "ComputerSettingsList",
      inspect: "ComputerSettingsInspect",
      snapshot: "ComputerSettingsSnapshot",
      search: "ComputerSettingsSearch",
    }[kind];
    const publication = this.ownerPublication;
    if (
      this.blocked ||
      this.pending ||
      this.settingsInFlight ||
      !publication ||
      publication.generation !== String(computerGeneration)
    )
      throw new BridgeError("unavailable", "computer_publication_unavailable");
    const body = {
      publication,
      workspaceId,
      relativePath,
      ...(kind === "search" ? { pattern } : {}),
    };
    if (!validate(`${schema}Request`, body))
      throw new BridgeError("refused", "invalid_settings_workspace_request");
    this.settingsInFlight = true;
    try {
      const id = randomUUID();
      const outcome = await this.client.request(
        `computer.settings.${kind}`,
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
        !validate(`${schema}Response`, outcome.data)
      )
        throw new BridgeError("unknown", "invalid_settings_workspace_result");
      const result = outcome.data as unknown as
        | ComputerSettingsListResponse
        | ComputerSettingsInspectResponse
        | ComputerSettingsSnapshotResponse
        | ComputerSettingsSearchResponse;
      if (kind === "list") {
        const entries = (result as ComputerSettingsListResponse).entries;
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
      }
      if (
        result.workspaceId !== workspaceId ||
        result.relativePath !== relativePath ||
        (kind === "search" &&
          (result as ComputerSettingsSearchResponse).pattern !== pattern) ||
        (
          Object.keys(publication) as (keyof ComputerAuthorityPublication)[]
        ).some((key) => result.publication[key] !== publication[key])
      )
        throw new BridgeError("unknown", "crossed_settings_workspace_result");
      if (this.ownerPublication !== publication || this.pending || this.blocked)
        throw new BridgeError("refused", "settings_workspace_withdrawn");
      const copied = {
        ...result,
        publication: { ...result.publication },
        root: { ...result.root },
      };
      if (kind === "list")
        return {
          ...(copied as ComputerSettingsListResponse),
          entries: [
            ...((result as ComputerSettingsListResponse).entries as string[]),
          ],
        };
      if (kind === "search") {
        let matches: readonly ComputerSearchMatch[];
        try {
          matches = parseComputerSearchMatches(
            (result as ComputerSettingsSearchResponse).matches,
            relativePath,
          );
        } catch {
          throw new BridgeError("unknown", "invalid_settings_workspace_result");
        }
        return {
          ...(copied as ComputerSettingsSearchResponse),
          matches,
        };
      }
      return copied as ComputerSettingsSnapshotResponse;
    } catch (error) {
      if (!(error instanceof BridgeError) || error.state === "unknown")
        this.blocked = true;
      throw error;
    } finally {
      this.settingsInFlight = false;
    }
  }

  private async effect<T>(
    method: string,
    body: Json,
    schema: string,
    operation = randomUUID(),
  ): Promise<T> {
    const id = randomUUID();
    try {
      const outcome = await this.client.request(method, body, {
        id,
        operationId: operation,
      });
      if (
        !validate("Outcome", outcome) ||
        outcome.requestId !== id ||
        outcome.operationId !== operation ||
        outcome.context.profileId !== this.context.profileId ||
        outcome.context.backendGeneration !== this.context.backendGeneration
      )
        throw new BridgeError("unknown", "crossed_computer_acknowledgement");
      if (outcome.status !== "ok")
        throw new BridgeError(
          outcome.status,
          outcome.code ?? "computer_publication_failed",
        );
      if (outcome.code !== undefined || !validate(schema, outcome.data))
        throw new BridgeError("unknown", "invalid_computer_acknowledgement");
      return outcome.data as T;
    } catch (error) {
      this.blocked = true;
      throw error;
    }
  }
}
