// The wait of a finished load for its submission gate. Every install gets an
// increasing id and only the latest may conclude the wait, and only while the
// load is still pending: a result of an earlier or later-superseded install
// does nothing, and the wait is consumed before any side effect so it ends
// exactly once. A full navigation, a failure or a lost page ends it without
// concluding, and the install outstanding then can never conclude it.
export function installWait() {
  let sequence = 0;
  let latest = 0;
  let pending = false;
  return {
    // An install starts. A finished load also opens the wait.
    begin: (opensWait: boolean): number => {
      sequence += 1;
      latest = sequence;
      if (opensWait) pending = true;
      return latest;
    },
    end: (): void => {
      pending = false;
      sequence += 1;
      latest = sequence;
    },
    // The install is still the latest one and no end() came after it. A
    // result of any other install, success or failure, describes a document or
    // a wait that has moved on and must change nothing.
    isLatest: (id: number): boolean => id === latest,
    // True once, for the latest install of a load that is still pending.
    claim: (id: number): boolean => {
      if (!pending || id !== latest) return false;
      pending = false;
      return true;
    },
  };
}
