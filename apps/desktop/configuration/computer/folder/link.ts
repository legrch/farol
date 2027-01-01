import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../../ipc/configuration/contract";
import type {
  CallLoss,
  OwnerAnswer,
  SettingsDocuments,
} from "../../../bridge/computer/settings";
import type { Json } from "../../../bridge/wire";
import { notSaved } from "../../../connector/unrecorded";
import { caveatOf } from "../authority";
import type { Evidence } from "./evidence";
import type { ProductConfigurationService } from "../../product";

/** The one channel to Go's owners over the settings document. */
export type FolderLink = Pick<SettingsDocuments, "ask" | "refresh">;

export type Refused = Extract<
  ProductConfigurationResult,
  { ok: false }
>["error"];

// What a command says where its answer is lost: it may have happened. A pick and
// a preview save nothing.
export const lost = {
  read: "WORKSPACE_READ_FAILED",
  edit: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  held: "SETTINGS_UNAVAILABLE",
} as const satisfies Record<string, Refused>;

// The core bounds an edit and its outcome by the deadline given, so the wait
// here ends after it. An edit itself is waited for as a record: its hold and
// its record end after that deadline.
export const editMillis = 15_000;
const readMillis = 16_000;
// A verification binds, inspects and records.
export const recordMillis = 30_000;

export type FolderName =
  | "discard"
  | "pick"
  | "check"
  | "list"
  | "search"
  | "prepare"
  | "preview"
  | "cancel"
  | "apply"
  | "observe"
  | "acknowledge";

// The wire shapes of one method.
const shapes: Readonly<
  Record<FolderName, Readonly<{ body: string; answer: string }>>
> = {
  discard: { body: "Empty", answer: "FolderAnswer" },
  pick: { body: "FolderPickRequest", answer: "FolderPickAnswer" },
  check: { body: "FolderCheckRequest", answer: "FolderAnswer" },
  list: { body: "FolderListRequest", answer: "FolderListAnswer" },
  search: { body: "FolderSearchRequest", answer: "FolderSearchAnswer" },
  prepare: { body: "FolderPrepareRequest", answer: "FolderPreviewAnswer" },
  preview: { body: "FolderPreviewRequest", answer: "FolderPreviewAnswer" },
  cancel: { body: "FolderCancelRequest", answer: "FolderAnswer" },
  apply: { body: "FolderApplyRequest", answer: "FolderMutationAnswer" },
  observe: { body: "FolderResultRequest", answer: "FolderMutationAnswer" },
  acknowledge: { body: "FolderResultRequest", answer: "FolderAnswer" },
};

export type Asked<A extends OwnerAnswer> = CallLoss &
  Readonly<{
    status: "done" | "refused" | "unknown";
    code?: string;
    answer?: A;
  }>;

const noCore = {
  status: "refused",
  code: "SETTINGS_UNAVAILABLE",
  unrun: true,
  gone: true,
} as const;

/** One method of the folder owner over the given link. */
export function askFolder<A extends OwnerAnswer>(
  link: FolderLink,
  name: FolderName,
  body: object,
  timeoutMs: number,
): Promise<Asked<A>> {
  return link.ask<A>(`computer.folder.${name}`, body as Json, shapes[name], {
    effect: name !== "list" && name !== "search",
    timeoutMs,
  }) as Promise<Asked<A>>;
}

export type LinkPorts = Readonly<{
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  configurationFailure: (error: Refused) => ProductConfigurationResult;
  folderLink: () => FolderLink | null;
}>;

export function createFolderLink(ports: LinkPorts) {
  function ok(
    evidence?: Evidence,
    caveat?: ReturnType<typeof caveatOf>,
  ): ProductConfigurationResult {
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: ports.configuration()!.snapshot(),
      ...(evidence === undefined ? {} : { evidence }),
      ...(caveat ? { caveat } : {}),
    });
  }

  // Done: whole, or with a caveat which the result carries to the window.
  function done(
    reply: Readonly<{ status: string; code?: string | undefined }>,
  ): boolean {
    return (
      reply.status === "done" &&
      (reply.code === undefined || caveatOf(reply.code) !== undefined)
    );
  }

  // A code the window does not know reads as the ordinary settings failure.
  function failed(
    reply: Readonly<{ status: string; code?: string }>,
    lostAs: Refused,
  ): ProductConfigurationResult {
    if (reply.code !== undefined) {
      try {
        const code = reply.code as Refused;
        return ports.configurationFailure(
          reply.status === "refused" ? notSaved(code) : code,
        );
      } catch {
        // Not one of the codes of a result.
      }
    }
    return ports.configurationFailure(
      reply.status === "refused" ? "SETTINGS_UNAVAILABLE" : lostAs,
    );
  }

  // The answer of one command, or the result that says why there is none.
  async function ask<A extends OwnerAnswer>(
    name: FolderName,
    body: object,
    lostAs: Refused,
    timeoutMs: number = readMillis,
  ): Promise<
    | { answer: A; caveat: ReturnType<typeof caveatOf>; failure?: undefined }
    | { failure: ProductConfigurationResult; reply?: Asked<A> }
  > {
    const link = ports.folderLink();
    const reply: Asked<A> = link
      ? await askFolder<A>(link, name, body, timeoutMs)
      : noCore;
    if (done(reply) && reply.answer)
      return { answer: reply.answer, caveat: caveatOf(reply.code) };
    return { failure: failed(reply, lostAs), reply };
  }

  return { ok, done, failed, ask };
}

export type FolderResults = ReturnType<typeof createFolderLink>;
