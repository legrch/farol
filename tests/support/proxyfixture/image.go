//go:build darwin || linux

package proxyfixture

// Image has fixed bytes, shell builtins only: no descendants, external sleep or network.
// The ten-second self-exit is independent of Close; it never upgrades an
// unknown Close/Wait. TERM proof is written before exit by this exact child.
const Image = `#!/bin/bash
[ "$#" -eq 4 ] && [ "$1" = app-server ] && [ "$2" = proxy ] && [ "$3" = --sock ] && [ "$4" = "$HOME/p.sock" ] || exit 64
[ "$PWD" = "$HOME" ] && [ "PATH=$PATH" = "` + Path + `" ] && [ "$NO_COLOR" = 1 ] && [ "$TERM" = dumb ] || exit 66
trap 'printf "%s\n" "$$" > "$HOME/term.pid"; exit 0' TERM
printf '%s\n' "$$" > "$HOME/child.pid" || exit 65
SECONDS=0
while [ "$SECONDS" -lt 10 ]; do
  IFS= read -r -t 1 unused || :
done
exit 70
`
