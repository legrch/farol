import { randomUUID } from "node:crypto";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { StagedChatGptAttachments } from "../../../src/apps/desktop/chatgpt/staging";
import { buildChatGptAttachmentTaskPrompt } from "../../../src/apps/desktop/chatgpt/readonly";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { ChatTaskFacts } from "../bridge/wire";
import { taskFacts } from "../chat/facts";
import { ledgerFailure } from "../chat/ledger";
import { taskFailure, taskReason } from "../chat/prepared";
import type {
  ConfigurationChatgptPorts,
  ChatgptConfigurationCommand,
} from "./ports";

type AttachmentCommand = Extract<
  ChatgptConfigurationCommand,
  {
    kind:
      | "chatgpt.prepare-attachment-task"
      | "chatgpt.submit-attachment-task"
      | "chatgpt.cancel-attachment-task";
  }
>;

export type AttachmentPorts = Pick<
  ConfigurationChatgptPorts,
  | "configuration"
  | "chatGptRoute"
  | "pendingChatGptReadonlyTask"
  | "pendingChatGptAttachmentTask"
  | "setPendingChatGptAttachmentTask"
  | "setRecoverableChatGptTask"
  | "setRecoverableChatGptObservationPersisted"
  | "operationLedger"
  | "retainedConversation"
  | "desktopAdmission"
  | "buildIdentity"
  | "activeDesktopIdentity"
  | "configurationFailure"
  | "chatGptConversationAdmissionFailure"
  | "retainChatGptConversation"
  | "chatGptAppPreSubmitObservation"
  | "chatGptAttachmentTaskPreview"
  | "selectedChatGptAttachmentPaths"
  | "preparedTasks"
>;

export function createChatgptAttachment(ports: AttachmentPorts) {
  const {
    configuration,
    chatGptRoute,
    pendingChatGptReadonlyTask,
    pendingChatGptAttachmentTask,
    setPendingChatGptAttachmentTask,
    setRecoverableChatGptTask,
    setRecoverableChatGptObservationPersisted,
    operationLedger,
    retainedConversation,
    desktopAdmission,
    buildIdentity,
    activeDesktopIdentity,
    configurationFailure,
    chatGptConversationAdmissionFailure,
    retainChatGptConversation,
    chatGptAppPreSubmitObservation,
    chatGptAttachmentTaskPreview,
    selectedChatGptAttachmentPaths,
    preparedTasks,
  } = ports;

  const facts = (): ChatTaskFacts =>
    taskFacts(configuration()?.snapshot(), buildIdentity.buildId);

  const question = (operationId?: string) =>
    preparedTasks.current({
      kind: "attachment",
      facts: facts(),
      ...(operationId === undefined ? {} : { operationId }),
    });

  // A preview that will not be sent: its copies and its record are given up. A
  // record that was not discarded is what the owner is told of.
  async function giveUp(
    operationId: string,
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ): Promise<ProductConfigurationResult> {
    setPendingChatGptAttachmentTask(null);
    const cancelled = await preparedTasks.cancel(operationId, false);
    return configurationFailure(
      cancelled.status === "done" ? code : ledgerFailure(cancelled),
    );
  }

  async function configureAttachment(
    command: AttachmentCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "chatgpt.prepare-attachment-task": {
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
          const existing = pendingChatGptAttachmentTask();
          // What Go holds the preview under is what was read before the picker.
          const held = facts();
          const current = await preparedTasks.current({
            kind: "attachment",
            facts: held,
            ...(existing ? { operationId: existing.operationId } : {}),
          });
          if (current.status !== "done")
            return configurationFailure(taskFailure(current));
          const verdict = current.value;
          if (verdict.refusal)
            return configurationFailure(taskReason(verdict.refusal));
          if (pendingChatGptReadonlyTask()) {
            return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_PENDING");
          }
          const snapshot = configuration()!.snapshot();
          if (existing) {
            if (
              retainedConversation.holds(existing.conversationMark) &&
              verdict.stands
            ) {
              return ProductConfigurationResultSchema.parse({
                ok: true,
                snapshot,
                evidence: chatGptAttachmentTaskPreview(existing),
              });
            }
            setPendingChatGptAttachmentTask(null);
            const cancelled = await preparedTasks.cancel(
              existing.operationId,
              false,
            );
            if (cancelled.status !== "done")
              return configurationFailure(ledgerFailure(cancelled));
            if (!cancelled.value.removed)
              return configurationFailure("CHATGPT_ATTACHMENT_STAGING_FAILED");
          }
          // An open picker holds nothing: the owner may reset meanwhile, and
          // then nothing picked for the old record is previewed.
          chatAdmission.release();
          const selected = await selectedChatGptAttachmentPaths();
          if (selected === "cancelled") {
            return configurationFailure("CHATGPT_ATTACHMENT_PICKER_CANCELLED");
          }
          if (selected === "invalid") {
            return configurationFailure("CHATGPT_ATTACHMENT_SELECTION_INVALID");
          }
          if (desktopAdmission.occupied("chatgpt-task")) {
            return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
          }
          chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
          const closed = await chatAdmission.refusal();
          if (closed) return configurationFailure(closed);
          if (!retainedConversation.holds(conversationMark)) {
            return configurationFailure(
              retainedConversation.refusal() ??
                "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
            );
          }
          // A conversation may also have been started under the open picker.
          // Its client is pinned, so no task is admitted beside it.
          const started = chatGptConversationAdmissionFailure();
          if (started) return started;
          if (pendingChatGptReadonlyTask() || pendingChatGptAttachmentTask()) {
            return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_PENDING");
          }
          const operationId = randomUUID();
          // The paths cross to Go once: it copies the files and records the
          // operation.
          const prepared = await preparedTasks.prepare({
            operationId,
            kind: "attachment",
            facts: held,
            paths: selected.map((path) => ({ path })),
          });
          if (prepared.status !== "done") {
            // An answer that was lost may have left copies and a held task.
            if (prepared.status === "unknown")
              await preparedTasks.cancel(operationId, true);
            return configurationFailure(taskFailure(prepared));
          }
          const attachments: StagedChatGptAttachments = {
            operationId,
            attachments: prepared.value.files.map((file) => ({
              name: file.name,
              mimeType: file.mimeType,
              bytes: Number(file.bytes),
              sha256: file.sha256,
              stagedPath: file.stagedPath,
            })),
          };
          const prompt = buildChatGptAttachmentTaskPrompt({
            attachments: attachments.attachments,
          });
          setPendingChatGptAttachmentTask({
            operationId,
            attachments,
            prompt: prompt.text,
            expiresAt: prepared.value.expiresAt,
            conversationMark,
          });
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot,
            evidence: chatGptAttachmentTaskPreview(
              pendingChatGptAttachmentTask()!,
            ),
          });
        } finally {
          chatAdmission.release();
        }
      }
      case "chatgpt.submit-attachment-task": {
        if (!chatGptRoute()) {
          return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
        }
        const chatAdmission = desktopAdmission.acquire("chatgpt-task");
        if (!chatAdmission)
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        try {
          const refused = await chatAdmission.refusal();
          if (refused) return configurationFailure(refused);
          const pending = pendingChatGptAttachmentTask();
          if (!pending || pending.operationId !== command.operationId) {
            return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND");
          }
          const current = await question(pending.operationId);
          if (current.status !== "done")
            return configurationFailure(taskFailure(current));
          const verdict = current.value;
          if (verdict.code) {
            return verdict.drop
              ? giveUp(pending.operationId, taskReason(verdict.code))
              : configurationFailure(taskReason(verdict.code));
          }
          // Asked again here: the record may have changed, or stopped being
          // proven, since the preview was made.
          if (!retainedConversation.holds(pending.conversationMark)) {
            return giveUp(
              pending.operationId,
              retainedConversation.refusal() ??
                "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
            );
          }
          // Nor over a conversation: this preview waits until there is none.
          const running = chatGptConversationAdmissionFailure();
          if (running) return running;
          // The permit: Go judges the task and its copies again and records the
          // intent.
          const permit = await preparedTasks.submit(
            pending.operationId,
            facts(),
          );
          if (permit.status !== "done") {
            // An intent that may be stored is not asked for again, and its
            // staged copies will not be sent.
            if (permit.status === "unknown") {
              setPendingChatGptAttachmentTask(null);
              await preparedTasks.cancel(pending.operationId, true);
            }
            return configurationFailure(taskFailure(permit));
          }
          if (!permit.value.granted) {
            const code = taskReason(permit.value.code ?? "");
            return permit.value.drop
              ? giveUp(pending.operationId, code)
              : configurationFailure(code);
          }
          setPendingChatGptAttachmentTask(null);

          let task: Awaited<ReturnType<ChatGptRoute["runReadonlyTask"]>>;
          let stagingCleanup: "removed" | "pending_startup_cleanup" = "removed";
          try {
            try {
              task = await chatGptRoute()!.runReadonlyTask(
                pending.prompt,
                pending.attachments.attachments,
                {
                  beforeSend: () =>
                    operationLedger.open() &&
                    retainedConversation.holds(pending.conversationMark),
                },
              );
            } catch {
              task = {
                state: "outcome_unknown",
                code: "CHATGPT_TASK_ERROR",
                deltaCount: 0,
                observedCharacters: 0,
              };
            }
          } finally {
            const removed = await preparedTasks.cancel(
              pending.operationId,
              true,
            );
            if (removed.status !== "done" || !removed.value.removed)
              stagingCleanup = "pending_startup_cleanup";
          }
          const journalResult = {
            state: task.state,
            code: task.code,
            deltaCount: task.deltaCount,
            observedCharacters: task.observedCharacters,
            attachmentCount: pending.attachments.attachments.length,
            totalBytes: pending.attachments.attachments.reduce(
              (total, attachment) => total + attachment.bytes,
              0,
            ),
            stagingCleanup,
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
                taskKind: "attachment",
                state: "outcome_unknown",
                code: "CHATGPT_TASK_RESULT_PERSIST_FAILED",
                deltaCount: task.deltaCount,
                observedCharacters: task.observedCharacters,
                attachmentCount: journalResult.attachmentCount,
                totalBytes: journalResult.totalBytes,
                stagingCleanup,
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
                  protocol: "chatgpt-page-attachment-task/1",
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
          if (!recorded.ok)
            return ProductConfigurationResultSchema.parse(recorded);
          setRecoverableChatGptObservationPersisted(true);
          return ProductConfigurationResultSchema.parse({
            ...recorded,
            evidence: {
              kind: "chatgpt.attachment-task",
              operationId: pending.operationId,
              state: task.state,
              code: task.code,
              attachmentCount: pending.attachments.attachments.length,
              totalBytes: pending.attachments.attachments.reduce(
                (total, attachment) => total + attachment.bytes,
                0,
              ),
              deltaCount: task.deltaCount,
              observedCharacters: task.observedCharacters,
              stagingCleanup,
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
      case "chatgpt.cancel-attachment-task": {
        if (desktopAdmission.occupied("chatgpt-task")) {
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        }
        const pending = pendingChatGptAttachmentTask();
        if (!pending || pending.operationId !== command.operationId) {
          return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND");
        }
        setPendingChatGptAttachmentTask(null);
        const cancelled = await preparedTasks.cancel(
          pending.operationId,
          false,
        );
        if (cancelled.status !== "done")
          return configurationFailure(ledgerFailure(cancelled));
        if (!cancelled.value.removed)
          return configurationFailure("CHATGPT_ATTACHMENT_STAGING_FAILED");
        return ProductConfigurationResultSchema.parse({
          ok: true,
          snapshot: configuration()!.snapshot(),
        });
      }
    }
  }

  return Object.freeze({ configureAttachment });
}
