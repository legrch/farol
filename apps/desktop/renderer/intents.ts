import { useSyncExternalStore } from "react";
import { folderLimitRefusal } from "../../../src/ui/access";
import {
  chatGptPreSubmitRemedy,
  connectorRefusal,
  SIGN_IN_PAGE_NOT_READY,
  signInOpenSaid,
} from "../../../src/ui/remedy";
import {
  workspaceCheckRefusalReason,
  workspaceRootChangeRemedy,
} from "../../../src/ui/root";
import {
  visibleSetupSection,
  type SetupSection,
} from "../../../src/ui/renderer/setup-checklist";
import {
  everyStepRefusal,
  savedCaveat,
  folderRefusal,
  NOT_SAVED,
} from "../../../src/ui/renderer/setup-gate";
import { STOPPED_BY_OWNER } from "../../../src/ui/renderer/cancel";
import {
  earlierClientClosed,
  fencesNothing,
  shownByRead,
  STOP_UNCONFIRMED,
  unconfirmedStop,
} from "../../../src/ui/renderer/command-eligibility";
import type {
  Destination,
  Intent,
  RendererFacade,
  SettingsPage,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";

export const intention = (kind: string, workspaceId = "") =>
  `settings:${kind}:${workspaceId}`;
export type PageFeedback = Readonly<{
  request: object;
  text: string;
  result: Intent | null;
  origin: Destination;
}>;
export type FeedbackPage = SettingsPage | `setup:${SetupSection}`;
export function feedbackPage(destination: Destination): FeedbackPage {
  return destination.area === "setup"
    ? `setup:${visibleSetupSection(destination.setupStep)}`
    : destination.page;
}
function createFeedback() {
  let revision = 0;
  const listeners = new Set<() => void>();
  return {
    pages: {} as Partial<Record<FeedbackPage, PageFeedback>>,
    intents: {} as Record<string, Intent>,
    unretained: false,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => revision,
    changed() {
      revision++;
      listeners.forEach((listener) => listener());
    },
  };
}
// Window-owned presentation receipts survive page dismissal. No command bodies,
// credentials or authority are cached; the facade still owns operation outcomes.
const feedbackByWindow = new WeakMap<
  RendererFacade,
  ReturnType<typeof createFeedback>
>();
export function useSettingsFeedback(facade: RendererFacade) {
  let feedback = feedbackByWindow.get(facade);
  if (!feedback) {
    feedback = createFeedback();
    feedbackByWindow.set(facade, feedback);
  }
  useSyncExternalStore(feedback.subscribe, feedback.getSnapshot);
  return feedback;
}
export function settledEdit(
  result: Intent | "unretained" | null,
  snapshot: WindowSnapshot,
) {
  if (!result || result === "unretained") return null;
  // A read answered this write: the window's own record says so.
  const current = snapshot.intents[result.id];
  if (current?.savedValueRead) return current;
  if (!result.id.startsWith("settings:computer.apply-workspace-edit:"))
    return null;
  return current &&
    current !== result &&
    (current.state === "applied" || current.state === "refused")
    ? current
    : null;
}
/** Retained transport outcomes also fence Setup when the facade lost its receipt. */
export function retainedSetupIntents(
  facade: RendererFacade,
  snapshot: WindowSnapshot,
): readonly Intent[] {
  const feedback = feedbackByWindow.get(facade);
  if (!feedback) return [];
  return [
    ...Object.values(feedback.intents).map(
      (intent) => settledEdit(intent, snapshot) ?? intent,
    ),
    ...(feedback.unretained
      ? [{ id: "setup:unretained", state: "unknown" as const, code: null }]
      : []),
  ];
}
export function useSetupIntents(
  facade: RendererFacade,
  snapshot: WindowSnapshot,
) {
  useSettingsFeedback(facade);
  return retainedSetupIntents(facade, snapshot);
}
export function useSettingsAttention(
  facade: RendererFacade,
  snapshot: WindowSnapshot,
) {
  const feedback = useSettingsFeedback(facade);
  return Boolean(
    feedback.unretained ||
    Object.values(feedback.intents).some(
      (intent) =>
        intent.state === "unknown" &&
        !fencesNothing(intent.id) &&
        !earlierClientClosed(intent, snapshot) &&
        !settledEdit(intent, snapshot),
    ),
  );
}
/** The sentence written for a refusal's code, for the command that drew it. */
export function writtenRefusal(result: Intent): string | null {
  if (result.state !== "refused") return null;
  const kind = result.id.split(":")[1] ?? "";
  if (kind === "chatgpt.open-browser") {
    if (result.code === "CHATGPT_SIGN_IN_IN_PROGRESS")
      return signInOpenSaid(false);
    if (result.code === "CHATGPT_ROUTE_UNAVAILABLE")
      return SIGN_IN_PAGE_NOT_READY;
  }
  return (
    connectorRefusal(result.code) ??
    folderLimitRefusal(result.code) ??
    (/^computer\.(?:verify-workspace|check-folder)$/u.test(kind)
      ? workspaceRootChangeRemedy(result.code)
      : null) ??
    (/^computer\./u.test(kind)
      ? workspaceCheckRefusalReason(result.code)
      : null) ??
    (/^connector\.(?:verify|test)/u.test(kind)
      ? chatGptPreSubmitRemedy(result.code)
      : null)
  );
}
/** A connection refused beside another change: it changes nothing itself. */
export function connectRefusal(
  result: Intent | null | undefined,
): string | null {
  return result?.state === "refused" &&
    result.code === "AUTHORITY_CHANGE_IN_PROGRESS" &&
    /^settings:connector\.(?:start|repair|save-and-connect):/u.test(result.id)
    ? "Not connected: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support."
    : null;
}
export function actionFeedback(result: Intent): string {
  if (result.state === "pending") return "Saving or checking…";
  if (result.supportFile)
    return (
      `Saved ${result.supportFile.fileName} · ${result.supportFile.bytes} bytes.` +
      (result.supportFile.withoutCore
        ? " Farol's core was not running, so the report holds no log and no settings."
        : "")
    );
  // The last word of a folder change that Go gave no connection back.
  if (result.code === STOPPED_BY_OWNER)
    return "Saved. This Mac stays disconnected, as you left it.";
  // Closing the dialog of a support file is no failure.
  if (result.cancelled || result.code === "SUPPORT_EXPORT_CANCELLED")
    return "Cancelled.";
  // However an export's answer was lost, it may be saved again after a look.
  if (
    result.code === "SUPPORT_EXPORT_OUTCOME_UNKNOWN" ||
    (result.state === "unknown" && fencesNothing(result.id))
  )
    return "Farol could not confirm that the support file was saved. It may already be there: look in the folder you chose before saving again.";
  // No other try or folder makes a report smaller.
  if (result.code === "SUPPORT_EXPORT_TOO_LARGE")
    return "Farol cannot save a support file: the report is too large.";
  // Of a support file nothing else needs checking before the next try.
  if (result.state === "refused" && fencesNothing(result.id))
    return "The support file was not saved. Try again, or choose another folder.";
  if (unconfirmedStop(result)) return STOP_UNCONFIRMED;
  const always = savedCaveat(result) ?? everyStepRefusal(result);
  if (always) return always;
  const unsaved = NOT_SAVED[result.code ?? ""];
  if (unsaved) return unsaved;
  if (result.code === "SETTINGS_WRITE_FAILED")
    return shownByRead(result)
      ? "Farol could not confirm that this change was saved. Refresh status to see what is saved."
      : "Farol could not confirm the last action, and reading the settings cannot show it. Do not repeat it.";
  if (result.state === "unknown")
    return "Farol could not confirm the last action. Refresh its saved result before continuing; do not repeat it.";
  const kept = connectRefusal(result) ?? folderRefusal(result);
  if (kept) return kept;
  const own = writtenRefusal(result);
  if (own) return own;
  if (result.state === "refused")
    return "The action could not be completed. Check the setup guide before trying again.";
  return "Saved.";
}
// Evidence carries a revision, but no request ID. If another facade intent
// changed during a picker/preview, do not attribute its evidence to our action.
export function soleIntent(
  before: WindowSnapshot,
  after: WindowSnapshot,
  kind: string,
  id = intention(kind),
): boolean {
  return Object.entries(after.intents).every(
    ([key, value]) => key === id || before.intents[key] === value,
  );
}
