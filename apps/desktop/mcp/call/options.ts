// What the connector's server is given: the engine ports whose tools it offers,
// and what the process around it lends each call.
import type { ComputerConnectorOpened } from "../../bridge/wire.ts";
import type { NativeRefusalReason } from "../../ipc/operations/refusal.ts";
import type { z } from "zod";
import type { OperationsRecorder } from "../../operations/recorder";
import type { WorkspaceReadDiagnosticSchema } from "../../ipc/operations/row";
import type { ConnectorVerificationBridge } from "../../bridge/computer/verification.ts";
import type { ConnectorMutationBridge } from "../engine/change.ts";
import type { ConnectorProcessBridge } from "../engine/process.ts";
import type { SelectedCodexReadBridge } from "../engine/selected.ts";
import type { HandoffBridge } from "../engine/handoff.ts";
import type { GoComputerMcpLifecycle } from "./lifecycle.ts";

export type GoComputerMcpOptions = Readonly<{
  operations?: OperationsRecorder;
  refreshWorkspaceLabels?: () => Promise<void>;
  /** The owner-visible Setup name of an approved workspace, if known. */
  workspaceLabel?: (workspaceId: string) => string | undefined;
  executionOrigin?: Readonly<{
    buildId: string;
    runtimeId: string;
    backendGeneration?: string;
  }>;
  lifecycle?: GoComputerMcpLifecycle;
  commands?: ComputerConnectorOpened["commands"];
  shellRefusal?: NativeRefusalReason | undefined;
  connectionStatus?: Pick<ConnectorVerificationBridge, "observe">;
  mutations?: Pick<ConnectorMutationBridge, "write" | "edit" | "read">;
  removal?: Pick<ConnectorMutationBridge, "remove">;
  processes?: Pick<ConnectorProcessBridge, "start" | "read" | "cancel">;
  codexRead?: Pick<SelectedCodexReadBridge, "read">;
  handoff?: Pick<HandoffBridge, "serves" | "read" | "effect" | "status">;
  diagnosticLookup?: (
    requestId: string,
    workspaceId: string,
    relativePath: string,
  ) => Promise<
    | {
        status: "found";
        requestId: string;
        diagnostic: z.infer<typeof WorkspaceReadDiagnosticSchema>;
      }
    | { status: "unavailable" | "incomplete" | "not_retained" }
  >;
  onEffectUnknown?: () => void;
}>;
