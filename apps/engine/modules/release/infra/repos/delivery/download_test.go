//go:build darwin || linux

package delivery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestRetireLocal(t *testing.T) {
	const archive = "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip"
	for _, scenario := range []string{"empty", "empty archive", "swapped folder", "foreign extraction", "nonempty archive", "bad digest", "wrong producer", "swap before move", "swap before unlink", "replace intent"} {
		t.Run(scenario, func(t *testing.T) {
			root, disk := updateRoot(t), New()
			name := "download-" + id
			directory := filepath.Join(root, name)
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			found, err := disk.Look(root, name)
			if err != nil || found == nil {
				t.Fatalf("witness: %+v %v", found, err)
			}
			producer := int64(os.Getppid())
			if scenario == "wrong producer" {
				producer++
			}
			intent := release.Intent{BuildID: digest, ArchiveSHA256: digest, Folder: &release.Folder{Step: release.Downloading, ID: id, Producer: release.Producer{PID: producer, Start: "Fri Nov 20 10:00:00 2026"}, Identity: &found.Identity}}
			if err := disk.Begin(root, intent); err != nil {
				t.Fatal(err)
			}
			pending, err := os.ReadFile(filepath.Join(root, intentFile))
			if err != nil {
				t.Fatal(err)
			}
			witness := digestOf(pending)
			if scenario == "bad digest" {
				witness = strings.Repeat("0", 64)
			}
			if scenario == "empty archive" || scenario == "nonempty archive" || strings.HasPrefix(scenario, "swap before") {
				sub := filepath.Join(directory, "github-updates")
				if err := os.Mkdir(sub, 0700); err != nil {
					t.Fatal(err)
				}
				var data []byte
				if scenario == "nonempty archive" {
					data = []byte("foreign")
				}
				if err := os.WriteFile(filepath.Join(sub, archive), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "foreign extraction" {
				sub := filepath.Join(directory, "farol-update-verify-Ab1234")
				if err := os.Mkdir(sub, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(sub, "sentinel"), []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			parent, err := os.Open(directory)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			if scenario == "swapped folder" {
				if err := os.Rename(directory, directory+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(directory, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(directory, "sentinel"), []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(directory, "github-updates", archive)
			swap := func() {
				if err := os.Rename(file, file+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "swap before move" {
				original := disk.system.exclusive
				disk.system.exclusive = func(fd int, from, to string) error {
					if from == archive {
						swap()
					}
					return original(fd, from, to)
				}
			}
			if scenario == "swap before unlink" {
				original := disk.system.unlink
				disk.system.unlink = func(fd int, entry string, flags int) error {
					if strings.HasPrefix(entry, ".retiring-") {
						if err := os.WriteFile(file, []byte("foreign"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return original(fd, entry, flags)
				}
			}
			if scenario == "replace intent" {
				original := disk.system.sync
				disk.system.sync = func(dir *os.File) error {
					if _, err := os.Lstat(directory); errors.Is(err, os.ErrNotExist) {
						pending = []byte("foreign")
						if err := os.WriteFile(filepath.Join(root, intentFile), pending, 0600); err != nil {
							t.Fatal(err)
						}
					}
					return original(dir)
				}
			}
			err = disk.retireLocal(context.Background(), root, parent, name, witness, os.Getppid())
			success := scenario == "empty" || scenario == "empty archive"
			if success {
				if err != nil {
					t.Fatalf("retire: %v", err)
				}
				if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("directory remains: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("unproved retirement accepted")
				}
				if _, err := os.Stat(directory); err != nil && scenario != "replace intent" {
					t.Fatalf("directory lost: %v", err)
				}
				switch scenario {
				case "swapped folder":
					if got, err := os.ReadFile(filepath.Join(directory, "sentinel")); err != nil || string(got) != "foreign" {
						t.Fatalf("foreign file: %q %v", got, err)
					}
					if _, err := os.Stat(directory + ".old"); err != nil {
						t.Fatalf("original directory lost: %v", err)
					}
				case "foreign extraction":
					if got, err := os.ReadFile(filepath.Join(directory, "farol-update-verify-Ab1234", "sentinel")); err != nil || string(got) != "foreign" {
						t.Fatalf("extraction: %q %v", got, err)
					}
				case "nonempty archive", "swap before move", "swap before unlink":
					if got, err := os.ReadFile(filepath.Join(directory, "github-updates", archive)); err != nil || string(got) != "foreign" {
						t.Fatalf("archive: %q %v", got, err)
					}
				}
			}
			after, err := os.ReadFile(filepath.Join(root, intentFile))
			if success && errors.Is(err, os.ErrNotExist) {
				return
			}
			if success || err != nil || string(after) != string(pending) {
				t.Fatalf("pending changed: %q %v", after, err)
			}
		})
	}
}

func TestSettleLocalRequiresBothOriginalRecords(t *testing.T) {
	for _, scenario := range []string{"unchanged", "pending", "ready", "producer", "phase", "missing archive", "changed archive"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			name := "download-" + id
			folder := filepath.Join(root, name)
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			found, err := r.Look(root, name)
			if err != nil || found == nil {
				t.Fatal(err)
			}
			parent, err := os.Open(folder)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			producer := int64(os.Getppid())
			if scenario == "producer" {
				producer++
			}
			intent := release.Intent{BuildID: digest, ArchiveSHA256: digestOf([]byte("archive")), Folder: &release.Folder{Step: release.Verifying, ID: id, Producer: release.Producer{PID: producer, Start: "Fri Nov 20 10:00:00 2026"}, Identity: &found.Identity}}
			if scenario == "phase" {
				intent.Folder.Step = release.Downloading
			}
			if err := r.Begin(root, intent); err != nil {
				t.Fatal(err)
			}
			expected := digestOf([]byte(content(t, root, intentFile)))
			handle := filepath.Join(folder, "github-updates", "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip")
			if err := os.Mkdir(filepath.Dir(handle), 0700); err != nil {
				t.Fatal(err)
			}
			if scenario != "missing archive" {
				data := []byte("archive")
				if scenario == "changed archive" {
					data = []byte("foreign")
				}
				if err := os.WriteFile(handle, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			record, err := r.Offer(root, release.Ready{ID: id, Handle: handle, Manifest: selection.Manifest{BuildID: digest, ArchiveSha256: digestOf([]byte("archive")), ArchiveSize: 7}})
			if err != nil {
				t.Fatal(err)
			}
			for label, file := range map[string]string{"ready": readyFile, "pending": intentFile} {
				if scenario == label {
					if err := os.WriteFile(filepath.Join(root, file), []byte(content(t, root, file)+" "), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			pending, before := content(t, root, intentFile), content(t, root, readyFile)
			err = r.finishLocal(t.Context(), root, parent, name, expected, os.Getppid(), record)
			if scenario == "unchanged" {
				if err != nil || !r.absent(root, intentFile) {
					t.Fatal("not settled", err)
				}
			} else if err == nil || content(t, root, intentFile) != pending {
				t.Fatal("accepted different intent")
			}
			if content(t, root, readyFile) != before {
				t.Fatal("ready changed")
			}
			if _, err := os.Stat(folder); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRetireLocalChecksReadyThroughoutSettlement(t *testing.T) {
	for _, scenario := range []string{"prior ready", "conflict during move", "conflict after sync"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			name := "download-" + id
			folder := filepath.Join(root, name)
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			found, err := r.Look(root, name)
			if err != nil || found == nil {
				t.Fatal(err)
			}
			intent := release.Intent{BuildID: digest, ArchiveSHA256: digest, Folder: &release.Folder{Step: release.Downloading, ID: id, Producer: release.Producer{PID: int64(os.Getppid()), Start: "Fri Nov 20 10:00:00 2026"}, Identity: &found.Identity}}
			if err := r.Begin(root, intent); err != nil {
				t.Fatal(err)
			}
			pending := content(t, root, intentFile)
			parent, err := os.Open(folder)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			readyID := id
			if scenario == "prior ready" {
				readyID = "fedcba9876543210fedcba9876543210"
			}
			if _, err := r.Offer(root, release.Ready{ID: readyID, Handle: "/prior", Manifest: selection.Manifest{Version: "1.0.0", ArchiveSize: 7}}); err != nil {
				t.Fatal(err)
			}
			ready := content(t, root, readyFile)
			if scenario != "prior ready" {
				if err := os.Remove(filepath.Join(root, readyFile)); err != nil {
					t.Fatal(err)
				}
			}
			inject := func() {
				if err := os.WriteFile(filepath.Join(root, readyFile), []byte(ready), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "conflict during move" {
				original := r.system.exclusive
				r.system.exclusive = func(fd int, from, to string) error {
					err := original(fd, from, to)
					if from == intentFile && err == nil {
						inject()
					}
					return err
				}
			}
			if scenario == "conflict after sync" {
				original := r.system.sync
				r.system.sync = func(dir *os.File) error {
					err := original(dir)
					if r.absent(root, name) && r.absent(root, intentFile) {
						inject()
					}
					return err
				}
			}
			err = r.retireLocal(t.Context(), root, parent, name, digestOf([]byte(pending)), os.Getppid())
			if (err == nil) != (scenario == "prior ready") {
				t.Fatalf("retirement: %v", err)
			}
			if content(t, root, readyFile) != ready {
				t.Fatal("ready changed")
			}
			if scenario == "conflict during move" && content(t, root, intentFile) != pending {
				t.Fatal("pending not restored")
			}
		})
	}
}

func TestPublishLocalRecords(t *testing.T) {
	for _, scenario := range []string{
		"new", "replace", "withdrawn", "swap prior", "interrupted before exchange", "interrupted after exchange",
		"foreign ready", "foreign pending", "foreign temporary", "changed archive", "changed after sync", "new pending after sync",
		"reject stale prior", "reject same build", "reject same archive", "reject same artifact",
		"reject invalid prior", "reject invalid candidate", "reject missing prior archive", "reject changed prior archive",
		"reject retired candidate", "lost final sync",
		"prior archive swapped after first sync", "prior archive swapped after exchange", "prior archive swapped after retirement",
	} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			parent, err := os.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			producer := release.Producer{PID: int64(os.Getppid()), Start: "Fri Nov 20 10:00:00 2026"}
			intent := release.Intent{BuildID: digest, ArchiveSHA256: digestOf([]byte("archive")), Folder: &release.Folder{Step: release.Downloading, ID: id, Producer: producer}}
			raw, err := encode(intentOf(intent))
			if err != nil {
				t.Fatal(err)
			}
			temp := intentFile + "." + r.ID()[:24]
			put := func(name string, data []byte) {
				if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			put(temp, raw)
			if err := r.publishLocal(t.Context(), root, parent, temp, digestOf(raw), "-", "-"); err != nil {
				t.Fatal(err)
			}
			put(temp, raw)
			if err := r.publishLocal(t.Context(), root, parent, temp, digestOf(raw), "-", "-"); err == nil {
				t.Fatal("overwrote prior allocation")
			}
			folder := filepath.Join(root, intent.Folder.Name())
			identity, err := r.Make(root, intent.Folder.Name())
			if err != nil {
				t.Fatal(err)
			}
			intent.Folder.Identity = &identity
			intent.Folder.Step = release.Verifying
			if err := r.Begin(root, intent); err != nil {
				t.Fatal(err)
			}
			pending := digestOf([]byte(content(t, root, intentFile)))
			handle := filepath.Join(folder, "github-updates", "3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip")
			if err := os.Mkdir(filepath.Dir(handle), 0700); err != nil {
				t.Fatal(err)
			}
			data := []byte("archive")
			if scenario == "changed archive" {
				data = []byte("foreign")
			}
			if err := os.WriteFile(handle, data, 0600); err != nil {
				t.Fatal(err)
			}
			manifest := selection.Manifest{
				Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta,
				Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.5.35-owner.beta.90", BuildVersion: "90",
				SourceCommit: strings.Repeat("a", 40), SourceTreeDigest: digest, BuildID: digest,
				ArtifactSha256: digestOf([]byte("candidate tree")), ArchiveSha256: intent.ArchiveSHA256,
				ArchiveName: "Farol-0.5.35-owner.beta.90-darwin-arm64.zip", ArchiveSize: 7, Platform: "darwin", Arch: "arm64", Signing: "unsigned",
			}
			switch scenario {
			case "reject retired candidate":
				manifest.Repository = "legrch/farol-releases"
			case "reject invalid candidate":
				manifest.Platform = "invalid"
			}
			value := release.Ready{ID: id, Handle: handle, Manifest: manifest}
			raw, err = readyBytes(value)
			if err != nil {
				t.Fatal(err)
			}
			temp = readyFile + "." + r.ID()[:24]
			put(temp, raw)
			previous := "-"
			var priorRecord, priorHandle string
			var exchanges, syncs int
			swapAt := map[string]int{
				"prior archive swapped after first sync": 1,
				"prior archive swapped after exchange":   2,
				"prior archive swapped after retirement": 3,
			}[scenario]
			switch scenario {
			case "foreign ready":
				put(readyFile, []byte("foreign"))
			case "foreign pending":
				put(intentFile, []byte("foreign"))
			case "foreign temporary":
				put(temp, []byte("foreign"))
			case "new", "changed archive", "changed after sync", "new pending after sync":
			default:
				priorData := []byte("earlier")
				value.Notes = "prior"
				value.ID = strings.Repeat("b", 32)
				priorHandle = filepath.Join(root, "download-"+value.ID, "github-updates", "86a1936d-27ee-475f-8011-b622241d4d9d.zip")
				value.Handle = priorHandle
				m := &value.Manifest
				m.Version, m.BuildVersion, m.ArchiveName = "0.5.34-owner.beta.89", "89", "Farol-0.5.34-owner.beta.89-darwin-arm64.zip"
				m.BuildID, m.ArtifactSha256 = digestOf([]byte("prior build")), digestOf([]byte("prior tree"))
				m.Platform, m.Repository = "darwin", "legrch/farol"
				switch scenario {
				case "withdrawn":
					m.Repository = "legrch/farol-releases"
				case "reject same build":
					m.BuildID = manifest.BuildID
				case "reject same archive":
					priorData = data
				case "reject same artifact":
					m.ArtifactSha256 = manifest.ArtifactSha256
				case "reject invalid prior":
					m.Platform = "invalid"
				}
				m.ArchiveSha256, m.ArchiveSize = digestOf(priorData), int64(len(priorData))
				if err := os.MkdirAll(filepath.Dir(priorHandle), 0700); err != nil {
					t.Fatal(err)
				}
				if scenario == "reject changed prior archive" {
					priorData = []byte("foreign")
				}
				if scenario != "reject missing prior archive" {
					if err := os.WriteFile(priorHandle, priorData, 0600); err != nil {
						t.Fatal(err)
					}
				}
				previous, err = r.Offer(root, value)
				if err != nil {
					t.Fatal(err)
				}
				priorRecord = content(t, root, readyFile)
				switch scenario {
				case "withdrawn":
					priorRecord = strings.Replace(priorRecord, "{", `{"helper":null,"archiveReleased":false,`, 1)
					put(readyFile, []byte(priorRecord))
					previous = digestOf([]byte(priorRecord))
				case "reject stale prior":
					value.Notes = "same build, new record"
					if _, err := r.Offer(root, value); err != nil {
						t.Fatal(err)
					}
					priorRecord = content(t, root, readyFile)
				}
				if swapAt != 0 {
					r.system.sync = func(dir *os.File) error {
						if err := dir.Sync(); err != nil {
							return err
						}
						syncs++
						if syncs == swapAt {
							if r.absent(root, exchangeFile) != (swapAt == 3) {
								t.Fatal("unexpected exchange witness at archive substitution")
							}
							if err := os.Rename(priorHandle, priorHandle+".original"); err != nil {
								t.Fatal(err)
							}
							if err := os.WriteFile(priorHandle, priorData, 0600); err != nil {
								t.Fatal(err)
							}
							original, err := os.Stat(priorHandle + ".original")
							if err != nil {
								t.Fatal(err)
							}
							replacement, err := os.Stat(priorHandle)
							if err != nil || os.SameFile(original, replacement) {
								t.Fatal("prior archive identity did not change", err)
							}
						}
						return nil
					}
				}
				if scenario == "lost final sync" {
					r.system.sync = func(dir *os.File) error {
						syncs++
						if syncs == 3 {
							return errChanged
						}
						return dir.Sync()
					}
				}
				r.system.exchange = func(fd int, from, to string) error {
					exchanges++
					if scenario == "interrupted before exchange" {
						return errChanged
					}
					if scenario == "swap prior" {
						put(readyFile, []byte("foreign"))
					}
					if err := exchange(fd, from, to); err != nil {
						return err
					}
					if scenario == "interrupted after exchange" {
						return errChanged
					}
					return nil
				}
			}
			if strings.HasPrefix(scenario, "reject ") {
				r.system.exclusive = func(int, string, string) error {
					t.Fatal("moved temporary before admission")
					return errChanged
				}
				err = r.publishLocal(t.Context(), root, parent, temp, digestOf(raw), pending, previous)
				if err == nil || exchanges != 0 || !r.absent(root, exchangeFile) || content(t, root, readyFile) != priorRecord ||
					content(t, root, temp) != string(raw) || digestOf([]byte(content(t, root, intentFile))) != pending {
					t.Fatal("mutated or accepted invalid replacement", err)
				}
				return
			}
			record := digestOf(raw)
			err = r.publishLocal(t.Context(), root, parent, temp, record, pending, previous)
			wantExchanges := 0
			if previous != "-" && swapAt != 1 {
				wantExchanges = 1
			}
			if exchanges != wantExchanges {
				t.Fatalf("exchange calls: got %d, want %d", exchanges, wantExchanges)
			}
			if swapAt != 0 {
				if syncs != swapAt || !errors.Is(err, errChanged) || digestOf([]byte(content(t, root, intentFile))) != pending ||
					content(t, filepath.Dir(priorHandle), filepath.Base(priorHandle)) != "earlier" ||
					content(t, filepath.Dir(priorHandle), filepath.Base(priorHandle)+".original") != "earlier" {
					t.Fatalf("archive substitution at sync %d: syncs=%d, err=%v", swapAt, syncs, err)
				}
			}
			switch scenario {
			case "lost final sync":
				if syncs != 3 || !errors.Is(err, errChanged) || !r.absent(root, exchangeFile) ||
					content(t, root, readyFile) != string(raw) || digestOf([]byte(content(t, root, intentFile))) != pending {
					t.Fatalf("lost final sync: syncs=%d, err=%v", syncs, err)
				}
				fresh := New()
				fresh.system.exchange = func(int, string, string) error {
					t.Fatal("startup exchanged the records again")
					return errChanged
				}
				move := fresh.system.exclusive
				fresh.system.exclusive = func(fd int, from, to string) error {
					if from != intentFile || !strings.HasPrefix(to, retirementPrefix) {
						t.Fatalf("unexpected recovery move %s -> %s", from, to)
					}
					return move(fd, from, to)
				}
				m := settleMachine{folder: settleFolder{root: root}, runs: "source"}
				source, running := settleBuild(m.runs)
				running.Version, running.Channel = "0.5.34-owner.beta.89", selection.OwnerBeta
				result, e := m.service(fresh).Settle(t.Context(), service.SettleCommand{
					Root: root, Slot: settleSlot, Running: running, Source: &service.Source{Digest: source.Digest},
				})
				if e != nil || result.Outcome != service.Offered || result.Record != record || result.Handle != handle ||
					!fresh.absent(root, intentFile) || !fresh.absent(root, exchangeFile) || content(t, root, readyFile) != string(raw) ||
					content(t, filepath.Dir(priorHandle), filepath.Base(priorHandle)) != "earlier" ||
					content(t, filepath.Dir(handle), filepath.Base(handle)) != "archive" {
					t.Fatalf("fresh recovery after failed sync: %+v, %v", result, e)
				}
			case "prior archive swapped after retirement":
				fresh := New()
				owner, claimErr := fresh.Claim(root)
				if claimErr != nil {
					t.Fatal(claimErr)
				}
				defer owner.Release()
				if !fresh.absent(root, exchangeFile) || content(t, root, readyFile) != string(raw) ||
					digestOf([]byte(content(t, root, intentFile))) != pending || content(t, filepath.Dir(handle), filepath.Base(handle)) != "archive" {
					t.Fatal("fresh owner lost the published offer or pending evidence")
				}
			case "new", "replace", "withdrawn", "changed after sync", "new pending after sync":
				if err != nil || !r.absent(root, exchangeFile) || content(t, root, readyFile) != string(raw) {
					t.Fatal("not published", err)
				}
			case "swap prior", "interrupted before exchange", "interrupted after exchange", "prior archive swapped after first sync", "prior archive swapped after exchange":
				if err == nil || content(t, root, intentFile) == "" {
					t.Fatal("confirmed interrupted exchange")
				}
				if owner, e := New().Claim(root); e == nil {
					owner.Release()
					t.Fatal("unfenced fresh owner")
				}
				fresh := settleMachine{folder: settleFolder{root: root}, runs: "source"}
				// The start ends the exchange. The new offer then settles its download;
				// before the exchange the producer of it, this process, is still at work.
				answer, settledDownload := "UPDATE_RECOVERY_UNAVAILABLE", false
				switch scenario {
				case "interrupted before exchange", "prior archive swapped after first sync":
					answer = "UPDATE_STAGING_OUTCOME_UNKNOWN"
				case "interrupted after exchange", "prior archive swapped after exchange":
					answer, settledDownload = "ready", true
				}
				if got, _ := fresh.start(t, New()); got != answer || r.absent(root, intentFile) != settledDownload ||
					!settledDownload && digestOf([]byte(content(t, root, intentFile))) != pending || content(t, filepath.Dir(handle), filepath.Base(handle)) != "archive" {
					t.Fatalf("fresh recovery crossed exchange fence: %s", got)
				}
				visible := record
				if scenario == "interrupted before exchange" || swapAt == 1 {
					visible = previous
				}
				if digestOf([]byte(content(t, root, readyFile))) != visible {
					t.Fatal("lost offer")
				}
				if scenario != "swap prior" {
					if !r.absent(root, exchangeFile) {
						t.Fatal("the exchange was not ended")
					}
				} else if content(t, root, exchangeFile) != "foreign" {
					t.Fatal("lost foreign evidence")
				}
			case "foreign ready":
				if err == nil || content(t, root, readyFile) != "foreign" {
					t.Fatal("overwrote foreign ready")
				}
			default:
				if err == nil || !r.absent(root, readyFile) {
					t.Fatal("unexpected offer")
				}
			}
			if strings.HasSuffix(scenario, "after sync") {
				target := readyFile
				if scenario == "new pending after sync" {
					target = intentFile
				}
				r.system.sync = func(dir *os.File) error { put(target, []byte("foreign")); return dir.Sync() }
				owner, err := r.Claim(root)
				if err != nil {
					t.Fatal(err)
				}
				defer owner.Release()
				if err := r.SettleNew(root, intent, record, owner); err == nil || content(t, root, target) != "foreign" {
					t.Fatal("confirmed replacement")
				}
			}
		})
	}
}
