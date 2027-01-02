// What each command is called where the owner reads of it.
// What a refused row calls the action the owner asked for.
export const actionNames: Readonly<Record<string, string>> = {
  "chatgpt.open-browser": "Opening ChatGPT",
  "chatgpt.open-sign-in": "Opening sign-in",
  "chatgpt.present-browser": "Opening ChatGPT",
  "chatgpt.verify": "Checking sign-in",
  claude: "Changing Claude access",
  "computer.add-workspace": "Adding a workspace",
  "computer.guide-folder": "Changing workspace access",
  "computer.keep-settings": "Using the saved settings",
  "computer.remove-workspace": "Removing a workspace",
  "computer.update-commands": "Withdrawing command access",
  "computer.rename": "Renaming a workspace",
  "connector.check-health": "Checking the connection",
  "connector.discover-client": "Finding the connection helper",
  "connector.repair": "Repairing the connection",
  "connector.save-and-connect": "Saving and connecting",
  "connector.select-chatgpt-app": "Choosing the ChatGPT app",
  "connector.start": "Connecting",
  "connector.stop": "Disconnecting",
  "support.export": "Exporting the support file",
};
