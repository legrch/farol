import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { StagedChatGptAttachments } from "../../../src/apps/desktop/chatgpt/staging";
import { buildChatGptAttachmentTaskPrompt } from "../../../src/apps/desktop/chatgpt/readonly";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { ledgerFailure } from "../chat/ledger";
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
  | "attachmentStagingReady"
  | "setAttachmentStagingReady"
  | "desktopAdmission"
  | "buildIdentity"
  | "activeDesktopIdentity"
  | "statePaths"
  | "configurationFailure"
  | "chatGptConversationAdmissionFailure"
  | "retainChatGptConversation"
  | "chatGptAppPreSubmitObservation"
  | "chatGptAttachmentTaskPreview"
  | "attachmentStagingFailure"
  | "discardPreparedChatGptTask"
  | "selectedChatGptAttachmentPaths"
  | "stageChatGptAttachments"
  | "verifyStagedChatGptAttachments"
  | "discardChatGptAttachments"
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
    attachmentStagingReady,
    setAttachmentStagingReady,
    desktopAdmission,
    buildIdentity,
    activeDesktopIdentity,
    statePaths,
    configurationFailure,
    chatGptConversationAdmissionFailure,
    retainChatGptConversation,
    chatGptAppPreSubmitObservation,
    chatGptAttachmentTaskPreview,
    attachmentStagingFailure,
    discardPreparedChatGptTask,
    selectedChatGptAttachmentPaths,
    stageChatGptAttachments,
    verifyStagedChatGptAttachments,
    discardChatGptAttachments,
  } = ports;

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
        if (!attachmentStagingReady()) {
          return configurationFailure("CHATGPT_ATTACHMENT_STAGING_FAILED");
        }
        if (pendingChatGptReadonlyTask()) {
          return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_PENDING");
        }
        const snapshot = configuration()!.snapshot();
        if (snapshot.status !== "ready") {
          return configurationFailure("SETTINGS_UNAVAILABLE");
        }
        if (snapshot.settings.setup.chatgpt.outcomeUnknown) {
          return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
        }
        const verification = snapshot.settings.setup.chatgpt.verified;
        if (!verification) {
          return configurationFailure("CHATGPT_CONNECTION_NOT_VERIFIED");
        }
        let chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
        try {
          const existing = pendingChatGptAttachmentTask();
          if (existing) {
            const current =
              Date.now() < existing.expiresAt &&
              retainedConversation.holds(existing.conversationMark) &&
              isDeepStrictEqual(existing.chatGptVerification, verification);
            if (current) {
              return ProductConfigurationResultSchema.parse({
                ok: true,
                snapshot,
                evidence: chatGptAttachmentTaskPreview(existing),
              });
            }
            setPendingChatGptAttachmentTask(null);
            try {
              await discardChatGptAttachments(
                statePaths().attachmentStaging,
                existing.operationId,
              );
            } catch {
              setAttachmentStagingReady(false);
              return configurationFailure("CHATGPT_ATTACHMENT_STAGING_FAILED");
            }
            const discarded = await discardPreparedChatGptTask(
              existing.operationId,
            );
            if (discarded.status !== "done") {
              return configurationFailure(ledgerFailure(discarded));
            }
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
          let attachments: StagedChatGptAttachments;
          try {
            attachments = await stageChatGptAttachments({
              root: statePaths().attachmentStaging,
              operationId,
              paths: selected,
            });
          } catch (error) {
            return attachmentStagingFailure(error);
          }
          const prompt = buildChatGptAttachmentTaskPrompt({
            attachments: attachments.attachments,
          });
          const prepared = await operationLedger.prepare(
            null,
            operationId,
            "attachment",
          );
          if (prepared.status !== "done") {
            await discardChatGptAttachments(
              statePaths().attachmentStaging,
              operationId,
            ).catch(() => {
              setAttachmentStagingReady(false);
            });
            return configurationFailure(ledgerFailure(prepared));
          }
          setPendingChatGptAttachmentTask({
            operationId,
            attachments,
            prompt: prompt.text,
            chatGptVerification: verification,
            expiresAt: Date.now() + 10 * 60_000,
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
          const pending = pendingChatGptAttachmentTask();
          if (!pending || pending.operationId !== command.operationId) {
            return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND");
          }
          if (Date.now() >= pending.expiresAt) {
            setPendingChatGptAttachmentTask(null);
            await discardChatGptAttachments(
              statePaths().attachmentStaging,
              pending.operationId,
            ).catch(() => {
              setAttachmentStagingReady(false);
            });
            const discarded = await discardPreparedChatGptTask(
              pending.operationId,
            );
            if (discarded.status !== "done") {
              return configurationFailure(ledgerFailure(discarded));
            }
            return configurationFailure("CHATGPT_ATTACHMENT_PREVIEW_EXPIRED");
          }
          const snapshot = configuration()!.snapshot();
          if (snapshot.status !== "ready") {
            return configurationFailure("SETTINGS_UNAVAILABLE");
          }
          if (snapshot.settings.setup.chatgpt.outcomeUnknown) {
            return configurationFailure("CHATGPT_TASK_REQUIRES_REVIEW");
          }
          if (
            !isDeepStrictEqual(
              snapshot.settings.setup.chatgpt.verified,
              pending.chatGptVerification,
            )
          ) {
            setPendingChatGptAttachmentTask(null);
            await discardChatGptAttachments(
              statePaths().attachmentStaging,
              pending.operationId,
            ).catch(() => {
              setAttachmentStagingReady(false);
            });
            const discarded = await discardPreparedChatGptTask(
              pending.operationId,
            );
            if (discarded.status !== "done") {
              return configurationFailure(ledgerFailure(discarded));
            }
            return configurationFailure("CHATGPT_CONNECTION_NOT_VERIFIED");
          }
          try {
            await verifyStagedChatGptAttachments(pending.attachments);
          } catch (error) {
            setPendingChatGptAttachmentTask(null);
            await discardChatGptAttachments(
              statePaths().attachmentStaging,
              pending.operationId,
            ).catch(() => {
              setAttachmentStagingReady(false);
            });
            const discarded = await discardPreparedChatGptTask(
              pending.operationId,
            );
            if (discarded.status !== "done") {
              return configurationFailure(ledgerFailure(discarded));
            }
            return attachmentStagingFailure(error);
          }
          // Asked again here: the record may have changed, or stopped being
          // proven, since the preview was made.
          if (!retainedConversation.holds(pending.conversationMark)) {
            setPendingChatGptAttachmentTask(null);
            await discardChatGptAttachments(
              statePaths().attachmentStaging,
              pending.operationId,
            ).catch(() => {
              setAttachmentStagingReady(false);
            });
            const discarded = await discardPreparedChatGptTask(
              pending.operationId,
            );
            if (discarded.status !== "done") {
              return configurationFailure(ledgerFailure(discarded));
            }
            return configurationFailure(
              retainedConversation.refusal() ??
                "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
            );
          }
          // Nor over a conversation: this preview waits until there is none.
          const running = chatGptConversationAdmissionFailure();
          if (running) return running;
          const permit = await operationLedger.permit(
            null,
            pending.operationId,
          );
          if (permit.status !== "done") {
            // An intent that may be stored is not asked for again, and its
            // staged copies will not be sent.
            if (permit.status === "unknown") {
              setPendingChatGptAttachmentTask(null);
              await discardChatGptAttachments(
                statePaths().attachmentStaging,
                pending.operationId,
              ).catch(() => {
                setAttachmentStagingReady(false);
              });
            }
            return configurationFailure(ledgerFailure(permit));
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
            try {
              await discardChatGptAttachments(
                statePaths().attachmentStaging,
                pending.operationId,
              );
            } catch {
              setAttachmentStagingReady(false);
              stagingCleanup = "pending_startup_cleanup";
            }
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
        try {
          await discardChatGptAttachments(
            statePaths().attachmentStaging,
            pending.operationId,
          );
        } catch {
          setAttachmentStagingReady(false);
          return configurationFailure("CHATGPT_ATTACHMENT_STAGING_FAILED");
        }
        const discarded = await discardPreparedChatGptTask(pending.operationId);
        if (discarded.status !== "done") {
          return configurationFailure(ledgerFailure(discarded));
        }
        return ProductConfigurationResultSchema.parse({
          ok: true,
          snapshot: configuration()!.snapshot(),
        });
      }
    }
  }

  return Object.freeze({ configureAttachment });
}
