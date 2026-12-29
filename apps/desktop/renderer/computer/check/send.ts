// The Full check the owner asked for: what runs it, delivers its retained
// result and marks it unconfirmed.
import type { RendererFacade } from "../../contract/facade";

export type SendPort = Readonly<{
  /** Held from the click until the run settles: one runs at a time. */
  busy: { current: boolean };
  facade: Pick<
    RendererFacade,
    "configure" | "markDeepTestUnconfirmed" | "overlay"
  >;
}>;

/** The operation ID of the run it started; none while another one is held. */
export function runFullCheck(
  port: SendPort,
  taskId: string,
): string | undefined {
  const { busy, facade } = port;
  if (busy.current) return;
  busy.current = true;
  const operationId = crypto.randomUUID();
  facade.overlay("none");
  void facade
    .configure(
      { kind: "chatgpt.run-deep-test", operationId, taskId },
      `deep-test:run:${operationId}`,
    )
    .then((result) => {
      // The toolbar has shown the result, so acknowledge its delivery.
      if (!result.deepTestRetained) return;
      void facade
        .configure(
          { kind: "chatgpt.ack-deep-test", operationId },
          `deep-test:ack:${operationId}`,
        )
        .catch(() => undefined);
    })
    .catch(() => facade.markDeepTestUnconfirmed(operationId))
    .finally(() => {
      busy.current = false;
    });
  return operationId;
}
