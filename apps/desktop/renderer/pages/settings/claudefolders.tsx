import { useLayoutEffect, useRef } from "react";
import { folderLabels } from "../../computer/folder/model";

type Selection = {
  workspaceId: string;
  access: "read" | "write";
};

type Folder = Selection & {
  name: string;
  root: string;
};

type FolderProps = {
  folders: readonly Folder[];
  selected: readonly Selection[];
  onChange: (selection: readonly Selection[]) => void;
  onAddFolder: () => void;
};

export function ClaudeFolders({
  folders,
  selected,
  onChange,
  onAddFolder,
}: FolderProps) {
  const chooser = useRef<HTMLElement>(null);
  const focused = useRef<HTMLElement | null>(null);
  // Return to the chooser if a settings refresh removes the focused control.
  useLayoutEffect(() => {
    if (focused.current && !focused.current.isConnected)
      chooser.current?.focus();
  }, [folders, selected]);
  const chosen = new Map(
    selected.map((item) => [item.workspaceId, item.access]),
  );
  const labels = folderLabels(folders);
  const labeled = folders.map((folder, index) => ({
    ...folder,
    label: labels[index]!,
  }));
  const visible = labeled.filter((folder) => chosen.has(folder.workspaceId));

  function toggle(workspaceId: string, checked: boolean) {
    if (!checked) {
      onChange(selected.filter((item) => item.workspaceId !== workspaceId));
      return;
    }
    // The saved grant orders folders by ID, independently of display order.
    const next: Selection[] = [...selected, { workspaceId, access: "read" }];
    onChange(next.sort((a, b) => (a.workspaceId < b.workspaceId ? -1 : 1)));
  }
  return (
    <section aria-label="Folders" className="setting-row">
      <div>
        <h3>Folders</h3>
        {visible.length === 0 && (
          <p className="description">Choose a folder to allow access.</p>
        )}
      </div>
      <div
        onFocusCapture={(event) => {
          focused.current = event.target;
        }}
        onBlurCapture={() => {
          focused.current = null;
        }}
        style={{ minWidth: 0, maxWidth: "100%", flexGrow: 1 }}
      >
        {visible.map((folder) => (
          <label className="setting-row" key={folder.workspaceId}>
            <span>{folder.label}</span>
            <select
              aria-label={folder.label}
              value={
                folder.access === "read"
                  ? "read"
                  : chosen.get(folder.workspaceId)
              }
              onChange={(event) => {
                const access =
                  event.currentTarget.value === "write" ? "write" : "read";
                onChange(
                  selected.map((item) =>
                    item.workspaceId === folder.workspaceId
                      ? { ...item, access }
                      : item,
                  ),
                );
              }}
            >
              <option value="read">Read only</option>
              {folder.access === "write" && (
                <option value="write">Read and write</option>
              )}
            </select>
          </label>
        ))}
        <details>
          <summary ref={chooser} className="text-button">
            Choose folders…
          </summary>
          {labeled.map((folder) => (
            <label key={folder.workspaceId} className="control-row">
              <input
                type="checkbox"
                checked={chosen.has(folder.workspaceId)}
                onChange={(event) =>
                  toggle(folder.workspaceId, event.currentTarget.checked)
                }
              />
              {folder.label}
            </label>
          ))}
          <button type="button" className="subtle" onClick={onAddFolder}>
            Add folder…
          </button>
        </details>
      </div>
    </section>
  );
}
