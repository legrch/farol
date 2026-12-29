import { createInstantProfilePreparer } from "./instant";
import { createBestEffortProfilePreparer } from "./ping";
import type { TurnRoute } from "../turn/begin";
import { monotonicNow } from "../clock";
import type { LiveRoute } from "../surface/live";
import { profilePorts } from "./profile";

/** Each preparation binds its scripts and navigation to the turn that requested it. */
export function createProfilePreparation(
  live: LiveRoute,
  route: Parameters<typeof profilePorts>[1],
): Pick<TurnRoute, "prepareInstantProfile" | "prepareCheckProfile"> {
  return {
    prepareInstantProfile(
      candidate,
      temporary = true,
      taskDeadline = monotonicNow() + 180_000,
      operationGeneration = route.observationGeneration(),
      originalDocumentCurrent?: () => boolean,
    ) {
      return createInstantProfilePreparer(
        profilePorts(live, route, candidate, operationGeneration),
      )({
        homeUrl: live.options.homeUrl,
        temporary,
        taskDeadline,
        originalDocumentCurrent,
      });
    },

    // Only a draft in the composer holds back the explicit connection check.
    prepareCheckProfile(candidate, taskDeadline, operationGeneration) {
      return createBestEffortProfilePreparer(
        profilePorts(live, route, candidate, operationGeneration),
      )({
        homeUrl: live.options.homeUrl,
        taskDeadline,
        // The check opened its fresh Temporary chat just before this.
        navigate: false,
      });
    },
  };
}
