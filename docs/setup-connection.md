# Set up Farol with ChatGPT

Open **Setup**, choose **Start setup**, and follow **Sign in → Workspaces → Connect this Mac → Add to ChatGPT**. The progress line shows the checks that passed. Select any step in it to review that step; navigation does not run its action. **Continue** stays disabled until the current step passes. **Previous step** lets you review an earlier step without repeating an action.

Setup uses your own ChatGPT account and the workspaces you approve on this Mac. Opening Setup does not reset your profile, replace a key or send a ChatGPT message. A returning profile keeps its saved settings. A saved check permits Continue only while its evidence still matches the current inputs: the signed-in document, every workspace and its access, the tunnel ID/key/helper generation, and the selected ChatGPT app. Sign-in needs a successful check in the current window. Farol runs that check automatically after the owner login flow or for a previously verified session. Unknown, pending, refused, missing and stale results all block Continue and show a cause with one recovery action. Refresh observes an existing result; it never resubmits an unknown action. Editing the tunnel ID or entering a replacement key withdraws Continue until the new inputs pass their check.

## 1. Sign in

Choose **Sign in**, or **Open ChatGPT** if Farol cannot recognize the existing page. Farol opens the retained ChatGPT page inside the same shell, with the sidebar still available. The toolbar shows **Setup · Sign in** and **Back to setup**. Finish signing in, then choose **Back to setup** to return to the Sign in step. Closing a sign-in popup, a failed or cancelled sign-in, and passive page observations never return you automatically. You can visit another area and select ChatGPT again without replacing its retained document or starting sign-in again. If the page fails to load, crashes or stops responding, Farol says so in its place and offers **Reload ChatGPT**, which opens the address the page was on when that is a chatgpt.com page other than a sign-in step. Navigation does not retry it. An address the page is refused is named in a line above the page; **Open in browser** appears only right after you pressed, in the page, a link that leads there, directly or through a redirect, and the address is an ordinary https one. The page draws its links, so check the named site before opening it; the button can be pressed a second after the line appears. What the page asks for by itself is said once until another page replaces it. A sign-in popup that fails or stays blank is closed, and the line offers **Try again**. When your signed-in page is recognized, Farol automatically saves the account-readiness check needed by the embedded ChatGPT test. **Check sign-in** remains available if the step still needs confirmation. Opening a page alone is not a passed check.

When **✓ Sign-in checked** appears, choose **Continue**. There is no skip in this guided flow. A connection used outside Farol can still have independent external verification; that does not replace this flow's sign-in check.

## 2. Workspaces

Choose **+ Add workspace** and select a workspace in the native picker. Farol saves **Read only** access and checks it immediately. Each row shows its path, saved access and **✓ Works** only when its access check matches this build and saved workspace identity.

- Choose **Read only** or **Read & write** on each row. Farol saves the choice and checks access again. ChatGPT manages action confirmations; Farol enforces the workspace access you approve.
- Use **Commands** to allow git, tests and builds. ChatGPT manages confirmations for command execution; Farol enforces your approved access. The existing command-access setting is shared across all workspaces: changing any row's toggle changes every row. These are not independent per-workspace command grants.
- Use **Check access** when a row has no current check. Changing access can invalidate other rows' checks; check those rows before continuing.
- **Remove [workspace name]** revokes access and keeps the files on disk.

At least one workspace is required in this guided flow, and every listed workspace must pass its check. A saved path alone does not establish working access. If access cannot be checked, confirm that the workspace still exists and this macOS account can open it. A pending or unconfirmed action blocks changes; refreshing only observes its saved result.

Workspace changes use the existing admitted stop/access/check operations. Finish the Workspaces step before reconnecting in the next step. A refused or unconfirmed stop is never repeated automatically.

## 3. Connect this Mac

The three cards show **Create a tunnel → Create a key → Copy both here**. Select a card to open its instructions at your own pace. The cards never sign in, create a tunnel or display a real tunnel ID or key.

1. Choose **Open OpenAI Tunnels** to open [OpenAI organization tunnels](https://platform.openai.com/settings/organization/tunnels).
2. Create a tunnel named **Farol** and select the ChatGPT workspace you intend to use. Copy its tunnel ID.
3. In the same organization's API keys, create a key named **Farol** with **Restricted** permissions. Allow **Tunnels: Read and Use**. Copy the key when it is shown.
4. Enter the **Tunnel ID** and **Key** in Farol, then choose **Connect** once.

Connect validates the `tunnel-client` bundled with Farol, saves the key through Farol's credential owner, starts the connection and checks its health. Only **✓ Connected** lets you continue. After a restart Farol restores the saved connection by itself and says **Connecting again…**; where it will not, it says **Not connected**, and **Connect** is the one step. This is a local connection check; the next step separately verifies access from ChatGPT.

A saved key is never read back into the form. The field clears on submission. For a returning profile, leave the field empty to use the saved key; enter a replacement only when details need to change. Connect uses the existing stop operation before replacing details on a running connection.

### If tunnel-client is unavailable

Check that the Farol installation is intact. The connection uses the validated client included with Farol; installing a separate client does not replace it. If the bundled client is unavailable, reinstall Farol from a verified package before trying a new connection.

If a key cannot be saved, check this account's key storage before reconnecting. A local storage error does not prove that OpenAI rejected the key. If connection health cannot be confirmed, keep the saved key and follow the displayed action. Never resubmit an action with an unconfirmed outcome.

## 4. Add to ChatGPT

The second three-card strip shows **Settings → Connectors**, **Enter your app details**, and **Test in ChatGPT**. Select a card to open its step-by-step instructions; the instructions stay open until you close them. Choose **Open ChatGPT Apps**, then open **Settings → Apps → Create** in ChatGPT and enter:

| Field      | Value                                         |
| ---------- | --------------------------------------------- |
| Name       | The editable app name shown in Farol          |
| Connection | **Tunnel**, with the tunnel ID shown in Farol |
| Sign-in    | **None**                                      |

Use the app attached to this exact tunnel. Keep development and production profiles and tunnels separate; the app's display name does not select the Farol environment. ChatGPT may require an eligible account, workspace permission or developer mode before it offers Create; see [OpenAI's custom-app setup guidance](https://help.openai.com/en/articles/12584461-developer-mode-and-full-mcp-connectors-in-chatgpt).

Return to Farol and choose **Test in ChatGPT** once. Farol selects the exact app name saved in Setup for this tunnel, sends one short request in a separate ordinary chat using Instant, and checks the matching receipt from this Mac. **Back to setup** returns from the embedded check without sending it again.

**✓ Everything works** means ChatGPT used Farol, reached this Mac and verified access to the approved workspace. The existing bounded check lists the approved root and verifies a receipt; it does **not** read a file's contents or prove that a README was read. A model's reply alone, a saved app name or a local connection is insufficient.

Choose **Start using Farol** when all four steps have current checks. This opens Home. Home shows **Finish setup** until the four checks are current. Once ready, it shows connection status with **Connection details**, any items needing attention and the latest activity with **Show all**.

After setup is complete, ordinary restarts and updates restore the local connection without sending another ChatGPT verification message. Home and the sidebar remember the saved ChatGPT setup. While the tunnel runs they show **Connected**. Only a current attachment check says **ChatGPT can reach this Mac**. A real connection failure or an unconfirmed operation still needs attention. **Check local connection**, under **Connection details** on Home, checks the local connection; **Ping** in the ChatGPT toolbar remains an optional, explicit diagnostic. Saved setup never grants current file or command access.

The sidebar stays visible on every page, including Setup. Use **Collapse sidebar** or **Expand sidebar** (⌃⌘S, also in the View menu) to switch between icons and labels. Farol remembers this choice. Narrow windows show the icon rail automatically and restore labels when widened. The renderer matches the native browser placement: 62 px collapsed, 58 px at compact widths (850 px and below), and 214 px expanded. Hover an icon for its name and state. Settings has its own **General**, **Appearance** and **Keyboard shortcuts** section list inside the page. Activity filters stay inside Activity.

## Chat conversations

No button or menu item opens the **Chat conversations** sheet at present, so a
conversation with a typed message, saved answers and stored replies cannot be
reached from the window.

## Settings and support

**Settings → General** has the Setup status card and **Open Setup**, **Install updates automatically**, **Version**, **Check for updates**, **Update recovery…** for a recorded update, and **Save support file…**. Appearance and Keyboard shortcuts remain separate pages. Workspace access, commands and connection setup belong in Setup.

If an action's result is unconfirmed, choose **Review unresolved actions** in the sidebar to open **Unresolved actions**. This control appears only while something is unresolved. Inspect the original action and use **Refresh status** to observe available evidence. Existing workspace edits also offer **Observe existing edit** and, after review, **Record result delivery**; other actions do not gain operation readback from refreshing. Refresh, navigation and reopening a page do not repeat it or turn uncertainty into success. Do not re-enter the key, rerun the ChatGPT test or change the connection to obtain a green status while an earlier action remains unconfirmed. The one exception is the Stop: you may press **Disconnect** or **Cancel** while other results are unconfirmed, and after a Stop that could not be confirmed you may press **Disconnect** again.

For support, save a support file from General and attach it to a GitHub issue. The export excludes messages, keys and file contents.
