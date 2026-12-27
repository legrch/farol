//go:build darwin

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"golang.org/x/sys/unix"
)

// LaunchServices starts the production CGO-free launcher and real Electron.
// Electron passes the launcher's inherited pipes to an engine of its own, this
// test binary in that role (engine_test.go), and does nothing with the helper
// itself: the launcher keeps a helper only from a child of its desktop. The
// engine starts the Go live helper, has the launcher keep it, dispatches the real
// fd3/4 protocol and ends before Electron quits, so the helper outlives it. Its
// explicitly bound home and app trees are disposable; the desktop adapter's
// OS-home selection is not used. No window, owner state, shared slot or package
// acceptance.
func TestDesktopLauncherNativeRelaunchAfterHelper(t *testing.T) {
	t.Run("the slot holds the new build", func(t *testing.T) { desktopLauncherWitness(t, false) })
	// The update fails before the exchange: the root that waits for the helper
	// runs from the very bundle the helper then opens.
	t.Run("the predecessor is the slot bundle itself", func(t *testing.T) { desktopLauncherWitness(t, true) })
}

func desktopLauncherWitness(t *testing.T, untouched bool) {
	if os.Getenv("FAROL_DESKTOP_LAUNCHER_NATIVE") != "1" {
		t.Skip("explicit hidden LaunchServices lane required")
	}
	liveNativeRequire(t)
	electron := os.Getenv("FAROL_TEST_HELPER_ELECTRON")
	if !filepath.IsAbs(electron) {
		t.Fatal("explicit reviewed runtime required")
	}
	f := newLiveNativeFixture(t, true)
	// No t.TempDir cleanup: any unknown process/effect retains this root.
	t.Log("LaunchServices witness:", f.dir)
	// LaunchServices resolves the app through a separate service. Keep fixture
	// records private while allowing traversal to the bundle and its executable.
	if err := os.Chmod(f.dir, 0711); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(f.dir, "Farol Lifetime Witness.app")
	slotApp := filepath.Join(f.home, "Applications", "Farol.app")
	if untouched {
		app = slotApp
		if err := os.RemoveAll(app); err != nil {
			t.Fatal(err)
		}
	}
	contents := filepath.Join(app, "Contents")
	resources := filepath.Join(contents, "Resources", "app")
	for _, p := range []string{resources, filepath.Join(contents, "MacOS"), filepath.Join(contents, "Frameworks")} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	binary, err := os.ReadFile(execNativeCompiled(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resources, "farol-backend"), binary, 0555); err != nil {
		t.Fatal(err)
	}
	// Runtime is an explicit fixture input. This is not a candidate package.
	if err := os.Symlink(filepath.Dir(filepath.Dir(filepath.Dir(electron))), filepath.Join(contents, "Frameworks", "Electron Runtime.app")); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>Farol</string><key>CFBundleIdentifier</key><string>io.github.legrch.farol.lifetime-witness.` + filepath.Base(f.dir) + `</string><key>CFBundleName</key><string>Farol Lifetime Witness</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleInfoDictionaryVersion</key><string>6.0</string><key>CFBundleShortVersionString</key><string>0.5.16</string><key>LSMinimumSystemVersion</key><string>13.0</string><key>CFBundleDevelopmentRegion</key><string>en</string><key>CFBundleVersion</key><string>1</string></dict></plist>`
	launcher := "#!/bin/sh\nexec \"" + filepath.Join(resources, "farol-backend") + "\" run-desktop-launcher 2>\"" + filepath.Join(f.dir, "guardian.log") + "\"\n"
	for p, data := range map[string]string{filepath.Join(contents, "Info.plist"): plist, filepath.Join(contents, "MacOS", "Farol"): launcher, filepath.Join(resources, "package.json"): `{"name":"farol-lifetime-witness","main":"index.cjs"}`} {
		mode := os.FileMode(0644)
		if p == filepath.Join(contents, "MacOS", "Farol") {
			mode = 0755
		}
		if err := os.WriteFile(p, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	const source = `const {app}=require('electron'); const fs=require('node:fs'); const path=require('node:path'); const {execFileSync}=require('node:child_process');
const root=ROOT; app.setPath('userData',path.join(root,'electron-profile'));
app.whenReady().then(()=>{app.dock?.hide(); let started=false;
const watcher=fs.watch(root,()=>{if(started||!fs.existsSync(path.join(root,'plan.json')))return; started=true; watcher.close();
(async()=>{const plan=JSON.parse(fs.readFileSync(path.join(root,'plan.json'),'utf8'));
if(process.env.FAROL_DESKTOP_LIFETIME!=='1'||![7,8].every(fd=>fs.fstatSync(fd).isFIFO()))throw Error('fixture guardian unavailable');
const out=fs.openSync(path.join(root,'engine.stdout'),'wx',0o600), err=fs.openSync(path.join(root,'engine.stderr'),'wx',0o600);
const engine=require('node:child_process').spawn(plan.engine,[],{cwd:'/',env:{PATH:'/usr/bin:/bin',LANG:'C.UTF-8',ROLE:root},stdio:['ignore',out,err,'ignore',7,8]});
fs.closeSync(out);fs.closeSync(err);
const code=await new Promise((resolve,reject)=>{engine.on('error',reject);engine.on('exit',resolve);});
fs.writeFileSync(path.join(root,'engine-exit.json'),JSON.stringify({pid:engine.pid,code}),{flag:'wx',mode:0o600});
if(code!==0)throw Error('fixture engine failed');
const frame=JSON.parse(fs.readFileSync(path.join(root,'frame.json'),'utf8'));
fs.writeFileSync(path.join(root,'handoff.tmp'),JSON.stringify(frame),{flag:'wx',mode:0o600});
fs.renameSync(path.join(root,'handoff.tmp'),path.join(root,'handoff.json'));
if(frame.phase!=='waiting_for_exit')throw Error('fixture handoff not ready');
fs.writeFileSync(path.join(plan.state,'last-quit.json'),JSON.stringify({schema:1,at:new Date().toISOString(),drained:true,unconfirmed:[]}),{mode:0o600});
fs.unlinkSync(path.join(plan.state,'running.json')); app.quit();
})().catch(e=>{fs.appendFileSync(path.join(root,'fixture-error'),String(e));app.exit(79);});});
const start=execFileSync('/bin/ps',['-p',String(process.pid),'-o','lstart='],{encoding:'utf8'}).trim();
fs.writeFileSync(path.join(root,'desktop.tmp'),JSON.stringify({pid:process.pid,start,parent:process.ppid}),{flag:'wx',mode:0o600});
fs.renameSync(path.join(root,'desktop.tmp'),path.join(root,'desktop.json'));});`
	script := strings.ReplaceAll(strings.ReplaceAll(source, "ROLE", engineRoleEnv), "ROOT", string(closedHelperJSON(t, f.dir)))
	if err := os.WriteFile(filepath.Join(resources, "index.cjs"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	// Electron can run only what lies in the fixture folder.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	engineBytes, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(f.dir, "engine")
	if err := os.WriteFile(engine, engineBytes, 0555); err != nil {
		t.Fatal(err)
	}
	var sourceDigest, targetDigest string
	if untouched {
		sourceDigest = desktopWitnessSlot(t, f, electron, app, script)
		execNativeTree(t, filepath.Join(f.operation, "staged.app"), "oracle.bplist")
	} else {
		targetDigest = desktopWitnessTarget(t, f, electron)
	}
	// -g starts the old fixture hidden. The helper's later launch uses the
	// production relaunch arguments and the newly installed canonical slot.
	if output, err := exec.Command("/usr/bin/open", "-g", "-a", app).CombinedOutput(); err != nil {
		t.Fatalf("fixture open: %v %s", err, output)
	}
	var desktop struct {
		PID    int    `json:"pid"`
		Start  string `json:"start"`
		Parent int    `json:"parent"`
	}
	until := time.Now().Add(90 * time.Second)
	waitFile := func(name string) []byte {
		t.Helper()
		for time.Now().Before(until) {
			if b, err := os.ReadFile(filepath.Join(f.dir, name)); err == nil {
				return b
			}
			time.Sleep(10 * time.Millisecond)
		}
		var evidence []string
		for _, filename := range []string{"guardian.log", "successor-guardian.log", "fixture-error", "engine.stderr", "helper.stderr"} {
			data, err := os.ReadFile(filepath.Join(f.dir, filename))
			if err == nil {
				if len(data) > 4096 {
					data = data[:4096]
				}
				evidence = append(evidence, filename+": "+string(data))
			} else {
				evidence = append(evidence, filename+": "+err.Error())
			}
		}
		t.Fatalf("missing %s; retain %s; %s", name, f.dir, strings.Join(evidence, "; "))
		return nil
	}
	if json.Unmarshal(waitFile("desktop.json"), &desktop) != nil || desktop.PID <= 1 || desktop.Parent <= 1 {
		t.Fatal("fixture desktop identity unknown")
	}
	queue, err := unix.Kqueue()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(queue)
	change := unix.Kevent_t{Ident: uint64(desktop.Parent), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT | unix.EV_RECEIPT, Fflags: unix.NOTE_EXIT | unix.NOTE_EXITSTATUS | unix.NOTE_EXIT_DETAIL}
	var receipt [1]unix.Kevent_t
	n, err := unix.Kevent(queue, []unix.Kevent_t{change}, receipt[:], nil)
	if err != nil || n != 1 || receipt[0].Data != 0 {
		t.Fatal("original guardian observation unavailable", err)
	}
	f.predecessorPID, f.processStart = desktop.PID, desktop.Start
	f.startedAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	marker := closedHelperJSON(t, map[string]any{"schema": 1, "pid": desktop.PID, "processStart": desktop.Start, "startedAt": f.startedAt, "bootTime": nil})
	if err := os.WriteFile(filepath.Join(f.statePath, "running.json"), marker, 0600); err != nil {
		t.Fatal(err)
	}
	request := f.request("apply", true)
	if untouched {
		request["source"].(map[string]any)["digest"] = sourceDigest
	} else {
		request["target"].(map[string]any)["digest"] = targetDigest
	}
	request["waitSeconds"] = 90
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), closedHelperJSON(t, request))
	if err != nil {
		t.Fatal(err)
	}
	slot, err := protocol.BuildSlotBinding(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.operation, "slot-binding.json"), slot, 0600); err != nil {
		t.Fatal(err)
	}
	if untouched {
		// The first journal write fails in an unwritable operation directory,
		// before any exchange.
		if err := os.Chmod(f.operation, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(f.operation, 0700) })
	}
	plan := closedHelperJSON(t, map[string]any{"engine": engine, "binary": execNativeCompiled(t), "request": request, "state": f.statePath})
	if err := os.WriteFile(filepath.Join(f.dir, "plan.tmp"), plan, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.dir, "plan.tmp"), filepath.Join(f.dir, "plan.json")); err != nil {
		t.Fatal(err)
	}
	var handoff struct {
		Phase string `json:"phase"`
	}
	if json.Unmarshal(waitFile("handoff.json"), &handoff) != nil || handoff.Phase != "waiting_for_exit" {
		t.Fatal("helper was not ready")
	}
	var events [1]unix.Kevent_t
	timeout := unix.NsecToTimespec(int64(time.Until(until)))
	n, err = unix.Kevent(queue, nil, events[:], &timeout)
	if err != nil || n != 1 || events[0].Fflags&unix.NOTE_EXIT == 0 || events[0].Data != 0 {
		t.Fatalf("original guardian terminal missing/nonzero: %d %v %+v; retain %s", n, err, events, f.dir)
	}
	log := execNativeRead(t, filepath.Join(f.dir, "guardian.log"))
	if !strings.Contains(log, "desktop_launcher_helper_exit") || !strings.Contains(log, "desktop_launcher_desktop_exit") {
		t.Fatal("original helper terminal missing: ", log)
	}
	// Electron recorded the engine's exit before it wrote the handoff and quit,
	// and the helper goes on only after that Quit.
	var ended struct{ PID, Code int }
	if err := json.Unmarshal(waitFile("engine-exit.json"), &ended); err != nil || ended.PID <= 1 || ended.PID == desktop.PID || ended.Code != 0 || unix.Kill(ended.PID, 0) != unix.ESRCH {
		t.Fatalf("engine did not end cleanly: %+v %v", ended, err)
	}
	if strings.Index(log, "desktop_launcher_desktop_exit") > strings.Index(log, "desktop_launcher_helper_exit") {
		t.Fatal("the helper ended before the desktop, so maybe before the engine: ", log)
	}
	if untouched {
		if _, err := os.Lstat(filepath.Join(f.operation, "journal.json")); !os.IsNotExist(err) {
			t.Fatal("the update was to fail before its first journal write", err)
		}
	} else {
		if !strings.Contains(log, "waitStatus=0") {
			t.Fatal("real helper did not exit cleanly: ", log)
		}
		if f.phase(t) != "completed" {
			t.Fatal("real helper did not complete disposable relaunch")
		}
		if !strings.Contains(execNativeRead(t, filepath.Join(f.dir, "terminal.json")), `"phase": "completed"`) {
			t.Fatal("real helper terminal did not complete")
		}
		if !strings.Contains(execNativeRead(t, filepath.Join(slotApp, "Contents/Info.plist")), "<string>io.github.legrch.farol</string>") {
			t.Fatal("target not installed")
		}
	}
	var successor struct {
		PID, Parent           int
		Exe, AppPath, Version string
		Argv                  []string
	}
	if err := json.Unmarshal(waitFile("successor.json"), &successor); err != nil || successor.PID <= 1 || successor.Parent <= 1 || successor.PID == desktop.PID || successor.Parent == desktop.Parent || successor.Version != "1.2.3" || !strings.Contains(successor.Exe, filepath.Join(f.home, "Applications/Farol.app/Contents/Frameworks/Electron Runtime.app/")) || successor.AppPath != filepath.Join(f.home, "Applications/Farol.app/Contents/Resources/app") {
		t.Fatalf("canonical successor identity invalid: %+v %v; retain %s", successor, err, f.dir)
	}
	hintPrefix := "--farol-installed-update-relaunch="
	if len(successor.Argv) == 0 || !strings.HasPrefix(successor.Argv[len(successor.Argv)-1], hintPrefix) {
		t.Fatal("successor did not receive correlated launch hint")
	}
	var hint struct {
		OperationID string `json:"operationId"`
		Action      string `json:"action"`
		Phase       string `json:"phase"`
		BuildID     string `json:"buildId"`
		Helper      struct {
			PID          int64  `json:"pid"`
			ProcessStart string `json:"processStart"`
		} `json:"helper"`
	}
	var helper struct {
		PID          int64  `json:"pid"`
		ProcessStart string `json:"processStart"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(successor.Argv[len(successor.Argv)-1], hintPrefix)), &hint); err != nil {
		t.Fatalf("successor launch hint invalid: %v", err)
	}
	if err := json.Unmarshal(waitFile("helper.json"), &helper); err != nil {
		t.Fatalf("helper identity unavailable: %v", err)
	}
	wantPhase, wantBuild := "completed", request["target"].(map[string]any)["buildId"]
	if untouched {
		wantPhase, wantBuild = "rollback_completed", request["source"].(map[string]any)["buildId"]
	}
	if hint.OperationID != request["operationId"] || hint.Action != request["action"] || hint.Phase != wantPhase || hint.BuildID != wantBuild || hint.Helper.PID != helper.PID || hint.Helper.ProcessStart != helper.ProcessStart {
		t.Fatal("successor launch hint does not match request and observed helper")
	}
	change = unix.Kevent_t{Ident: uint64(successor.Parent), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT | unix.EV_RECEIPT, Fflags: unix.NOTE_EXIT | unix.NOTE_EXITSTATUS | unix.NOTE_EXIT_DETAIL}
	n, err = unix.Kevent(queue, []unix.Kevent_t{change}, receipt[:], nil)
	if err != nil || n != 1 || receipt[0].Data != 0 {
		t.Fatalf("successor guardian observation unavailable: %v; retain %s", err, f.dir)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "successor.quit"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("original guardian=%d desktop=%d successor guardian=%d desktop=%d: %s", desktop.Parent, desktop.PID, successor.Parent, successor.PID, log)
	// The test-owned successor must leave normally before its disposable tree
	// is removed; no production process or profile was used.
	timeout = unix.NsecToTimespec(int64((10 * time.Second)))
	n, err = unix.Kevent(queue, nil, events[:], &timeout)
	if err != nil || n != 1 || events[0].Fflags&unix.NOTE_EXIT == 0 || events[0].Data != 0 {
		t.Fatalf("successor guardian terminal missing/nonzero: %d %v %+v; retain %s", n, err, events, f.dir)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "successor-timeout")); err == nil {
		t.Fatalf("successor timed out; retain %s", f.dir)
	}
	if untouched {
		if err := os.Chmod(f.operation, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(f.dir); err != nil {
		t.Fatal(err)
	}
}

// desktopWitnessSlot puts a runnable predecessor into the slot itself and
// returns its digest. Its one script starts as the predecessor, and as the
// successor when the launch carries the hint.
func desktopWitnessSlot(t *testing.T, f *liveNativeFixture, electron, slot, predecessor string) string {
	t.Helper()
	desktopWitnessTarget(t, f, electron)
	if err := os.RemoveAll(slot); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.operation, "staged.app"), slot); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(slot, "Contents", "Resources", "app", "index.cjs")
	script := "if(process.argv.some(a=>a.startsWith('--farol-installed-update-relaunch='))){\n" + execNativeRead(t, index) + "\n}else{\n" + predecessor + "\n}\n"
	if err := os.WriteFile(index, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	// Both roots write here: the first one's lines must survive the second.
	launcher := filepath.Join(slot, "Contents", "MacOS", "Farol")
	appended := "#!/bin/sh\nexec \"$(/usr/bin/dirname \"$0\")/../Resources/app/farol-backend\" run-desktop-launcher \"$@\" 2>>\"" + filepath.Join(f.dir, "guardian.log") + "\"\n"
	if err := os.WriteFile(launcher, []byte(appended), 0755); err != nil {
		t.Fatal(err)
	}
	return desktopWitnessDigest(t, slot)
}

// The target is a runnable, disposable image in the admitted owner-home slot.
// The original desktop above is registered under a distinct fixture bundle ID.
// This target retains the production bundle identity checks and a real nested
// Electron runtime; it is never copied into the owner's /Applications.
func desktopWitnessTarget(t *testing.T, f *liveNativeFixture, electron string) string {
	t.Helper()
	stage := filepath.Join(f.operation, "staged.app")
	if err := os.RemoveAll(stage); err != nil {
		t.Fatal(err)
	}
	resources := filepath.Join(stage, "Contents", "Resources", "app")
	frameworks := filepath.Join(stage, "Contents", "Frameworks")
	if err := os.MkdirAll(filepath.Join(stage, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(resources, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(frameworks, 0755); err != nil {
		t.Fatal(err)
	}
	runtimeApp := filepath.Dir(filepath.Dir(filepath.Dir(electron)))
	if out, err := exec.Command("/usr/bin/ditto", runtimeApp, filepath.Join(frameworks, "Electron Runtime.app")).CombinedOutput(); err != nil {
		t.Fatalf("copy fixture runtime: %v %s", err, out)
	}
	backend := execNativeCompiled(t)
	if out, err := exec.Command("/usr/bin/ditto", backend, filepath.Join(resources, "farol-backend")).CombinedOutput(); err != nil {
		t.Fatalf("copy fixture backend: %v %s", err, out)
	}
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>Farol</string><key>CFBundleIdentifier</key><string>io.github.legrch.farol</string><key>CFBundleName</key><string>Farol</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>1.2.3</string><key>CFBundleVersion</key><string>1</string></dict></plist>`
	launcher := "#!/bin/sh\nexec \"$(/usr/bin/dirname \"$0\")/../Resources/app/farol-backend\" run-desktop-launcher \"$@\" 2>\"" + filepath.Join(f.dir, "successor-guardian.log") + "\"\n"
	const successor = `const {app}=require('electron');const fs=require('node:fs');const path=require('node:path');
const root=ROOT;app.setPath('userData',path.join(root,'successor-profile'));
app.whenReady().then(()=>{app.dock?.hide();
const evidence={pid:process.pid,parent:process.ppid,exe:process.execPath,appPath:app.getAppPath(),version:app.getVersion(),argv:process.argv.slice(1)};
const quit=path.join(root,'successor.quit');let done=false;
const finish=()=>{if(done||!fs.existsSync(quit))return;done=true;watcher.close();app.quit();};
const watcher=fs.watch(root,finish);
fs.writeFileSync(path.join(root,'successor.tmp'),JSON.stringify(evidence),{flag:'wx',mode:0o600});
fs.renameSync(path.join(root,'successor.tmp'),path.join(root,'successor.json'));
finish();
setTimeout(()=>{fs.writeFileSync(path.join(root,'successor-timeout'),'fixture timeout');app.exit(79);},20000).unref();
});`
	files := map[string]string{
		filepath.Join(stage, "Contents", "Info.plist"):     plist,
		filepath.Join(stage, "Contents", "MacOS", "Farol"): launcher,
		filepath.Join(resources, "build-identity.json"):    execNativeTestdata(t, "oracle.json"),
		filepath.Join(resources, "package.json"):           `{"name":"farol-lifetime-successor","version":"1.2.3","main":"index.cjs"}`,
		filepath.Join(resources, "index.cjs"):              strings.ReplaceAll(successor, "ROOT", string(closedHelperJSON(t, f.dir))),
	}
	for path, data := range files {
		mode := os.FileMode(0644)
		if strings.HasSuffix(path, "/MacOS/Farol") {
			mode = 0755
		}
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	return desktopWitnessDigest(t, stage)
}

func desktopWitnessDigest(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	_, _ = h.Write([]byte("farol.tree-digest/v2\x00"))
	put32 := func(n int) { var b [4]byte; binary.BigEndian.PutUint32(b[:], uint32(n)); _, _ = h.Write(b[:]) }
	var walk func(string, string)
	walk = func(dir, prefix string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		sort.Slice(entries, func(i, j int) bool {
			a, b := utf16.Encode([]rune(entries[i].Name())), utf16.Encode([]rune(entries[j].Name()))
			for k := 0; k < len(a) && k < len(b); k++ {
				if a[k] != b[k] {
					return a[k] < b[k]
				}
			}
			return len(a) < len(b)
		})
		for _, entry := range entries {
			name := prefix + entry.Name()
			p := filepath.Join(dir, entry.Name())
			var st syscall.Stat_t
			if err := syscall.Lstat(p, &st); err != nil {
				t.Fatal(err)
			}
			put32(len([]byte(name)))
			_, _ = h.Write([]byte(name))
			switch st.Mode & syscall.S_IFMT {
			case syscall.S_IFDIR:
				_, _ = h.Write([]byte{'d'})
				put32(int(st.Mode & 07777))
				walk(p, name+"/")
			case syscall.S_IFREG:
				_, _ = h.Write([]byte{'f'})
				put32(int(st.Mode & 07777))
				data, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(data)
				_, _ = h.Write(sum[:])
			case syscall.S_IFLNK:
				_, _ = h.Write([]byte{'l'})
				put32(int(st.Mode & 07777))
				link, err := os.Readlink(p)
				if err != nil {
					t.Fatal(err)
				}
				put32(len([]byte(link)))
				_, _ = h.Write([]byte(link))
			default:
				t.Fatalf("unsupported staged object: %s", p)
			}
		}
	}
	walk(root, "")
	return hex.EncodeToString(h.Sum(nil))
}
