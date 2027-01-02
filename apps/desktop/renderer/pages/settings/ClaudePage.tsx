import { useId, useRef, useState, type ComponentProps } from "react";
import type { WindowSnapshot } from "../../contract/snapshot";
import { ClaudeFolders } from "./ClaudeFolders";

const states = {
  off: "Off",
  starting: "Starting Claude…",
  ready: "On",
  stopping: "Stopping Claude…",
  unavailable: "Farol can’t confirm Claude access right now.",
  commands: "Access disabled. Some commands may still be running.",
  "commands-unconfirmed":
    "Access disabled. Some commands may still be running.",
};

type FolderProps = ComponentProps<typeof ClaudeFolders>;

type Choice = {
  enabled: boolean;
  folders: FolderProps["selected"];
  commands: "none" | "workspace";
};

export type ClaudeProps = {
  choice: Choice;
  folders: FolderProps["folders"];
  state: keyof typeof states;
  saving: boolean;
  canTurnOff: boolean;
  environment: WindowSnapshot["environment"];
  workspaceAvailable: boolean;
  onChange: (choice: Choice) => void;
  onAddFolder: () => void;
  onCopySetupCommand: () => Promise<void>;
};

export function ClaudePage({
  choice,
  folders,
  state,
  saving,
  canTurnOff,
  environment,
  workspaceAvailable,
  onChange,
  onAddFolder,
  onCopySetupCommand,
}: ClaudeProps) {
  const warning = useId();
  const hasFolder = folders.some((folder) =>
    choice.folders.some((item) => item.workspaceId === folder.workspaceId),
  );
  const [message, setMessage] = useState("");
  const latest = useRef(0);
  async function copy() {
    const request = ++latest.current;
    setMessage("");
    try {
      await onCopySetupCommand();
      if (request === latest.current) setMessage("Setup command copied.");
    } catch {
      if (request === latest.current)
        setMessage("Couldn’t copy the setup command.");
    }
  }

  return (
    <div style={{ overflowWrap: "anywhere" }}>
      <h2>Claude</h2>
      <div className="setting-row">
        <div>
          <label>
            <input
              type="checkbox"
              role="switch"
              aria-describedby={warning}
              checked={choice.enabled}
              disabled={choice.enabled ? !canTurnOff : saving || !hasFolder}
              onChange={(event) =>
                onChange({ ...choice, enabled: event.currentTarget.checked })
              }
            />
            Allow Claude
          </label>
          <p className="description" id={warning}>
            Other programs running as your Mac user can also use this access.
          </p>
        </div>
        <span role="status">{states[state]}</span>
      </div>
      <fieldset
        disabled={saving}
        style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}
      >
        <ClaudeFolders
          folders={folders}
          selected={choice.folders}
          onChange={(selection) => onChange({ ...choice, folders: selection })}
          onAddFolder={onAddFolder}
        />
        <div className="setting-row">
          <span>Commands</span>
          <select
            aria-label="Commands"
            value={choice.commands}
            onChange={(event) =>
              onChange({
                ...choice,
                commands:
                  event.currentTarget.value === "workspace"
                    ? "workspace"
                    : "none",
              })
            }
          >
            <option value="none">Off</option>
            <option value="workspace" disabled={!workspaceAvailable}>
              Workspace
            </option>
          </select>
          {!workspaceAvailable && (
            <p className="description">
              Workspace commands aren’t available for this folder.
            </p>
          )}
        </div>
      </fieldset>
      <div className="setting-row">
        {environment === "preview" ? (
          <>
            <button type="button" onClick={() => void copy()}>
              Copy setup command
            </button>
            <span role="status" className="description">
              {message}
            </span>
          </>
        ) : (
          <p className="description">
            The setup command is available in the installed Farol.
          </p>
        )}
      </div>
    </div>
  );
}
