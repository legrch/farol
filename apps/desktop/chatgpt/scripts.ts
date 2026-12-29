// The main process builds source strings for the ChatGPT page's main world.
// The cancellation path is also computed in the host before dispatch.
export { cancelBindingPath } from "./scripts/host";
export {
  bindChatGptAppScript,
  verifyChatGptAppScript,
} from "./scripts/page/binding";
export {
  cancelBindScript,
  cancelConfirmationProbe,
  cancelTaskScript,
  stampTurnScript,
} from "./scripts/page/cancel";
export { composerHoldsContentProbe } from "./scripts/page/draft";
export { installManualAppGateScript } from "./scripts/page/gate";
export {
  chatGptUsageLimitPattern,
  taskProbeScript,
} from "./scripts/page/output";
export { activityProbe, readinessProbe } from "./scripts/page/probes";
export {
  chatgptTemporaryToggleLabels,
  dismissInstantPowerPickerScript,
  focusInstantPowerSliderScript,
  instantModelLabelPattern,
  lowerInstantPowerSliderScript,
  openInstantPowerPickerScript,
  openTemporaryPersonalizationScript,
  selectTemporaryPersonalizationScript,
  temporaryInstantProfileProbe,
} from "./scripts/page/profile";
export { collapseChatGptSidebarScript } from "./scripts/page/sidebar";
export {
  SIGN_IN_RETURN_SENTINEL,
  signInBannerRemovalScript,
  signInBannerScript,
} from "./scripts/page/signin";
export {
  MAX_PREPARED_COMPOSER_CHARACTERS,
  activateTaskScript,
  prepareTaskScript,
} from "./scripts/page/submission";
