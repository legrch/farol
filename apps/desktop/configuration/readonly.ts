import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import { ReadConversationPromptSchema } from "../../../src/pkg/product-settings/conversation";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import { buildChatGptReadonlyTaskPrompt } from "../../../src/apps/desktop/chatgpt/readonly";
import { workspaceDeniedPaths } from "../../../src/apps/desktop/workspace-descriptor";
import { BridgeError } from "../bridge/client";
import { promotionBusy } from "../bridge/intent";
import type {
  ChatComputerAdmissionResponse,
  ChatTaskFacts,
} from "../bridge/wire";
import { readAccountFailure } from "../chat/commands";
import { taskFacts } from "../chat/facts";
import { taskFailure, taskReason } from "../chat/prepared";
import { projectReadConversation } from "../chat/projection";
import type {
  ConfigurationChatgptPorts,
  ChatgptConfigurationCommand,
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
  | "operationLedger"
  | "retainedConversation"
  | "desktopAdmission"
  | "readonlyAccountConfirmations"
  | "buildIdentity"
  | "runtimeEnvironment"
  | "configurationFailure"
  | "chatGptConversationAdmissionFailure"
  | "chatGptReadonlyTaskPreview"
  | "discardPreparedReadonlyTask"
  | "withdrawGoReadonlyAdmission"
  | "readonlyAccountCurrent"
  | "selectedWorkspaceFile"
  | "workspaceReadFailure"
  | "captureChatStartupProfile"
  | "preparedTasks"
  | "ReadConversationClient"
  | "ReadAccountConfirmation"
>;

// A preview Go did not take back is for review.
const DISCARD_REFUSED = "CHATGPT_TASK_REQUIRES_REVIEW";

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
    operationLedger,
    retainedConversation,
    desktopAdmission,
    readonlyAccountConfirmations,
    buildIdentity,
    runtimeEnvironment,
    configurationFailure,
    chatGptConversationAdmissionFailure,
    chatGptReadonlyTaskPreview,
    discardPreparedReadonlyTask,
    withdrawGoReadonlyAdmission,
    readonlyAccountCurrent,
    selectedWorkspaceFile,
    workspaceReadFailure,
    captureChatStartupProfile,
    preparedTasks,
    ReadConversationClient,
    ReadAccountConfirmation,
  } = ports;

  const facts = (): ChatTaskFacts =>
    taskFacts(configuration()?.snapshot(), buildIdentity.buildId);

  // Go judges the facts it is given, so an answer about settings that changed
  // under the question is not used.
  async function asked(
    question: Readonly<{ operationId?: string; workspaceId?: string }>,
  ) {
    for (;;) {
      const held = facts();
      const answer = await preparedTasks.current({
        kind: "readonly",
        facts: held,
        ...question,
      });
      if (isDeepStrictEqual(held, facts())) return { facts: held, answer };
    }
  }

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
          const refused = await chatAdmission.refusal();
          if (refused) return configurationFailure(refused);
          const pending = pendingChatGptReadonlyTask();
          const current = await asked({
            workspaceId: command.workspaceId,
            ...(pending ? { operationId: pending.operationId } : {}),
          });
          if (current.answer.status !== "done")
            return configurationFailure(taskFailure(current.answer));
          const verdict = current.answer.value;
          if (verdict.refusal)
            return configurationFailure(taskReason(verdict.refusal));
          const snapshot = configuration()!.snapshot();
          if (snapshot.status !== "ready")
            return configurationFailure("SETTINGS_UNAVAILABLE");
          const workspace = snapshot.settings.computer.workspaces.find(
            (candidate) => candidate.workspaceId === command.workspaceId,
          );
          if (!workspace) return configurationFailure("WORKSPACE_NOT_FOUND");
          if (pending) {
            if (
              retainedConversation.holds(pending.conversationMark) &&
              verdict.stands
            ) {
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
              return configurationFailure(DISCARD_REFUSED);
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
          const closed = await chatAdmission.refusal();
          if (closed) return configurationFailure(closed);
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
          let goAdmission: ChatComputerAdmissionResponse;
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
          const prompt = buildChatGptReadonlyTaskPrompt({
            workspaceLabel: workspace.label,
            relativePath,
            text,
          });
          if (!ReadConversationPromptSchema.safeParse(prompt.text).success) {
            if (!(await withdrawGoReadonlyAdmission(goAdmission)))
              return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
            return configurationFailure("CHATGPT_PROMPT_TOO_LARGE");
          }
          const excludedPaths = workspaceDeniedPaths(workspace);
          // Go holds it under the facts the preparation was begun with.
          const held = await preparedTasks.prepare({
            operationId,
            kind: "readonly",
            workspaceId: workspace.workspaceId,
            facts: current.facts,
          });
          if (held.status !== "done") {
            if (!(await withdrawGoReadonlyAdmission(goAdmission)))
              return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
            // An answer that was lost may have left it held.
            if (held.status === "unknown")
              await preparedTasks.forget(operationId);
            return configurationFailure(taskFailure(held));
          }
          setPendingChatGptReadonlyTask({
            operationId,
            workspaceId: workspace.workspaceId,
            workspaceLabel: workspace.label,
            relativePath,
            bytes,
            goAdmission,
            contextCharacters: prompt.contextCharacters,
            contextTruncated: prompt.contextTruncated,
            excludedPaths,
            prompt: prompt.text,
            expiresAt: held.value.expiresAt,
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
        if (!route || !core)
          return configurationFailure("CHATGPT_ACCOUNT_CONFIRMATION_INVALID");
        const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
        try {
          const refused = await chatAdmission.refusal();
          if (refused) return configurationFailure(refused);
          if (!(await readonlyAccountCurrent(pending, route, core)))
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
          if (command.kind === "chatgpt.inspect-readonly-account")
            await confirmation.inspect();
          else await confirmation.confirm(command.confirmationId);
          if (!(await readonlyAccountCurrent(pending, route, core)))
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
          const refused = await chatAdmission.refusal();
          if (refused) return configurationFailure(refused);
          const pending = pendingChatGptReadonlyTask();
          if (!pending || pending.operationId !== command.operationId) {
            return configurationFailure("CHATGPT_TASK_PREVIEW_NOT_FOUND");
          }
          const current = await asked({
            operationId: pending.operationId,
          });
          if (current.answer.status !== "done")
            return configurationFailure(taskFailure(current.answer));
          const verdict = current.answer.value;
          if (verdict.code) {
            if (verdict.drop) {
              const discarded = await discardPreparedReadonlyTask(pending);
              if (discarded.status !== "done") {
                return configurationFailure(DISCARD_REFUSED);
              }
            }
            return configurationFailure(taskReason(verdict.code));
          }
          // Quit may have claimed while Go was asked.
          if (!operationLedger.open())
            return configurationFailure("CHATGPT_TASK_JOURNAL_FAILED");
          const snapshot = configuration()!.snapshot();
          if (snapshot.status !== "ready")
            return configurationFailure("SETTINGS_UNAVAILABLE");
          // Asked again here: the record may have changed, or stopped being
          // proven, since the preview was made.
          if (!retainedConversation.holds(pending.conversationMark)) {
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(DISCARD_REFUSED);
            }
            return configurationFailure(
              retainedConversation.refusal() ?? "CHATGPT_TASK_PREVIEW_EXPIRED",
            );
          }
          // Nor over a conversation: this preview waits until there is none.
          const running = chatGptConversationAdmissionFailure();
          if (running) return running;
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
            return configurationFailure("CHATGPT_ACCOUNT_CONFIRMATION_INVALID");
          let captured: ReturnType<typeof captureChatStartupProfile>;
          try {
            captured = captureChatStartupProfile({
              environment: runtimeEnvironment,
              e2e: process.env.FAROL_E2E === "1",
              origin: chatGptE2eOrigin(),
              tasks: snapshot.settings.tasks,
            });
          } catch {
            return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
          }
          if (
            !captured ||
            captured.snapshot.configSHA256 !== profile.snapshot.configSHA256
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
                    policy: captured.snapshot.policy,
                    profiles: captured.snapshot.profiles,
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
          const refused = await chatAdmission.refusal();
          if (refused) return configurationFailure(refused);
          const discarded = await discardPreparedReadonlyTask(pending);
          if (discarded.status !== "done")
            return configurationFailure(DISCARD_REFUSED);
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
