import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import { workspaceDeniedPaths } from "./computer/denied";
import { readSubmission } from "../bridge/chat/readonly";
import type {
  DiscardDecision,
  ReadPreviewDecision,
} from "../ipc/configuration/result";
import { BridgeError } from "../bridge/errors";
import type { ChatStarted, ChatTaskFacts } from "../bridge/wire";
import { readAccountFailure } from "../chat/account/commands";
import { taskFacts } from "../chat/task/facts";
import { readonlyReason, taskFailure, taskReason } from "../chat/task/prepared";
import { projectReadConversation } from "../chat/history/projection";
import type {
  ConfigurationChatgptPorts,
  ChatgptConfigurationCommand,
  PendingChatGptReadonlyTask,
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
  | "connectorServing"
  | "chatGptE2eOrigin"
  | "desktopGoCore"
  | "goChatStartupProfile"
  | "goReadonlyConversation"
  | "setGoReadonlyConversation"
  | "pendingChatGptReadonlyTask"
  | "setPendingChatGptReadonlyTask"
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
  | "readonlyAccountCurrent"
  | "selectedWorkspaceFile"
  | "workspaceReadFailure"
  | "captureChatStartupProfile"
  | "preparedTasks"
  | "ReadConversationClient"
  | "ReadAccountConfirmation"
>;

export function createChatgptReadonly(ports: ReadonlyPorts) {
  const {
    configuration,
    chatGptRoute,
    connectorServing,
    chatGptE2eOrigin,
    desktopGoCore,
    goChatStartupProfile,
    goReadonlyConversation,
    setGoReadonlyConversation,
    pendingChatGptReadonlyTask,
    setPendingChatGptReadonlyTask,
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
    readonlyAccountCurrent,
    selectedWorkspaceFile,
    workspaceReadFailure,
    captureChatStartupProfile,
    preparedTasks,
    ReadConversationClient,
    ReadAccountConfirmation,
  } = ports;

  // A withdrawal under review has no conversation client, but it must
  // still prevent a new submit for this exact preview.
  const reviewing = new WeakSet<PendingChatGptReadonlyTask>();

  function previewFailure(
    {
      operationId,
      attemptId,
    }: Extract<ReadonlyCommand, { kind: "chatgpt.submit-readonly-task" }>,
    next: ReadPreviewDecision["next"],
    code: Parameters<typeof configurationFailure>[0],
  ): ProductConfigurationResult {
    // Reserve the dedicated busy reply for the writer's answered refusal.
    // A name on an envelope or a dropped preview does not prove that.
    const result = configurationFailure(
      code === "CHATGPT_CONVERSATION_BUSY" && next !== "busy"
        ? "CHATGPT_CONVERSATION_REFUSED"
        : code,
    );
    return result.ok
      ? result
      : { ...result, readPreview: { operationId, attemptId, next } };
  }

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

  // The owner's reason, or the file's own.
  function unprepared(code: string): ProductConfigurationResult {
    const reason = readonlyReason(code);
    if (reason) return configurationFailure(reason);
    return code.startsWith("CHATGPT_")
      ? configurationFailure("CHATGPT_TASK_JOURNAL_FAILED")
      : workspaceReadFailure(code);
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
            reviewing.add(pending);
            const discarded = await discardPreparedReadonlyTask(pending);
            if (discarded.status !== "done") {
              return configurationFailure(discarded.code);
            }
          }
          // Refused while a connector runs or starts: a preview publishes the
          // approval again, and the connector's core serves only the one it
          // began with. This is the early answer; Go decides.
          if (connectorServing())
            return configurationFailure("CONNECTOR_STOP_REQUIRED");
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
          if (pendingChatGptReadonlyTask() !== replaced) {
            return configurationFailure("CHATGPT_TASK_PREVIEW_PENDING");
          }
          // A connector may have begun under the open picker too.
          if (connectorServing())
            return configurationFailure("CONNECTOR_STOP_REQUIRED");
          const core = desktopGoCore();
          if (!core) return configurationFailure("SETTINGS_UNAVAILABLE");
          if (!operationLedger.open())
            return configurationFailure("CHATGPT_TASK_JOURNAL_FAILED");
          // The user selected this file for this new pending operation. Go
          // admits it, reads the file and holds the preview under the facts the
          // preparation was begun with, in one command that is sent once.
          const operationId = randomUUID();
          let held: Awaited<ReturnType<typeof core.prepareReadonlyTask>>;
          try {
            held = await core.prepareReadonlyTask({
              operationId,
              // Go takes back a preview that is not shown, so one that is has to
              // be named.
              ...(replaced && { shownId: replaced.operationId }),
              workspaceId: workspace.workspaceId,
              workspaceLabel: workspace.label,
              relativePath,
              facts: current.facts,
            });
          } catch {
            return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
          }
          if (held.status === "unknown")
            return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
          if (held.status === "refused") return unprepared(held.code);
          const prepared: PendingChatGptReadonlyTask = {
            operationId,
            workspaceId: workspace.workspaceId,
            workspaceLabel: workspace.label,
            relativePath,
            bytes: Number(held.value.bytes),
            contextCharacters: held.value.contextCharacters,
            excludedPaths: workspaceDeniedPaths(workspace),
            expiresAt: held.value.expiresAt,
            conversationMark,
          };
          // Quit claimed meanwhile: no preview is kept.
          if (!operationLedger.open()) {
            const discarded = await discardPreparedReadonlyTask(prepared);
            return configurationFailure(
              discarded.status === "done"
                ? "CHATGPT_TASK_JOURNAL_FAILED"
                : discarded.code,
            );
          }
          setPendingChatGptReadonlyTask(prepared);
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot,
            evidence: chatGptReadonlyTaskPreview(prepared),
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
              current: () => readonlyAccountCurrent(pending, route, core),
              read: () => route.observeAccount(),
              approve: (input) =>
                core.readonlyTask.approve({
                  operationId: pending.operationId,
                  ...input,
                }),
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
          if (reviewing.has(pending))
            return previewFailure(
              command,
              "review",
              "CHATGPT_TASK_REQUIRES_REVIEW",
            );
          if (!operationLedger.open())
            return configurationFailure("CHATGPT_TASK_JOURNAL_FAILED");
          const snapshot = configuration()!.snapshot();
          if (snapshot.status !== "ready")
            return configurationFailure("SETTINGS_UNAVAILABLE");
          // Not over a conversation: this preview waits until there is none.
          const running = chatGptConversationAdmissionFailure();
          if (running) return running;
          const core = desktopGoCore();
          const profile = goChatStartupProfile();
          if (!core || !profile)
            return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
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
          const client = new ReadConversationClient(core.chat);
          const held = facts();
          let decision: ReturnType<typeof readSubmission> | undefined;
          const saved = retainedConversation.holds(pending.conversationMark);
          const confirmed =
            readonlyAccountConfirmations.get(pending)?.projection()?.state ===
            "approved";
          // Go judges the preview, takes the model, queues the turn and sends
          // it, in one command that is sent once.
          const submit = async (): Promise<ChatStarted> => {
            const answer = await core.readonlyTask.submit({
              operationId: pending.operationId,
              facts: held,
              saved,
              confirmed,
              policy: captured.snapshot.policy,
              profiles: captured.snapshot.profiles,
              requested: {},
            });
            decision = readSubmission(answer);
            if (decision.next === "unknown")
              throw new BridgeError(
                "unknown",
                "CHATGPT_CONVERSATION_UNCONFIRMED",
              );
            if (decision.next !== "started")
              throw new BridgeError("refused", decision.code);
            const { started } = decision;
            if (started.handle.binding.taskId !== pending.operationId)
              throw new BridgeError("unknown", "read_chat_owner_crossed");
            return started;
          };
          const start = Promise.resolve().then(
            async (): Promise<ProductConfigurationResult> => {
              try {
                const projection = await client.start(submit);
                return ProductConfigurationResultSchema.parse({
                  ok: true,
                  snapshot: configuration()!.snapshot(),
                  evidence: projectReadConversation(
                    pending.operationId,
                    projection,
                  ),
                });
              } catch (error) {
                if (decision?.next === "started")
                  return previewFailure(
                    command,
                    "given",
                    "CHATGPT_CONVERSATION_UNCONFIRMED",
                  );
                if (!decision || decision.next === "unknown")
                  return configurationFailure(
                    error instanceof BridgeError && error.state === "refused"
                      ? "CHATGPT_CONVERSATION_REFUSED"
                      : "CHATGPT_CONVERSATION_UNCONFIRMED",
                  );
                const { next, code } = decision;
                if (next === "review") reviewing.add(pending);
                if (
                  next === "dropped" &&
                  pendingChatGptReadonlyTask() === pending
                )
                  setPendingChatGptReadonlyTask(null);
                if (goReadonlyConversation() === conversation)
                  setGoReadonlyConversation(null);
                const reason = readonlyReason(code);
                const refusal =
                  (saved || reason === "CHATGPT_TASK_REQUIRES_REVIEW"
                    ? null
                    : retainedConversation.refusal()) ??
                  reason ??
                  "CHATGPT_TASK_JOURNAL_FAILED";
                return previewFailure(
                  command,
                  refusal === code || next === "dropped" ? next : "preserved",
                  refusal,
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
        const refusal = (
          code: Parameters<typeof configurationFailure>[0],
          next: DiscardDecision["next"],
        ): ProductConfigurationResult => {
          const result = configurationFailure(code);
          return result.ok
            ? result
            : {
                ...result,
                discard: { operationId: command.operationId, next },
              };
        };
        const pending = pendingChatGptReadonlyTask();
        if (desktopAdmission.occupied("chatgpt-task")) {
          if (conversation?.pending?.operationId === command.operationId)
            return refusal("CHATGPT_CONVERSATION_REFUSED", "blocked");
          return pending?.operationId === command.operationId
            ? refusal("CHATGPT_TASK_IN_PROGRESS", "again")
            : configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        }
        if (pending?.operationId !== command.operationId)
          return refusal("CHATGPT_TASK_PREVIEW_NOT_FOUND", "blocked");
        const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
        try {
          const refused = await chatAdmission.refusal();
          if (refused) return refusal(refused, "again");
          reviewing.add(pending);
          const discarded = await discardPreparedReadonlyTask(pending);
          if (discarded.status !== "done")
            return discarded.next
              ? refusal(discarded.code, discarded.next)
              : configurationFailure(discarded.code);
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
