// The connection's step of Setup: the page "connect this Mac".
import { useEffect, useRef, useState } from "react";
import { ConnectorRuntimeKeySchema } from "../../../ipc/configuration/contract";
import {
  retainedSetupIntents,
  useSettingsFeedback,
} from "../../command/feedback/feedback";
import { actionNames } from "../../command/controls/names";
import { Command } from "../../command/controls/Command";
import { type PageProps } from "../../command/dispatch/actions";
import { SetupWalkthrough } from "../../checkpoint/SetupWalkthrough";
import { flowResumes } from "../folder/flow";
import { useFlowResumes } from "../folder/resumes";
import { connectMac } from "./connect";
import { connectPage, draftChanged, stoppable } from "./model";

export function Connection({
  settings,
  snapshot,
  facade,
  actions,
  onSetupInputsChange,
}: PageProps) {
  const connector = settings.connectors.secureMcp;
  const [tunnelId, setTunnelId] = useState(connector.tunnelId ?? "");
  const [key, setKey] = useState("");
  const savedTunnelId = useRef(connector.tunnelId ?? "");
  useEffect(() => {
    if (tunnelId === savedTunnelId.current && key.length === 0)
      setTunnelId(connector.tunnelId ?? "");
    savedTunnelId.current = connector.tunnelId ?? "";
  }, [connector.tunnelId, tunnelId, key]);
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const composing = useRef(false);
  const feedback = useSettingsFeedback(facade);
  const changed = draftChanged(connector, tunnelId, key.length > 0);
  useEffect(() => {
    onSetupInputsChange?.(changed);
  }, [changed, onSetupInputsChange]);
  // So does one that a folder change means to have back.
  const resuming = useFlowResumes(facade);
  const page = connectPage({
    snapshot,
    connector,
    local: retainedSetupIntents(facade, snapshot),
    tunnelId,
    keyTyped: key.length > 0,
    keyValid: ConnectorRuntimeKeySchema.safeParse(key).success,
    busy,
    result: feedback.pages["setup:connection"]?.result,
    resuming,
    allowed: actions.allowed("connector.save-and-connect"),
    pauseReason: actions.computerPauseReason,
  });
  const step =
    snapshot.configuration?.status === "ready" &&
    !snapshot.configuration.connectionOutcome
      ? snapshot.configuration.connectionStep
      : undefined;
  const progress = {
    discovery: "connector.discover-client",
    stop: "connector.stop",
    credentials: "connector.save-and-connect",
    "credential-admission": "connector.save-and-connect",
    "connection-admission": "connector.start",
    connection: "connector.start",
    "saved-connection": "connector.start",
    repair: "connector.repair",
    health: "connector.check-health",
    "saved-health": "connector.check-health",
    complete: "connector.save-and-connect",
  } as const;
  async function connect() {
    if (running.current || composing.current || !page.valid || page.connected)
      return;
    running.current = true;
    setBusy(true);
    const secret = key;
    setKey("");
    try {
      await connectMac(
        {
          snapshot,
          run: (...args) => actions.run(...args),
        },
        { tunnelId, secret },
      );
    } finally {
      running.current = false;
      setBusy(false);
    }
  }
  return (
    <>
      <section aria-label="Create a tunnel and a key">
        <h3>1. Create a tunnel and a key</h3>
        <SetupWalkthrough
          openLink={
            <Command
              className="text-button"
              actions={actions}
              command={{ kind: "onboarding.open-help", destination: "tunnels" }}
            >
              Open OpenAI Tunnels
            </Command>
          }
        />
      </section>
      <form
        className="connection-credentials"
        autoComplete="off"
        onCompositionStart={() => {
          composing.current = true;
        }}
        onCompositionEnd={() => {
          composing.current = false;
        }}
        onSubmit={(event) => {
          event.preventDefault();
          void connect();
        }}
      >
        <label className="setting-row">
          Tunnel ID
          <input
            className="field"
            value={tunnelId}
            maxLength={160}
            onChange={(event) => {
              setTunnelId(event.currentTarget.value);
              onSetupInputsChange?.(
                draftChanged(
                  connector,
                  event.currentTarget.value,
                  key.length > 0,
                ),
              );
            }}
            required
            disabled={busy}
            aria-invalid={page.invalidField === "tunnel" || undefined}
            aria-describedby={
              page.invalidField === "tunnel"
                ? "connection-field-error"
                : undefined
            }
          />
        </label>
        <label className="setting-row">
          Key
          <input
            className="field"
            type="password"
            autoComplete="new-password"
            spellCheck={false}
            maxLength={512}
            value={key}
            placeholder={page.keyPlaceholder}
            onChange={(event) => {
              setKey(event.currentTarget.value);
              onSetupInputsChange?.(
                draftChanged(
                  connector,
                  tunnelId,
                  event.currentTarget.value.length > 0,
                ),
              );
            }}
            disabled={busy}
            aria-invalid={page.invalidField === "key" || undefined}
            aria-describedby={
              page.invalidField === "key"
                ? "connection-key-hint connection-field-error"
                : "connection-key-hint"
            }
          />
        </label>
        <p className="description connection-key-hint" id="connection-key-hint">
          {page.keyHint}
        </p>
        {page.recovery && (
          <p
            className="description connection-recovery-hint"
            id="connection-recovery"
            role="status"
          >
            {page.recovery}
          </p>
        )}
        <div className="connection-actions">
          {page.connect && (
            <button
              className="primary"
              aria-describedby={page.connect.describedBy}
              disabled={page.connect.disabled}
            >
              {page.connect.label}
            </button>
          )}
          {busy && step && (
            <span role="status">{actionNames[progress[step]]}</span>
          )}
          {page.status && (
            <span
              className={page.status.live ? "setup-success" : undefined}
              role="status"
            >
              {page.status.text}
            </span>
          )}
          {page.disconnect && (
            <Command
              actions={actions}
              command={{ kind: "connector.stop" }}
              admit={(current) =>
                stoppable(
                  current,
                  retainedSetupIntents(facade, current),
                  flowResumes(facade),
                )
              }
            >
              {page.disconnect}
            </Command>
          )}
        </div>
      </form>
      {page.fieldError && (
        <p className="description" id="connection-field-error" role="status">
          {page.fieldError}
        </p>
      )}

      {page.pause && (
        <p className="description" id="connection-blocked">
          {page.pause}
        </p>
      )}
      {page.nextHint && (
        <p className="description" id="connection-next">
          Enter your tunnel ID and key, then connect.
        </p>
      )}
    </>
  );
}
