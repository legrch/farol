// The main process of the Linux test application: the shipping entry, with the
// spelling dictionary's source and outside names closed before the application
// makes a session.
import { app } from "electron";
import { keepDictionaryLocal, keepNamesLocal } from "../electron.mjs";
import "../../../src/apps/desktop/desktop-entry.ts";

keepDictionaryLocal(app);
keepNamesLocal(app);
