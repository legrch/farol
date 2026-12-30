import type { Folder } from "./model";
import type { FolderPlan } from "./update";

/** One approved folder: its access, its check and its removal. */
export function FolderRow({
  folder,
  onUpdate,
  onRemove,
}: {
  folder: Folder;
  /** Changes the folder as planned and checks it; no plan is a check alone. */
  onUpdate: (plan?: FolderPlan) => void;
  onRemove: () => void;
}) {
  const { name, access } = folder;
  return (
    <article className="setup-workspace-row" aria-label={`Workspace ${name}`}>
      <div className="workspace-row-path">
        <strong>{name}</strong>
        <p className="description">{folder.root}</p>
      </div>
      <label>
        Access
        <select
          className="field"
          aria-label={`Access for ${name}`}
          value={access.value}
          disabled={access.held !== null}
          onChange={(event) =>
            onUpdate({
              access: event.currentTarget.value === "read" ? "read" : "write",
            })
          }
        >
          <option value="read">Read only</option>
          <option value="write">Read &amp; write</option>
        </select>
      </label>
      <div className="workspace-row-result" role="status">
        {folder.checked ? (
          <>
            <span className="setup-success">✓ Works</span>
            {/* A saved check can go stale (a disk renumbered or
                remounted). Re-check measures the folder again; a live
                connection is stopped and restored around it, a stopped
                one stays stopped. It never widens access. */}
            <button
              type="button"
              className="text-button"
              aria-label={`Re-check ${name}`}
              disabled={folder.check !== null}
              onClick={() => onUpdate()}
            >
              Re-check
            </button>
          </>
        ) : (
          <>
            {folder.unchecked !== null && <span>{folder.unchecked}</span>}
            <button
              type="button"
              className="text-button"
              aria-label={`Check access to ${name}`}
              disabled={folder.check !== null}
              onClick={() => onUpdate()}
            >
              Check access
            </button>
          </>
        )}
      </div>
      {folder.writableByOthers && (
        <p className="description workspace-row-note" role="note">
          Other users of this Mac can change files in this folder.
        </p>
      )}
      <button
        type="button"
        className="text-button"
        disabled={folder.remove !== null}
        onClick={onRemove}
      >
        Remove {name}
      </button>
    </article>
  );
}
