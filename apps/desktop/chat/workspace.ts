import type { ConfigurationAssemblyPorts } from "../configuration/assembly";

type Reads = ConfigurationAssemblyPorts["chatGptWorkspace"];

/** The adapter's read, as far as a ChatGPT task looks at it. */
export type WorkspaceReader = Readonly<{
  execute: (request: Parameters<Reads["execute"]>[0]) => Promise<
    | Readonly<{ ok: false; error: Readonly<{ code: string }> }>
    | Readonly<{
        ok: true;
        value: Readonly<{ kind: string; text?: string; bytes?: number }>;
      }>
  >;
}>;

/** The text reads a ChatGPT task may make, reduced to what it consumes. */
export function chatGptWorkspace(nativeWorkspace: WorkspaceReader): Reads {
  return {
    execute: async (request) => {
      const result = await nativeWorkspace.execute(request);
      if (!result.ok) return { ok: false, error: { code: result.error.code } };
      return result.value.kind === "workspace.text"
        ? {
            ok: true,
            value: {
              kind: "workspace.text",
              text: result.value.text!,
              bytes: result.value.bytes!,
            },
          }
        : { ok: true, value: { kind: "workspace.other" } };
    },
  };
}
