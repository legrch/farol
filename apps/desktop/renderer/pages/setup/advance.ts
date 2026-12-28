import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { SetupCheckpoint } from "../../checkpoint/model";
import { setupChecklist } from "./checklist";
import { setupStepCheck, stepInputsChanged } from "./gate";
import { adjacentSetupSection } from "./sections";
import {
  visibleSetupSection,
  type SetupSection,
} from "../../checkpoint/sections";

/** What going on needs of the page: all of it is read when the owner presses. */
export type AdvancePort = Readonly<{
  facade: Pick<RendererFacade, "getSnapshot" | "navigate" | "configure">;
  local(snapshot: WindowSnapshot): readonly Intent[];
  /** Whether something typed on the page is not saved. */
  inputsChanged(): boolean;
  goTo(step: SetupSection): void;
}>;

/** Leaves the step for the next one, or finishes setup after the last. */
export async function advance(
  { facade, local: retained, inputsChanged, goTo }: AdvancePort,
  step: SetupCheckpoint,
): Promise<void> {
  const next = adjacentSetupSection(step, 1);
  const latest = facade.getSnapshot();
  if (
    latest.destination.area !== "setup" ||
    visibleSetupSection(latest.destination.setupStep) !== step
  )
    return;
  if (
    latest.configuration?.status === "ready" &&
    latest.configuration.settings.setup.journey.dismissed
  ) {
    if (next) goTo(next);
    else
      facade.navigate(
        latest.setupReturn ?? {
          area: "home",
          homeView: "overview",
          homeSelection: null,
        },
      );
    return;
  }
  const local = retained(latest);
  const changed = inputsChanged();
  const current = setupChecklist(latest, changed, local);
  if (
    !setupStepCheck(latest, step, stepInputsChanged(step, changed), local)
      .allowed
  )
    return;
  if (next) goTo(next);
  else if (current.ready) {
    const result = await facade.configure(
      {
        kind: "setup.progress",
        currentStep: "connect",
        dismissed: true,
      },
      "settings:setup.progress:",
    );
    const saved = facade.getSnapshot();
    if (
      result.state === "applied" &&
      saved.configuration?.status === "ready" &&
      saved.configuration.settings.setup.journey.dismissed &&
      saved.destination === latest.destination
    )
      facade.navigate({
        area: "home",
        homeView: "overview",
        homeSelection: null,
      });
  }
}
