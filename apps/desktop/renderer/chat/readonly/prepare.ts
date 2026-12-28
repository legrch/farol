import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { fenced, settings, type Outcome } from "../conversation/model";
import {
  boundPreview,
  preparePrefix,
  previewEvidence,
  unresolvedPrepare,
  verifiedWorkspace,
} from "./model";

/** "unbound": applied, and no preview of this intention can be acted on. */
export type Prepared = Outcome | Readonly<{ kind: "unbound" }>;

/** Asks for the picker and the preview of one file of a verified folder. */
export async function prepare(
  facade: RendererFacade,
  workspaceId: string,
  sending: () => void,
): Promise<Prepared> {
  const before = facade.getSnapshot();
  if (
    fenced(before) ||
    unresolvedPrepare(before) ||
    previewEvidence(before) !== null ||
    !verifiedWorkspace(before, workspaceId)
  )
    return { kind: "skipped" };
  const revision = settings(before)!.revision;
  // Allocate only on click, from window-owned intent history. The facade's
  // synchronous latch owns dispatch deduplication; no component operation store.
  const ordinal = Object.keys(before.intents).filter((id) =>
    id.startsWith(preparePrefix),
  ).length;
  const intention = `${preparePrefix}${workspaceId}:${revision}:${ordinal}`;
  sending();
  try {
    const result = await facade.configure(
      { kind: "chatgpt.prepare-readonly-task", workspaceId },
      intention,
    );
    const retained = boundPreview(facade.getSnapshot());
    return result.state === "applied" &&
      retained?.prepareIntention !== intention
      ? { kind: "unbound" }
      : { kind: "answered", result };
  } catch {
    return { kind: "lost" };
  }
}
