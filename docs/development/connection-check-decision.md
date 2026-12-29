# Explicit connection check

Status: superseded by the owner's decision that the only check by hand is a plain
Ping. The earlier proposal (a recorded, one-time diagnostic with its own attempt
history and a separate full check) is not built into the window; Git keeps its
text.

A Ping is a mechanical send, as if the owner typed the message:

1. The window shows the ChatGPT home surface and sends
   `connector.test-connection` with an operation ID.
2. Main reserves the one ChatGPT task admission and uses the home route.
3. A composer draft refuses; otherwise a new ordinary chat is opened.
4. The chosen app is selected, `farol test` is typed and Send is clicked once.
5. The Ping ends at the click. It waits for no answer, reads no receipt, keeps
   none and gives no verdict; Activity logs the command and its outcome. A click whose result is not known is reported as
   unknown and never repeated by Farol.

Nothing about the connector's state or an earlier attempt refuses it. The first
proof of an app remains the Setup check.
