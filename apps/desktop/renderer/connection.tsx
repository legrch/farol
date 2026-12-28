import { useEffect, useRef, useState } from "react";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import {
  ConnectorRuntimeKeySchema,
  ConnectorTunnelIdSchema,
} from "../../../src/pkg/product-settings/contract";
import { pendingStarts } from "../../../src/ui/renderer/cancel";
import {
  anyStopUnconfirmed,
  recoverableKeyFence,
  STOP_INTENT,
} from "../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../src/ui/renderer/contract";
import { computerSetup } from "../../../src/ui/renderer/computer-setup";
import { setupStepCheck } from "../../../src/ui/renderer/setup-gate";
import { signInPresentation } from "../../../src/ui/renderer/sign-in-presentation";
import { AddToChatGPT } from "./computer/check/check";
import { connectionPresentation } from "./connection-presentation";
import { flowResumes } from "./computer/folder/flow";
import { useFlowResumes } from "./computer/folder/resumes";
import {
  actionFeedback,
  retainedSetupIntents,
  useSettingsFeedback,
} from "./intents";
import { Command, GateNotice, type PageProps } from "./page";
import { SetupWalkthrough } from "./walkthrough";

export function Connection(props: PageProps) {
  if (props.setupStep === "signin") return <SignInStep {...props} />;
  if (props.setupStep === "attachment") return <AddToChatGPT {...props} />;
  return <ConnectMac {...props} />;
}
// The fence the key settles, retained by Go or only shown by the settings, read
// at the moment of sending. Go judges it.
function recoveryClaim(snapshot: WindowSnapshot) {
  const recovery = recoverableKeyFence(snapshot);
  return recovery ? ({ recovery } as const) : {};
}
function ConnectMac({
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
  const result = feedback.pages["setup:connection"]?.result;
  const failed =
    (result?.state === "refused" && !result.cancelled) ||
    result?.state === "unknown";
  const draftChanged =
    tunnelId !== (connector.tunnelId ?? "") || key.length > 0;
  useEffect(() => {
    onSetupInputsChange?.(draftChanged);
  }, [draftChanged, onSetupInputsChange]);
  const recovering = recoverableKeyFence(snapshot);
  const connected = setupStepCheck(
    snapshot,
    "connection",
    draftChanged,
    retainedSetupIntents(facade, snapshot),
  ).allowed;
  const starting =
    pendingStarts(snapshot, retainedSetupIntents(facade, snapshot)).length > 0;
  // A Stop nobody confirmed stays offered, whatever the saved runtime says.
  const stopUnconfirmed = anyStopUnconfirmed(snapshot);
  // So does one that a folder change means to have back.
  const resuming = useFlowResumes(facade);
  // The same live-tunnel light as the sidebar. A saved ready runtime stays
  // connected without a fresh server poll or a user Ping.
  const presentation = connectionPresentation(snapshot);
  const transportConnected = presentation.connected;
  // Farol is giving the saved connection back: nothing is asked of the owner.
  const restoring = presentation.restoring && !draftChanged;
  const tunnelWritten = ConnectorTunnelIdSchema.safeParse(tunnelId).success;
  const valid =
    key.length > 0
      ? tunnelWritten && ConnectorRuntimeKeySchema.safeParse(key).success
      : connector.credential === "stored" && tunnelId === connector.tunnelId;
  // A connect under way has cleared the key it was given; nothing is wrong.
  const invalidField =
    busy || valid || (tunnelId.length === 0 && key.length === 0)
      ? null
      : !tunnelWritten
        ? "tunnel"
        : "key";
  const fieldError =
    invalidField !== null
      ? invalidField === "tunnel"
        ? "Copy the complete tunnel ID from OpenAI Tunnels, without spaces."
        : key.length === 0
          ? "Paste the key shown when you created it in OpenAI."
          : "Paste the complete key without spaces or line breaks."
      : null;
  async function connect() {
    if (running.current || composing.current || !valid || connected) return;
    running.current = true;
    setBusy(true);
    const origin = facade.getSnapshot();
    const stillHere = () => {
      const latest = facade.getSnapshot();
      return (
        latest.destination === origin.destination &&
        latest.buildId === origin.buildId &&
        latest.configuration?.status === "ready" &&
        origin.configuration?.status === "ready" &&
        latest.configuration.settings.computer.computerId ===
          origin.configuration.settings.computer.computerId
      );
    };
    const secret = key;
    setKey("");
    // A Stop the owner sends from here on ends the flow before its next step,
    // so that no start follows it.
    let stop = facade.getSnapshot().intents[STOP_INTENT];
    const stopped = () => facade.getSnapshot().intents[STOP_INTENT] !== stop;
    try {
      let current = facade.getSnapshot();
      if (current.configuration?.status !== "ready") return;
      // A recovery retry settles the credential fence first. Discovery is
      // refused over that fence, and the save step does not need the client;
      // the Start step reports a missing one as an ordinary known refusal.
      const recovering = secret !== "" && recoverableKeyFence(current) !== null;
      if (
        !recovering &&
        !current.configuration.settings.connectors.secureMcp.tunnelClient
      ) {
        if (
          (await actions.run({ kind: "connector.discover-client" }))?.state !==
          "applied"
        )
          return;
        current = facade.getSnapshot();
        if (
          !stillHere() ||
          stopped() ||
          current.configuration?.status !== "ready" ||
          !current.configuration.settings.connectors.secureMcp.tunnelClient
        )
          return;
      }
      if (secret) {
        if (
          current.configuration.settings.connectors.secureMcp.runtime !== null
        ) {
          const own = await actions.run({ kind: "connector.stop" });
          if (own?.state !== "applied") return;
          stop = facade.getSnapshot().intents[STOP_INTENT];
        }
        if (!stillHere()) return;
        const saved = await actions.run({
          kind: "connector.save-and-connect",
          operationId: crypto.randomUUID(),
          buildId: current.buildId ?? "",
          tunnelId,
          runtimeKey: secret,
          // Only a key entered over a standing fence names one.
          ...recoveryClaim(facade.getSnapshot()),
        });
        if (saved?.state !== "applied" || saved.cancelled) return;
      } else if (!computerSetup(current).localConnectionCurrent) {
        const kind =
          current.configuration.settings.connectors.secureMcp.runtime === null
            ? "connector.start"
            : "connector.repair";
        const started = await actions.run({ kind });
        if (started?.state !== "applied" || started.cancelled) return;
      }
      if (stillHere() && !stopped())
        await actions.run({ kind: "connector.check-health" });
    } finally {
      running.current = false;
      setBusy(false);
    }
  }
  const helperMissing =
    Boolean(result?.id.includes("discover-client")) && !connector.tunnelClient;
  const down = engineDown(snapshot.engine);
  // A key change under way raises the same fence: it is not left yet.
  const recoveryHint =
    !connected && !busy && !starting && recovering !== null && !down;
  const nextHint =
    !connected &&
    !failed &&
    !helperMissing &&
    !busy &&
    !recovering &&
    !down &&
    !restoring;
  const allowed = actions.allowed("connector.save-and-connect");
  // What holds Connect, said once: the first that applies, and only by an id
  // that is on the page. The gate's cause stands where nothing closer does.
  const pause = allowed ? null : actions.computerPauseReason;
  const reason = busy
    ? undefined
    : fieldError
      ? "connection-field-error"
      : down
        ? "engine-notice"
        : recoveryHint && key.length === 0
          ? "connection-recovery"
          : !allowed
            ? pause
              ? "connection-blocked"
              : "setup-gate-cause"
            : valid
              ? undefined
              : nextHint
                ? "connection-next"
                : "setup-gate-cause";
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
                event.currentTarget.value !== (connector.tunnelId ?? "") ||
                  key.length > 0,
              );
            }}
            required
            disabled={busy}
            aria-invalid={invalidField === "tunnel" || undefined}
            aria-describedby={
              invalidField === "tunnel" ? "connection-field-error" : undefined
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
            placeholder={
              connector.credential === "stored" ? "••••••••" : "Paste your key"
            }
            onChange={(event) => {
              setKey(event.currentTarget.value);
              onSetupInputsChange?.(
                event.currentTarget.value.length > 0 ||
                  tunnelId !== (connector.tunnelId ?? ""),
              );
            }}
            disabled={busy}
            aria-invalid={invalidField === "key" || undefined}
            aria-describedby={
              invalidField === "key"
                ? "connection-key-hint connection-field-error"
                : "connection-key-hint"
            }
          />
        </label>
        <p className="description connection-key-hint" id="connection-key-hint">
          {connector.credential === "stored"
            ? "Key saved on this Mac. Paste a new key only to replace it."
            : "Your key is saved privately on this Mac."}
        </p>
        {recoveryHint && recovering && (
          <p
            className="description connection-recovery-hint"
            id="connection-recovery"
            role="status"
          >
            {recovering.tunnelId === null
              ? "The last key change did not finish."
              : `The last key change for tunnel ${recovering.tunnelId} did not finish saving. Enter that key again to complete it, or connect with a new one.`}
          </p>
        )}
        <div className="connection-actions">
          {!connected && (
            <button
              className="primary"
              aria-describedby={reason}
              disabled={
                busy ||
                connected ||
                restoring ||
                !valid ||
                // The retry is the key's own: nothing else can complete it.
                (recovering !== null && key.length === 0) ||
                !allowed
              }
            >
              {busy
                ? "Connecting…"
                : restoring
                  ? "Connecting again…"
                  : connected
                    ? transportConnected
                      ? "Connected"
                      : "Connection saved"
                    : draftChanged && connector.runtime !== null
                      ? "Save and connect"
                      : "Connect"}
            </button>
          )}
          {connected && (
            <span
              className={transportConnected ? "setup-success" : undefined}
              role="status"
            >
              {transportConnected ? "✓ Connected" : "Connection saved"}
            </span>
          )}
          {(starting ||
            stopUnconfirmed ||
            resuming ||
            presentation.restoring ||
            (connector.runtime !== null && !presentation.notConnected)) && (
            <Command
              actions={actions}
              command={{ kind: "connector.stop" }}
              admit={(current) =>
                anyStopUnconfirmed(current) ||
                flowResumes(facade) ||
                connectionPresentation(
                  current,
                  retainedSetupIntents(facade, current),
                ).restoring ||
                pendingStarts(current, retainedSetupIntents(facade, current))
                  .length > 0 ||
                (current.configuration?.status === "ready" &&
                  current.configuration.settings.connectors.secureMcp
                    .runtime !== null)
              }
            >
              {starting ? "Cancel" : "Disconnect"}
            </Command>
          )}
        </div>
      </form>
      {fieldError && (
        <p className="description" id="connection-field-error" role="status">
          {fieldError}
        </p>
      )}

      {reason === "connection-blocked" && (
        <p className="description" id="connection-blocked">
          {pause}
        </p>
      )}
      {nextHint && (
        <p className="description" id="connection-next">
          Enter your tunnel ID and key, then connect.
        </p>
      )}
    </>
  );
}
function SignInStep({ snapshot, facade, actions }: PageProps) {
  const opened = snapshot.intents["settings:chatgpt.open-browser:"];
  const signIn = signInPresentation(snapshot);
  const order = (id: string) => snapshot.setupCheckOrder?.[id] ?? 0;
  const later = snapshot.intents["settings:chatgpt.open-sign-in:"];
  // An opening refused is old news once ChatGPT was reached since.
  const refused =
    opened?.state === "refused" &&
    !opened.cancelled &&
    !signIn.signedIn &&
    !signIn.pending &&
    !(later?.state === "applied" && order(later.id) > order(opened.id))
      ? opened
      : null;
  const verified = setupStepCheck(
    snapshot,
    "signin",
    false,
    retainedSetupIntents(facade, snapshot),
  ).allowed;
  return (
    <section aria-label="ChatGPT sign-in">
      {verified || engineDown(snapshot.engine) ? null : (
        <>
          <p className="description">
            {signIn.pending
              ? "Checking sign-in…"
              : signIn.signedIn
                ? "You’re signed in. Check sign-in to continue."
                : "Sign in to your ChatGPT account, then return here."}
          </p>
          <Command
            actions={actions}
            className="primary"
            command={{
              kind: signIn.signedIn
                ? "chatgpt.verify"
                : signIn.unknown && !signIn.outcomeUnknown
                  ? "chatgpt.open-browser"
                  : "chatgpt.open-sign-in",
            }}
          >
            {signIn.signedIn
              ? "Check sign-in"
              : signIn.unknown && !signIn.outcomeUnknown
                ? "Open ChatGPT"
                : "Sign in"}
          </Command>
          {/* The step's gate reads checks and sign-ins, not this opening. */}
          {refused && (
            <GateNotice
              facade={facade}
              failures={[`${refused.id}#${order(refused.id)}`]}
              className="description"
            >
              {actionFeedback(refused)}
            </GateNotice>
          )}
        </>
      )}
    </section>
  );
}
