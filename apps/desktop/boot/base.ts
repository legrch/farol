import { createPageNotice } from "../chat/notice";
import { embeddedBrowserSelected } from "../../../src/pkg/product-settings/browser";
import { chatGptAdmissionReady } from "../chat/outcome";
import type {
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../host/environment";
import { configurationFailures } from "../host/failure";
import { hostCells } from "../host/state";
import type { DesktopParts } from "./parts";
import { CHATGPT_MODEL_ID } from "../../../src/pkg/model-route/contract";

// What every composition step reads: the entry's inputs, the host cells and the
// few answers that depend on nothing else.

export type DesktopInputs = Readonly<{
  /** The directory of the running bundle. */
  directory: string;
  declarations: ReturnType<typeof readCompiledDeclarations>;
  environment: ReturnType<typeof readDesktopEnvironment>;
  parts: DesktopParts;
}>;

export function createBase(inputs: DesktopInputs) {
  const { buildIdentity, runtimeEnvironment, demoMode, legacySetupTestMode } =
    inputs.environment;
  const cells = hostCells(inputs.environment.expectedTasks[0]?.taskId ?? "");

  function chatGptTaskAdmissionReady(): boolean {
    return chatGptAdmissionReady(cells.desk.configuration.get());
  }

  function embeddedBrowserEnabled(): boolean {
    return embeddedBrowserSelected({
      environment: runtimeEnvironment,
      demoMode,
      legacySetupTestMode,
    });
  }

  return {
    ...inputs,
    cells,
    pageNotice: createPageNotice(),
    ...configurationFailures(cells.desk.configuration.get),
    chatGptTaskAdmissionReady,
    embeddedBrowserEnabled,
    productName: buildIdentity.product,
    bundleId: buildIdentity.bundleId,
    contextOwnerId: "owner-desktop",
    contextProviderProfileId: "profile-isolated-farol",
    // The model that an earlier version bound a task's stored context to.
    contextModel: CHATGPT_MODEL_ID,
    signInSurfaceId: "farol-sign-in",
  };
}

export type DesktopBase = ReturnType<typeof createBase>;
