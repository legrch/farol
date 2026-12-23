import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import { ReadConversationPromptSchema } from "../../../src/pkg/product-settings/conversation";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import {
  MAX_CHATGPT_CONTEXT_CHARACTERS,
  buildChatGptReadonlyTaskPrompt,
} from "../../../src/apps/desktop/chatgpt/readonly";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import {
  workspaceDeniedPaths,
  workspaceDescriptor,
} from "../../../src/apps/desktop/workspace-descriptor";
import { BridgeError } from "../bridge/client";
import { promotionBusy } from "../bridge/intent";
import type { ChatComputerAdmissionResponse } from "../bridge/wire";
import { readAccountFailure } from "../chat/commands";
import { ledgerFailure } from "../chat/ledger";
import { projectReadConversation } from "../chat/projection";
import type {
  ConfigurationChatgptPorts,
  ChatgptConfigurationCommand,
  ReadonlyDiscard,
} from "./ports";

type ReadonlyCommand = Extract<
  ChatgptConfigurationCommand,
  {
    kind:
      | "chatgpt.prepare-readonly-task"
      | "chatgpt.inspect-readonly-account"
      | "chatgpt.approve-readonly-account"
      | "chatgpt.submit-readonly-task"
      | "chatgpt.cancel-readonly-task";
  }
>;

export type ReadonlyPorts = Pick<
  ConfigurationChatgptPorts,
  | "configuration"
  | "chatGptRoute"
  | "chatGptE2eOrigin"
  | "desktopGoCore"
  | "goChatStartupProfile"
  | "goReadonlyConversation"
  | "setGoReadonlyConversation"
  | "pendingChatGptReadonlyTask"
  | "setPendingChatGptReadonlyTask"
  | "pendingChatGptAttachmentTask"
  | "setRecoverableChatGptTask"
  | "setRecoverableChatGptObservationPersisted"
  | "operationLedger"
  | "retainedConversation"
  | "desktopAdmission"
  | "readonlyAccountConfirmations"
  | "buildIdentity"
  | "activeDesktopIdentity"
  | "runtimeEnvironment"
  | "compiledGoCore"
  | "nativeWorkspace"
  | "configurationFailure"
  | "chatGptConversationAdmissionFailure"
  | "retainChatGptConversation"
  | "chatGptAppPreSubmitObservation"
  | "chatGptReadonlyTaskPreview"
  | "discardPreparedReadonlyTask"
  | "withdrawGoReadonlyAdmission"
  | "readonlyAccountCurrent"
  | "selectedWorkspaceFile"
  | "workspaceReadFailure"
  | "captureChatStartupProfile"
  | "ReadConversationClient"
  | "ReadAccountConfirmation"
>;

// A preview Go did not take back is for review; the ledger's answer keeps its
// class.
const discardFailure = (
  discarded: Exclude<ReadonlyDiscard, { status: "done" }>,
) =>
  discarded.status === "kept"
    ? "CHATGPT_TASK_REQUIRES_REVIEW"
    : ledgerFailure(discarded);

export function createChatgptReadonly(ports: ReadonlyPorts) {
  const {
    configuration,
    chatGptRoute,
    chatGptE2eOrigin,
    desktopGoCore,
    goChatStartupProfile,
    goReadonlyConversation,
    setGoReadonlyConversation,
    pendingChatGptReadonlyTask,
    setPendingChatGptReadonlyTask,
    pendingChatGptAttachmentTask,
    setRecoverableChatGptTask,
    setRecoverableChatGptObservationPersisted,
    operationLedger,
    retainedConversation,
    desktopAdmission,
    readonlyAccountConfirmations,
    buildIdentity,
    activeDesktopIdentity,
    runtimeEnvironment,
    compiledGoCore,
    nativeWorkspace,
    configurationFailure,
    chatGptConversationAdmissionFailure,
    retainChatGptConversation,
    chatGptAppPreSubmitObservation,
    chatGptReadonlyTaskPreview,
    discardPreparedReadonlyTask,
    withdrawGoReadonlyAdmission,
    readonlyAccountCurrent,
    selectedWorkspaceFile,
    workspaceReadFailure,
    captureChatStartupProfile,
    ReadConversationClient,
    ReadAccountConfirmation,
  } = ports;

  async function configureReadonly(
    command: ReadonlyCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "chatgpt.prepare-readonly-task": {
        if (goReadonlyConversation())
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        if (!chatGptRoute()) {
          return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
        }
        if (desktopAdmission.occupied("chatgpt-task")) {
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        }
        const conversationFailure = chatGptConversationAdmissionFailure();
        if (conversationFailure) return conversationFailure;
        if (pendingChatGptAttachmentTask()) {
          return configurationFailure("CHATGPT_TASK_PREVIEW_PENDING");
        }
        const conversationMark = retainedConversation.mark();
        let chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
        try {
          const snapshot = configuration()!.snapshot();
          if (snapshot.status !== "ready") {
            return configurationFailure("SETTINGS_UNAVAILABLE");
          }
          if (snapshot.settings.setup.chatgpt.outcomeUnknown) {
            return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
          }
          const chatGptVerification = snapshot.settings.setup.chatgpt.verified;
          if (!chatGptVerification) {
            return configurationFailure("CHATGPT_CONNECTION_NOT_VERIFIED");
          }
          const workspace = snapshot.settings.computer.workspaces.find(
            (candidate) => candidate.workspaceId === command.workspaceId,
          );
          const computerVerification =
            snapshot.settings.setup.computer.verified;
          if (
            !workspace ||
            computerVerification?.workspaceId !== workspace.workspaceId ||
            computerVerification.configRevision !==
              snapshot.settings.computer.generation
          ) {
            return configurationFailure("WORKSPACE_NOT_FOUND");
          }
          const workspaceIdentity = workspace.rootIdentity;
          if (!workspaceIdentity) {
            return configurationFailure("WORKSPACE_VERIFICATION_REQUIRED");
          }
          const pending = pendingChatGptReadonlyTask();
          if (pending) {
            const pendingStillCurrent =
              Date.now() < pending.expiresAt &&
              retainedConversation.holds(pending.conversationMark) &&
              pending.computerGeneration ===
                snapshot.settings.computer.generation &&
              isDeepStrictEqual(
                pending.chatGptVerification,
                chatGptVerification,
              );
            if (pendingStillCurrent) {
              if (pending.workspaceId !== workspace.workspaceId) {
                return configurationFailure("CHATGPT_TASK_PREVIEW_PENDING");
              }
              return ProductConfigurationResultSchema.parse({
                ok: true,
                snapshot,
                evidence: chatGptReadonlyTaskPreview(pending),
              });
            }
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discardFailure(discarded));
            }
          }
          // An open picker holds nothing: the owner may reset meanwhile, and
          // then nothing picked for the old record is previewed.
          const replaced = pendingChatGptReadonlyTask();
          chatAdmission.release();
          const relativePath = await selectedWorkspaceFile(workspace, {
            title: "Choose a text file for the read-only ChatGPT task",
            buttonLabel: "Use Selected File",
          });
          if (relativePath === "cancelled") {
            return configurationFailure("WORKSPACE_FILE_PICKER_CANCELLED");
          }
          if (relativePath === "invalid") {
            return configurationFailure("WORKSPACE_FILE_SELECTION_INVALID");
          }
          if (desktopAdmission.occupied("chatgpt-task")) {
            return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
          }
          chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
          if (!retainedConversation.holds(conversationMark)) {
            return configurationFailure(
              retainedConversation.refusal() ?? "CHATGPT_TASK_PREVIEW_EXPIRED",
            );
          }
          // A conversation may also have been started under the open picker.
          // Its client is pinned, so no task is admitted beside it.
          const started = chatGptConversationAdmissionFailure();
          if (started) return started;
          // Another preparation published while this picker was open.
          if (
            pendingChatGptReadonlyTask() !== replaced ||
            pendingChatGptAttachmentTask()
          ) {
            return configurationFailure("CHATGPT_TASK_PREVIEW_PENDING");
          }
          // The user selected this file for this new pending operation. Bind its
          // identity before the read; demo IDs and settings do not admit a turn.
          const operationId = randomUUID();
          let text: string;
          let bytes: number;
          let goAdmission: ChatComputerAdmissionResponse | undefined;
          if (compiledGoCore !== null) {
            if (!desktopGoCore())
              return configurationFailure("WORKSPACE_READ_FAILED");
            try {
              const observed = await desktopGoCore()!.readForIntent(
                operationId,
                workspace.workspaceId,
                relativePath,
              );
              goAdmission = observed.admission;
              if (observed.result.status !== "ok") {
                if (!(await withdrawGoReadonlyAdmission(goAdmission)))
                  return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
                return workspaceReadFailure(
                  observed.result.code ?? "WORKSPACE_READ_FAILED",
                );
              }
              text = observed.result.data.text;
              bytes = Number(observed.result.data.bytes);
            } catch {
              // No TS/Python fallback or fresh key after a possibly effective
              // Go admission. The exact Go owner remains fenced for inspection.
              return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
            }
          } else {
            // Explicit legacy build only. This branch is never an error fallback.
            const workspaceResult = await nativeWorkspace.execute({
              workspace: workspaceDescriptor(workspace, workspaceIdentity),
              operation: { kind: "workspace.read", relativePath },
            });
            if (!workspaceResult.ok)
              return workspaceReadFailure(workspaceResult.error.code);
            if (workspaceResult.value.kind !== "workspace.text")
              return configurationFailure("WORKSPACE_VERIFICATION_FAILED");
            text = workspaceResult.value.text;
            bytes = workspaceResult.value.bytes;
          }
          const prompt = buildChatGptReadonlyTaskPrompt({
            workspaceLabel: workspace.label,
            relativePath,
            text,
          });
          if (
            goAdmission &&
            !ReadConversationPromptSchema.safeParse(prompt.text).success
          ) {
            if (!(await withdrawGoReadonlyAdmission(goAdmission)))
              return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
            return configurationFailure("CHATGPT_PROMPT_TOO_LARGE");
          }
          const expiresAt = Date.now() + 10 * 60_000;
          const excludedPaths = workspaceDeniedPaths(workspace);
          if (goAdmission === undefined) {
            const prepared = await operationLedger.prepare(
              null,
              operationId,
              "readonly",
            );
            if (prepared.status !== "done") {
              if (!(await withdrawGoReadonlyAdmission(goAdmission)))
                return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
              return configurationFailure(ledgerFailure(prepared));
            }
          }
          setPendingChatGptReadonlyTask({
            operationId,
            workspaceId: workspace.workspaceId,
            workspaceLabel: workspace.label,
            computerGeneration: snapshot.settings.computer.generation,
            relativePath,
            bytes,
            ...(goAdmission ? { goAdmission } : {}),
            contextCharacters: prompt.contextCharacters,
            contextTruncated: prompt.contextTruncated,
            excludedPaths,
            prompt: prompt.text,
            chatGptVerification,
            expiresAt,
            conversationMark,
          });
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot,
            evidence: chatGptReadonlyTaskPreview(pendingChatGptReadonlyTask()!),
          });
        } finally {
          chatAdmission.release();
        }
      }
      case "chatgpt.inspect-readonly-account":
      case "chatgpt.approve-readonly-account": {
        const pending = pendingChatGptReadonlyTask();
        const route = chatGptRoute();
        const core = desktopGoCore();
        if (desktopAdmission.occupied("chatgpt-task"))
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        if (!pending || pending.operationId !== command.operationId)
          return configurationFailure("CHATGPT_TASK_PREVIEW_NOT_FOUND");
        if (
          !route ||
          !core ||
          !pending.goAdmission ||
          !readonlyAccountCurrent(pending, route, core)
        )
          return configurationFailure("CHATGPT_ACCOUNT_CONFIRMATION_INVALID");
        let confirmation = readonlyAccountConfirmations.get(pending);
        if (
          !confirmation &&
          command.kind === "chatgpt.inspect-readonly-account"
        ) {
          confirmation = new ReadAccountConfirmation({
            admission: pending.goAdmission,
            current: () => readonlyAccountCurrent(pending, route, core),
            read: () => route.observeAccount(),
            approve: (input) => core.approveReadAccount(input),
          });
          readonlyAccountConfirmations.set(pending, confirmation);
        }
        if (!confirmation)
          return configurationFailure("CHATGPT_ACCOUNT_CONFIRMATION_INVALID");
        const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
        try {
          if (command.kind === "chatgpt.inspect-readonly-account")
            await confirmation.inspect();
          else await confirmation.confirm(command.confirmationId);
          if (!readonlyAccountCurrent(pending, route, core))
            return configurationFailure(
              command.kind === "chatgpt.inspect-readonly-account"
                ? "CHATGPT_ACCOUNT_CONFIRMATION_INVALID"
                : "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED",
            );
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot: configuration()?.snapshot(),
            evidence: chatGptReadonlyTaskPreview(pending),
          });
        } catch (error) {
          return configurationFailure(readAccountFailure(command, error));
        } finally {
          chatAdmission.release();
        }
      }
      case "chatgpt.submit-readonly-task": {
        if (!chatGptRoute()) {
          return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
        }
        const chatAdmission = desktopAdmission.acquire("chatgpt-task");
        if (!chatAdmission)
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        try {
          const pending = pendingChatGptReadonlyTask();
          if (!pending || pending.operationId !== command.operationId) {
            return configurationFailure("CHATGPT_TASK_PREVIEW_NOT_FOUND");
          }
          if (Date.now() >= pending.expiresAt) {
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discardFailure(discarded));
            }
            return configurationFailure("CHATGPT_TASK_PREVIEW_EXPIRED");
          }
          const snapshot = configuration()!.snapshot();
          if (snapshot.status !== "ready") {
            return configurationFailure("SETTINGS_UNAVAILABLE");
          }
          if (snapshot.settings.setup.chatgpt.outcomeUnknown) {
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discardFailure(discarded));
            }
            return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
          }
          if (
            !isDeepStrictEqual(
              snapshot.settings.setup.chatgpt.verified,
              pending.chatGptVerification,
            )
          ) {
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discardFailure(discarded));
            }
            return configurationFailure("CHATGPT_CONNECTION_NOT_VERIFIED");
          }
          const workspace = snapshot.settings.computer.workspaces.find(
            (candidate) => candidate.workspaceId === pending.workspaceId,
          );
          const computerVerification =
            snapshot.settings.setup.computer.verified;
          if (
            !workspace ||
            snapshot.settings.computer.generation !==
              pending.computerGeneration ||
            computerVerification?.workspaceId !== pending.workspaceId ||
            computerVerification.configRevision !== pending.computerGeneration
          ) {
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discardFailure(discarded));
            }
            return configurationFailure("WORKSPACE_VERIFICATION_REQUIRED");
          }
          // Asked again here: the record may have changed, or stopped being
          // proven, since the preview was made.
          if (!retainedConversation.holds(pending.conversationMark)) {
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discardFailure(discarded));
            }
            return configurationFailure(
              retainedConversation.refusal() ?? "CHATGPT_TASK_PREVIEW_EXPIRED",
            );
          }
          // Nor over a conversation: this preview waits until there is none.
          const running = chatGptConversationAdmissionFailure();
          if (running) return running;
          if (pending.goAdmission) {
            if (!ReadConversationPromptSchema.safeParse(pending.prompt).success)
              return configurationFailure("CHATGPT_PROMPT_TOO_LARGE");
            const core = desktopGoCore();
            const profile = goChatStartupProfile();
            if (!core || !profile)
              return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
            if (
              readonlyAccountConfirmations.get(pending)?.projection()?.state !==
              "approved"
            )
              return configurationFailure(
                "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
              );
            let current: ReturnType<typeof captureChatStartupProfile>;
            try {
              current = captureChatStartupProfile({
                environment: runtimeEnvironment,
                e2e: process.env.FAROL_E2E === "1",
                origin: chatGptE2eOrigin(),
                tasks: snapshot.settings.tasks,
              });
            } catch {
              return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
            }
            if (
              !current ||
              current.snapshot.configSHA256 !== profile.snapshot.configSHA256
            )
              return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
            const client = new ReadConversationClient(
              {
                resolve: (input) => core.resolveReadIntent(input),
                promote: (input) => core.promoteReadIntent(input),
              },
              core.chat,
            );
            const admission = pending.goAdmission;
            const start = Promise.resolve().then(
              async (): Promise<ProductConfigurationResult> => {
                try {
                  const projection = await client.start(
                    {
                      admission,
                      policy: current.snapshot.policy,
                      profiles: current.snapshot.profiles,
                      requested: {},
                    },
                    pending.prompt,
                  );
                  return ProductConfigurationResultSchema.parse({
                    ok: true,
                    snapshot: configuration()!.snapshot(),
                    evidence: projectReadConversation(
                      pending.operationId,
                      projection,
                    ),
                  });
                } catch (error) {
                  if (promotionBusy(error)) {
                    // Nothing was staged, queued or sent. Forget this client so
                    // the next click runs every check again, unless the stored
                    // conversation is no longer the one this attempt stored.
                    if (goReadonlyConversation() === conversation)
                      setGoReadonlyConversation(null);
                    return configurationFailure("CHATGPT_CONVERSATION_BUSY");
                  }
                  return configurationFailure(
                    error instanceof BridgeError && error.state === "refused"
                      ? "CHATGPT_CONVERSATION_REFUSED"
                      : "CHATGPT_CONVERSATION_UNCONFIRMED",
                  );
                } finally {
                  chatAdmission.release();
                }
              },
            );
            // Publish the original attempt before any await so repeated IPC cannot
            // mint another promotion or Send after a lost renderer reply.
            const conversation = {
              pending,
              operationId: pending.operationId,
              core,
              client,
              start,
            };
            setGoReadonlyConversation(conversation);
            return await start;
          }
          const permit = await operationLedger.permit(
            null,
            pending.operationId,
          );
          if (permit.status !== "done") {
            // An intent that may be stored is not asked for again.
            if (permit.status === "unknown")
              setPendingChatGptReadonlyTask(null);
            return configurationFailure(ledgerFailure(permit));
          }

          setPendingChatGptReadonlyTask(null);
          let task: Awaited<ReturnType<ChatGptRoute["runReadonlyTask"]>>;
          try {
            task = await chatGptRoute()!.runReadonlyTask(pending.prompt, [], {
              beforeSend: () =>
                operationLedger.open() &&
                retainedConversation.holds(pending.conversationMark),
            });
          } catch {
            task = {
              state: "outcome_unknown",
              code: "CHATGPT_TASK_ERROR",
              deltaCount: 0,
              observedCharacters: 0,
            };
          }
          const journalResult = {
            state: task.state,
            code: task.code,
            deltaCount: task.deltaCount,
            observedCharacters: task.observedCharacters,
          } as const;
          const conversationContinuity = await retainChatGptConversation(
            pending.operationId,
            task.state,
          );
          const retained = await operationLedger.retain(
            null,
            pending.operationId,
            journalResult,
            false,
          );
          if (retained.status === "done") {
            setRecoverableChatGptTask(retained.value);
          } else {
            const unknown = await configuration()!.recordChatGptObservation({
              state: "outcome_unknown",
            });
            if (!unknown.ok) {
              return ProductConfigurationResultSchema.parse(unknown);
            }
            return ProductConfigurationResultSchema.parse({
              ...unknown,
              evidence: {
                kind: "chatgpt.task-recovery",
                operationId: pending.operationId,
                taskKind: "readonly",
                state: "outcome_unknown",
                code: "CHATGPT_TASK_RESULT_PERSIST_FAILED",
                deltaCount: task.deltaCount,
                observedCharacters: task.observedCharacters,
                attachmentCount: 0,
                totalBytes: 0,
                stagingCleanup: null,
                conversationContinuity,
                redelivered: false,
                deliveryAckRequired: false,
              },
            });
          }
          const observation =
            task.state === "completed"
              ? {
                  state: "authenticated" as const,
                  profile: "chatgpt.app-partition/1",
                  runtimeGeneration: `${activeDesktopIdentity.chatGptPartition}:${buildIdentity.buildId}`,
                  buildId: buildIdentity.buildId,
                  protocol: "chatgpt-page-readonly-task/1",
                }
              : task.state === "not_authenticated"
                ? { state: "signed_out" as const }
                : task.state === "outcome_unknown"
                  ? { state: "outcome_unknown" as const }
                  : task.code === "CHATGPT_PAGE_UNREACHABLE"
                    ? { state: "unreachable" as const }
                    : (chatGptAppPreSubmitObservation(task.code) ?? {
                        state: "unsupported" as const,
                      });
          const recorded =
            await configuration()!.recordChatGptObservation(observation);
          if (!recorded.ok) {
            return ProductConfigurationResultSchema.parse(recorded);
          }
          setRecoverableChatGptObservationPersisted(true);
          return ProductConfigurationResultSchema.parse({
            ...recorded,
            evidence: {
              kind: "chatgpt.readonly-task",
              operationId: pending.operationId,
              state: task.state,
              code: task.code,
              workspaceId: pending.workspaceId,
              relativePath: pending.relativePath,
              bytes: pending.bytes,
              contextCharacters: pending.contextCharacters,
              contextLimit: MAX_CHATGPT_CONTEXT_CHARACTERS,
              contextTruncated: pending.contextTruncated,
              deltaCount: task.deltaCount,
              observedCharacters: task.observedCharacters,
              conversationContinuity,
              redelivered: false,
              deliveryAckRequired: true,
            },
          });
        } finally {
          // Also covers preparation exits before the existing dispatch finalizer.
          // Release is identity-bound: a repeated release cannot clear a successor.
          chatAdmission.release();
        }
      }
      case "chatgpt.cancel-readonly-task": {
        const conversation = goReadonlyConversation();
        if (
          conversation?.pending?.operationId === command.operationId &&
          !conversation.client.canWithdrawAdmission()
        )
          return configurationFailure("CHATGPT_CONVERSATION_REFUSED");
        if (desktopAdmission.occupied("chatgpt-task")) {
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        }
        if (
          !pendingChatGptReadonlyTask() ||
          pendingChatGptReadonlyTask()!.operationId !== command.operationId
        ) {
          return configurationFailure("CHATGPT_TASK_PREVIEW_NOT_FOUND");
        }
        const pending = pendingChatGptReadonlyTask()!;
        const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
        try {
          const discarded = await discardPreparedReadonlyTask(pending);
          if (discarded.status !== "done")
            return configurationFailure(discardFailure(discarded));
          if (
            conversation?.pending === pending &&
            goReadonlyConversation() === conversation
          )
            setGoReadonlyConversation(null);
        } finally {
          chatAdmission.release();
        }
        return ProductConfigurationResultSchema.parse({
          ok: true,
          snapshot: configuration()!.snapshot(),
        });
      }
    }
  }

  return Object.freeze({ configureReadonly });
}
