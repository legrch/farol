// The metadata of the selected file. Nothing of its content is shown.
import type { ReactNode } from "react";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";

export type Preview = Extract<
  NonNullable<WindowSnapshot["evidence"]>["value"],
  { kind: "chatgpt.readonly-task-preview" }
>;

export function SelectedFile({
  preview,
  revision,
  children,
}: Readonly<{
  preview: Preview;
  revision: number | undefined;
  /** The actions on this preview. */
  children: ReactNode;
}>) {
  return (
    <section aria-label="Selected file metadata">
      <h3>
        {preview.workspaceLabel} / {preview.relativePath}
      </h3>
      <p>
        {preview.bytes} bytes · {preview.contextCharacters} of{" "}
        {preview.contextLimit} context characters
      </p>
      {preview.contextTruncated && (
        <p role="alert">
          Context is truncated. Only part of this file was prepared.
        </p>
      )}
      <p>
        Expires at <time dateTime={preview.expiresAt}>{preview.expiresAt}</time>
        . An expired preview may still need to be discarded.
      </p>
      {children}
      <p className="description">
        Check the account open in ChatGPT before confirming it for this file.
      </p>
      <details>
        <summary>Details</summary>
        <p>
          Operation: <code>{preview.operationId}</code>
        </p>
        <p>Configuration revision: {revision}</p>
      </details>
      {preview.excludedPaths.length > 0 ? (
        <ul>
          {preview.excludedPaths.map((path) => (
            <li key={path}>Excluded: {path}</li>
          ))}
        </ul>
      ) : (
        <p className="description">
          No custom exclusions. Credential defaults remain denied.
        </p>
      )}
    </section>
  );
}
