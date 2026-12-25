// What the Linux test application imports as "electron".
const { paintUnshown } = require("../electron.mjs");

module.exports = paintUnshown(require("electron"));
