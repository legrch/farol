import type { BrowserWindow } from "electron";
import type { ChatGptRoute } from "../chatgpt/route";
import type { ProductConfigurationService } from "./product";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { DesktopAuthority } from "../host/computer/authority";
import type { AuthorityCommands } from "./computer/authority";
import type { OperationsStore } from "../operations/store";
import type { ConnectorHost } from "../connector/assembly";
import type { connectorCells } from "../host/state";
import type { recoveryCells, signInCells } from "../host/state";
import type { ProductConfigurationResult } from "../ipc/configuration/contract";
import type { createConfigurationChatgpt } from "./chatgpt";
import type { createConfigurationConnector } from "./connector/commands";
import type { createConfigurationDeep } from "./chatgpt/deep";
import type { FolderCommandPorts } from "./computer/folder";
import type { createConfigurationHost } from "./computer/host";
import type { createConfigurationModel } from "./model/commands";
import type { createConfigurationObserved } from "./observed";
import type { createConfigurationSupport } from "./support/commands";
type PortsOf<Factory extends (ports: never) => unknown> =
  Parameters<Factory>[0];

type Chatgpt = PortsOf<typeof createConfigurationChatgpt>;
type Connector = PortsOf<typeof createConfigurationConnector>;
type Deep = PortsOf<typeof createConfigurationDeep>;
type Host = PortsOf<typeof createConfigurationHost>;
type Model = PortsOf<typeof createConfigurationModel>;
type Observed = PortsOf<typeof createConfigurationObserved>;
type Support = PortsOf<typeof createConfigurationSupport>;

type Constants = { SIGN_IN_WINDOW_TITLE: string };

export type ConfigurationAssemblyPorts = Readonly<
  Constants &
    Pick<
      Chatgpt,
      | "chatGptE2eOrigin"
      | "goChatStartupProfile"
      | "setDirectChatStart"
      | "setGoReadonlyConversation"
      | "setPendingChatGptReadonlyTask"
      | "chatGptSignInBlocked"
      | "readonlyAccountConfirmations"
      | "applyLayout"
      | "chatGptConversationContinuity"
      | "retainChatGptConversation"
      | "chatGptJournalObservation"
      | "chatGptReadonlyTaskPreview"
      | "discardPreparedReadonlyTask"
      | "readonlyAccountCurrent"
      | "operationLedger"
      | "preparedTasks"
      | "retainedConversation"
    > &
    Pick<
      FolderCommandPorts,
      | "selectedWorkspace"
      | "pickedWorkspaceFile"
      | "getPreviewedEdit"
      | "setPreviewedEdit"
    > &
    Pick<Chatgpt, "selectedWorkspaceFile" | "workspaceReadFailure"> &
    Pick<
      Host,
      | "selectedCodexExecutable"
      | "e2eCodexExecutable"
      | "reverifyDiscoveredCandidate"
    > &
    Pick<
      Connector,
      "e2eTunnelClientExecutable" | "verifyTunnelClientExecutable" | "directory"
    > &
    Pick<Model, "farolModelCodexConfigPath"> &
    Pick<
      Support,
      | "selectedSupportExportTarget"
      | "productTasksState"
      | "runtime"
      | "runtimeState"
      | "taskSurfaceFailures"
      | "openExternal"
    > &
    Pick<Deep, "section" | "shellOverlay" | "currentSurfaceLayout"> &
    Pick<
      Observed,
      | "deepTestAcknowledgements"
      | "deepTestRequests"
      | "readonlyAccountCommands"
      | "lostChat"
    > & {
      /** The connector host this one drives; see connector/assembly. */
      connector: ConnectorHost;
      connectorState: ReturnType<typeof connectorCells>;
      desktopAuthority: DesktopAuthority;
      authorityCommands: AuthorityCommands;
      recovery: ReturnType<typeof recoveryCells>;
      signIn: ReturnType<typeof signInCells>;
      env: NodeJS.ProcessEnv;
      configuration: () => ProductConfigurationService | null;
      desktopGoCore: () => DesktopGoCore | null;
      supportWithoutCore: Support["supportWithoutCore"];
      supportHostFacts: Support["hostFacts"];
      window: () => BrowserWindow | null;
      chatGptRoute: () => ChatGptRoute | null;
      directChatStart: () => ReturnType<Chatgpt["directChatStart"]>;
      goReadonlyConversation: () => ReturnType<
        Chatgpt["goReadonlyConversation"]
      >;
      pendingChatGptReadonlyTask: () => ReturnType<
        Chatgpt["pendingChatGptReadonlyTask"]
      >;
      selectedTaskId: () => string;
      browserHomeSurfaceOpen: () => boolean;
      setBrowserHomeSurfaceOpen: (value: boolean) => void;
      desktopAdmission: DesktopAdmission;
      liveTaskRoutes: Map<string, ChatGptRoute>;
      buildIdentity: Chatgpt["buildIdentity"] & Support["buildIdentity"];
      runtimeEnvironment: Chatgpt["runtimeEnvironment"];
      activeDesktopIdentity: Chatgpt["activeDesktopIdentity"];
      operationsStore: () => OperationsStore;
      configurationFailure: (
        code: Extract<ProductConfigurationResult, { ok: false }>["error"],
        connectorAttempt?: Extract<
          ProductConfigurationResult,
          { ok: false }
        >["connectorAttempt"],
      ) => ProductConfigurationResult;
      embeddedBrowserEnabled: () => boolean;
      chatGptConversationAdmissionFailure: () => ProductConfigurationResult | null;
    }
>;
