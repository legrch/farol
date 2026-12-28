// What this window shows of the commands its pages asked for, and what still
// fences Setup when the facade lost the receipt.
import { useSyncExternalStore } from "react";
import {
  earlierClientClosed,
  fencesNothing,
} from "../../../src/ui/renderer/command-eligibility";
import type {
  Destination,
  Intent,
  RendererFacade,
  SettingsPage,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";
import {
  visibleSetupSection,
  type SetupSection,
} from "../../../src/ui/renderer/setup-checklist";
import { settledEdit } from "./intents";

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
