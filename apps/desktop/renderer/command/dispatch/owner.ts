// The owner of a mounted page's commands. What it keeps lives as long as the
// page; what the window keeps of the commands is in feedback.ts.
import { useEffect, useRef, useState } from "react";
import { engineDown } from "../../../ipc/shell/runtime";
import type { ProductSettings } from "../../../ipc/configuration/contract";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { feedbackPage, useSettingsFeedback } from "../feedback/feedback";
import type { Actions, PageProps } from "./actions";
import { computerPauseReason } from "../admission/pause";
import { permitted } from "../admission/permitted";
import { refresh } from "./refresh";
import { runClassified } from "./run";
import { saidText } from "../feedback/said";

/** Presentation only: mounting, observation and background updates never save. */
export function useActions(
  snapshot: WindowSnapshot,
  facade: RendererFacade,
  setupStep?: PageProps["setupStep"],
) {
  const configuration = snapshot.configuration;
  const [lastReady, setLastReady] = useState<ProductSettings | null>(() =>
    configuration?.status === "ready" ? configuration.settings : null,
  );
  useEffect(() => {
    if (configuration?.status === "ready") setLastReady(configuration.settings);
  }, [configuration]);
  const feedback = useSettingsFeedback(facade);
  const composing = useRef(false);
  const refreshOwner = useRef({ mounted: true, generation: 0 });
  useEffect(() => {
    const owner = refreshOwner.current;
    owner.mounted = true;
    return () => {
      owner.mounted = false;
      owner.generation++;
    };
  }, []);
  // Of the rendered snapshot; a run and a refresh ask of the latest one.
  const allowed: Actions["allowed"] = (kind, workspaceId, reduces) =>
    permitted(feedback, snapshot, kind, workspaceId, reduces);
  const actions: Actions = {
    refresh() {
      const owner = refreshOwner.current;
      const generation = ++owner.generation;
      return refresh({
        facade,
        feedback,
        setupStep,
        superseded: () => !owner.mounted || owner.generation !== generation,
        // What the read brought in decides, not what was drawn before it.
        allowed: (kind, workspaceId, reduces) =>
          permitted(feedback, facade.getSnapshot(), kind, workspaceId, reduces),
        run: (command, admit) => actions.run(command, admit),
      });
    },
    disabled: !allowed("general.update"),
    computerPauseReason: computerPauseReason(snapshot, feedback),
    allowed,
    async run(command, admit) {
      const outcome = await actions.runClassified(command, admit);
      return outcome.state === "attempted" ? outcome.result : null;
    },
    runClassified: (command, admit) =>
      runClassified(
        {
          facade,
          feedback,
          pageOf: feedbackPage,
          composing: () => composing.current,
        },
        command,
        admit,
      ),
  };
  const last = feedback.pages[feedbackPage(snapshot.destination)];
  const said =
    last?.result?.guideOperationId &&
    snapshot.intents[last.result.id]?.savedValueRead
      ? undefined
      : last;
  return {
    actions,
    // Cached presentation preserves mounted drafts only. Command eligibility
    // always uses the actual snapshot, including unavailable configuration.
    settings:
      configuration?.status === "ready" ? configuration.settings : lastReady,
    said,
    saidText: saidText(said, engineDown(snapshot.engine)),
    composition: {
      onCompositionStartCapture: () => {
        composing.current = true;
      },
      onCompositionEndCapture: () => {
        composing.current = false;
      },
    },
  };
}
