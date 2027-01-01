import { createPageNotice } from "../chat/notice";
import { embeddedBrowserSelected } from "../ipc/configuration/browser";
import { chatGptAdmissionReady } from "../chat/startup/outcome";
import type {
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../host/boot/environment";
import { configurationFailures } from "../host/startup/failure";
import { hostCells } from "../host/state";
import { createUpdateChannel } from "../host/update/channel";
import { sendFrame } from "../host/quit/lifetime";
import type { DesktopParts } from "./parts";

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
    update: createUpdateChannel(sendFrame),
    cells,
    pageNotice: createPageNotice(),
    ...configurationFailures(cells.desk.configuration.get),
    chatGptTaskAdmissionReady,
    embeddedBrowserEnabled,
    productName: buildIdentity.product,
    bundleId: buildIdentity.bundleId,
    signInSurfaceId: "farol-sign-in",
  };
}

export type DesktopBase = ReturnType<typeof createBase>;
