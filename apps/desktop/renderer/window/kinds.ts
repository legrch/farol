// The one table from a kind of configuration command to the steps its entity
// takes in it. A kind that is not here has none: it is sent and answered.
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import { converse } from "../chat/conversation/adopt";
import { inspectAccount } from "../chat/direct/adopt";
import { accountStep, cancelTask, prepareTask } from "../chat/readonly/adopt";
import {
  observeSignIn,
  openSurface,
  verify,
  type SurfacePorts,
} from "../chat/session/adopt";
import type { SignIn } from "../chat/session/observation";
import { saveAndConnect, stop } from "../computer/connection/adopt";
import {
  acknowledgeEdit,
  addFolder,
  applyEdit,
  observeEdit,
  prepareEdit,
} from "../computer/folder/adopt";
import type { EditRegistry } from "../computer/folder/edits";
import type { Begin, Command } from "../kit/steps";
import { finishSteps } from "../pages/setup/completion";

export type Kinds = Readonly<{
  [Kind in ProductConfigurationCommand["kind"]]?: Begin<Command<Kind>>;
}>;

export type KindPorts = Omit<SurfacePorts, "signin"> &
  Readonly<{
    signin: SurfacePorts["signin"] &
      Pick<SignIn, "capture" | "startVerification" | "settleVerification">;
    presentBrowser: () => Promise<Intent>;
    edits: EditRegistry;
    /** The receipts the pages still hold. */
    local: (snapshot: WindowSnapshot) => readonly Intent[];
  }>;

/** What a support export saved. */
const exportSupport: Begin<Command<"support.export">> = () => ({
  carries: (evidence) =>
    evidence.kind === "support.exported"
      ? {
          supportFile: {
            fileName: evidence.fileName,
            bytes: evidence.bytes,
            ...(evidence.withoutCore ? { withoutCore: true as const } : {}),
          },
        }
      : {},
});

export function createKinds(ports: KindPorts): Kinds {
  const surface = openSurface(ports);
  return {
    "chatgpt.observe-sign-in": observeSignIn,
    "chatgpt.present-browser": () => ({ instead: ports.presentBrowser }),
    "chatgpt.open-sign-in": surface,
    "chatgpt.open-browser": surface,
    "chatgpt.verify": verify(ports.signin),
    "connector.save-and-connect": saveAndConnect,
    "connector.stop": stop,
    "computer.add-workspace": addFolder,
    "computer.prepare-workspace-edit": prepareEdit(ports.edits),
    "computer.apply-workspace-edit": applyEdit(ports.edits),
    "computer.observe-workspace-edit": observeEdit(ports.edits),
    "computer.ack-workspace-edit": acknowledgeEdit(ports.edits),
    "chatgpt.submit-readonly-task": converse,
    "chatgpt.start-conversation": converse,
    "chatgpt.observe-readonly-conversation": converse,
    "chatgpt.ack-readonly-conversation": converse,
    "chatgpt.follow-readonly-conversation": converse,
    "chatgpt.inspect-chat-account": inspectAccount,
    "chatgpt.prepare-readonly-task": prepareTask,
    "chatgpt.inspect-readonly-account": accountStep,
    "chatgpt.approve-readonly-account": accountStep,
    "chatgpt.cancel-readonly-task": cancelTask,
    "support.export": exportSupport,
    "setup.progress": finishSteps(ports.local),
  };
}
