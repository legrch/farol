import type { DesktopAuthority } from "../../../host/computer/authority";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../ipc/configuration/contract";
import { GuideScopeSchema } from "../../../ipc/configuration/command";
import { type followGuide, readGuide } from "../../../bridge/computer/guide";
import { authorityFailure } from "../authority";
import type { LinkPorts } from "./link";

export function createGuide(
  ports: LinkPorts & { readonly authority: Pick<DesktopAuthority, "guide"> },
) {
  async function guide(
    command: Extract<
      ProductConfigurationCommand,
      { kind: "computer.guide-folder" }
    >,
  ): Promise<ProductConfigurationResult> {
    const link = ports.folderLink();
    if (!link) return ports.configurationFailure("SETTINGS_UNAVAILABLE");
    if (command.observe) {
      const answered = ports.authority.guide.observe(link, command.operationId);
      const reply = await readGuide(link, command.operationId, answered);
      if (reply.answer) answered(reply.answer);
      if (
        reply.status !== "done" ||
        !reply.answer ||
        reply.answer.operationId !== command.operationId ||
        reply.answer.state === "running"
      )
        return ports.configurationFailure("SETTINGS_UNAVAILABLE");
      return progressOf(reply);
    }
    const { generation, connectorGeneration, folderIds, buildId, credential } =
      GuideScopeSchema.parse(command);
    return progressOf(
      await ports.authority.guide.submit({
        operationId: command.operationId,
        workspaceId: command.workspaceId,
        folderIds,
        buildId,
        credential,
        ...(command.continues === undefined
          ? {}
          : { continues: command.continues }),
        ...(command.previousRuntime === undefined
          ? {}
          : { previousRuntime: command.previousRuntime }),
        ...(command.access === undefined ? {} : { access: command.access }),
        ...(command.commands === undefined
          ? {}
          : { commands: command.commands }),
        ...(command.commandGeneration === undefined
          ? {}
          : { commandGeneration: String(command.commandGeneration) }),
        ...(command.previousCommands === undefined
          ? {}
          : { previousCommands: command.previousCommands }),
        ...(command.filePolicy === undefined
          ? {}
          : { filePolicy: command.filePolicy }),
        ...(command.gitHistoryApproved === undefined
          ? {}
          : { gitHistoryApproved: command.gitHistoryApproved }),
        ...(command.tunnelId === undefined
          ? {}
          : { tunnelId: command.tunnelId }),
        ...(command.executableSha256 === undefined
          ? {}
          : { executableSha256: command.executableSha256 }),
        ...(command.selectedApp === undefined
          ? {}
          : { selectedApp: command.selectedApp }),
        generation: String(generation),
        connectorGeneration: String(connectorGeneration),
      }),
    );
  }

  function progressOf({
    status,
    code,
    answer,
  }: Awaited<ReturnType<typeof followGuide>>): ProductConfigurationResult {
    const reason = code === undefined ? {} : { code };
    if (!answer)
      return ports.configurationFailure(
        authorityFailure({ status, ...reason }),
      );
    const { state, operationId, step, workspaceId, reconnected, leftStopped } =
      answer;
    const progress = {
      operationId,
      state,
      ...(step === undefined ? {} : { step }),
      ...reason,
      ...(workspaceId === undefined ? {} : { workspaceId }),
      reconnected,
      leftStopped,
    };
    if (state === "done")
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: ports.configuration()!.snapshot(),
        guide: progress,
      });
    const known = ProductConfigurationResultSchema.options[1].shape.error;
    const error = answer.saved
      ? "SETTINGS_SAVED_NOT_RESTORED"
      : state === "changed" || state === "busy"
        ? (known.safeParse(code).data ?? "SETTINGS_UNAVAILABLE")
        : authorityFailure({
            status:
              state === "unknown"
                ? "unknown"
                : state === "failed" && (step === "verify" || step === "check")
                  ? "done"
                  : "refused",
            ...reason,
          });
    return ProductConfigurationResultSchema.parse({
      ...ports.configurationFailure(error),
      guide: progress,
    });
  }

  return guide;
}
