package main

// Check for updates (Help, on every system).
// Only when the user chooses the command, the app asks GitHub for the latest published release of mormitech/mormiview
// (internal/update) and says what it found. If there is a newer version, the user may have it downloaded and installed;
// nothing is downloaded or installed without that second choice, and nothing goes online in the background.
//
// The app always does the update itself: it never sends the user to a web page. The package is checked against the release's
// SHA256SUMS.txt, the running copy is moved aside (every system lets a running program be renamed), the new one is put in its
// place and started, and this window closes. No helper program, script or console window is involved, and when a step fails
// the old copy is put back and the reason is shown.
//
//   - macOS: the .app bundle is swapped for the one in the release zip. In a folder that only an administrator can change, the
//     system asks for the password. A copy that runs from the disk image (or that macOS runs from a hidden read-only place, as
//     it does with a fresh download) cannot be changed: the new version goes to the Applications folder.
//   - Windows: a copy of the installer is updated by the new installer (a progress window, no questions); a copy from the zip
//     (or Scoop) gets the program of the new zip. If its folder cannot be changed, the installer puts the new version in the
//     user's own programs folder.
//   - Linux: the program file is swapped; a .deb or .rpm copy is updated with the new package, for which the system asks for
//     the password.
//
// mormiView has one process per window: the other windows keep running the old version until they are closed.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"mormiview/internal/update"
)

// updateInfo is what a check found.
type updateInfo struct {
	Current    string // the running version
	Latest     string // the newest release's version
	Newer      bool   // Latest is newer than Current
	CanInstall bool   // there is a package for this copy
	Why        string // why it cannot install it, when CanInstall is false
}

// updateLatest, updateNow and updateExe are variables so tests never go online and can set the running version and program.
var (
	updateLatest = update.Latest
	updateNow    = version
	updateExe    = func() (string, error) {
		p, err := os.Executable()
		if err != nil {
			return "", err
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return p, nil
	}
)

// checkUpdate asks GitHub for the latest release.
func checkUpdate() (updateInfo, update.Release, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rel, err := updateLatest(ctx)
	if err != nil {
		return updateInfo{Current: updateNow()}, rel, err
	}
	info := updateInfo{Current: updateNow(), Latest: rel.Version()}
	info.Newer = update.Newer(info.Latest, info.Current)
	if info.Newer {
		_, why := installPlan(rel)
		info.CanInstall, info.Why = why == "", why
	}
	return info, rel, nil
}

// installTarget is what an install replaces and with which file of the release.
type installTarget struct {
	pkg  update.Asset
	kind update.Kind
	dest string // the .app bundle (macOS) or the program file: replaced, and started afterwards
	note string // what the question adds, when something is out of the ordinary ("" otherwise)
}

// installPlan works out what an install of rel would replace; the second answer says why it cannot ("" when it can).
func installPlan(rel update.Release) (installTarget, string) {
	exe, err := updateExe()
	if err != nil {
		return installTarget{}, "The running program could not be found."
	}
	t := planFor(exe) // (update_unix.go, update_windows.go)
	name := update.PackageName(runtime.GOOS, runtime.GOARCH, rel.Version(), t.kind)
	if name == "" {
		return installTarget{}, "There is no package of it for this computer."
	}
	a, ok := rel.Asset(name)
	if !ok {
		return installTarget{}, "The release has no " + name + " yet. Try again later."
	}
	if _, ok := rel.Asset("SHA256SUMS.txt"); !ok {
		return installTarget{}, "The release has no checksums to check the download against yet. Try again later."
	}
	t.pkg = a
	return t, ""
}

// bundleOf is the .app bundle that holds the program file ("" when none does).
func bundleOf(exe string) string {
	for d := filepath.Dir(exe); d != filepath.Dir(d); d = filepath.Dir(d) {
		if strings.HasSuffix(d, ".app") {
			return d
		}
	}
	return ""
}

// dirWritable tries to make (and remove) a file in dir.
func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".mormiview-write-test-")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

// installUpdate downloads rel's package, checks it and puts the new version in place. It answers what is to be started. progress
// is called now and then with the bytes so far and the size, and with -1 when the download is there and the install begins.
func installUpdate(rel update.Release, progress func(done, total int64)) (string, error) {
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if !update.Newer(rel.Version(), updateNow()) {
		return "", errors.New("this version is already the latest")
	}
	t, why := installPlan(rel)
	if why != "" {
		return "", errors.New(why)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	sums, err := update.Sums(ctx, rel)
	if err != nil {
		return "", err
	}
	sum := sums[t.pkg.Name]
	if sum == "" {
		return "", errors.New("SHA256SUMS.txt has no checksum for " + t.pkg.Name)
	}
	dir, err := os.MkdirTemp("", "mormiview-update-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, t.pkg.Name)
	if err := update.Download(ctx, t.pkg, sum, file, progress); err != nil {
		return "", err
	}
	progress(-1, 0)
	if err := installPackage(t, file, dir); err != nil {
		return "", err
	}
	return t.dest, nil
}

// swapPath puts fresh in the place of dest, which is moved to aside; when that fails, dest is back where it was. All three have to be
// on one volume. A virus scanner may hold a new file for a moment, so each step is tried for a while.
func swapPath(dest, fresh, aside string) error {
	if err := renameSoon(dest, aside); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := renameSoon(fresh, dest); err != nil {
		if back := renameSoon(aside, dest); back != nil && !os.IsNotExist(back) {
			return fmt.Errorf("%w (the old version is now %s)", err, aside)
		}
		return err
	}
	return nil
}

func renameSoon(from, to string) error {
	var err error
	for i := 0; i < 15; i++ {
		if err = os.Rename(from, to); err == nil || os.IsNotExist(err) || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

// checkForUpdates is the menu command. The questions are the system's own message boxes (see updateAsk); the network
// part runs off the menu's thread.
func (a *App) checkForUpdates() {
	a.mu.Lock()
	if a.updating != 0 {
		a.mu.Unlock()
		return
	}
	a.updating = 1
	a.mu.Unlock()
	go func() {
		quit := a.runUpdateCheck()
		a.mu.Lock()
		if quit {
			a.updating = 2
		} else {
			a.updating = 0
		}
		a.mu.Unlock()
		if quit && a.ctx != nil {
			wruntime.Quit(a.ctx)
		}
	}()
}

// runUpdateCheck asks, downloads, installs and starts the new version; true when the app should quit for it.
func (a *App) runUpdateCheck() bool {
	const title = "Check for updates"
	if runtime.GOOS == "js" {
		a.updateAsk(wruntime.InfoDialog, title, "The web version is always the latest one that this site has.", "OK", "", "")
		return false
	}
	var info updateInfo
	var rel update.Release
	for {
		var err error
		a.updateProgress("Checking for updates…")
		info, rel, err = checkUpdate()
		a.updateProgress("")
		if err == nil {
			break
		}
		if !a.tryAgain(title, "Could not check for updates: "+err.Error()) {
			return false
		}
	}
	if !info.Newer {
		a.updateAsk(wruntime.InfoDialog, title, fmt.Sprintf("mormiView %s is the latest version.", info.Current), "OK", "", "")
		return false
	}
	avail := fmt.Sprintf("mormiView %s is available (you have %s).", info.Latest, info.Current)
	if !info.CanInstall {
		a.updateAsk(wruntime.InfoDialog, title, avail+"\n\n"+info.Why, "OK", "", "")
		return false
	}
	t, _ := installPlan(rel)
	if t.note != "" {
		avail += "\n\n" + t.note
	}
	if a.updateAsk(wruntime.QuestionDialog, "Update available",
		avail+"\n\nDownload and install it now? This window closes and opens again with the new version; other mormiView windows keep the old one until they are closed.",
		"Install and restart", "Not now", "") != "Install and restart" {
		return false
	}
	var dest string
	for {
		var err error
		dest, err = installUpdate(rel, func(done, total int64) {
			switch {
			case done < 0:
				a.updateProgress("Installing the update…")
			case total > 0:
				a.updateProgress(fmt.Sprintf("Downloading the update… %d%%", done*100/total))
			default:
				a.updateProgress(fmt.Sprintf("Downloading the update… %.1f MB", float64(done)/1048576))
			}
		})
		a.updateProgress("")
		if err == nil {
			break
		}
		if !a.tryAgain(title, "The update could not be installed: "+err.Error()+"\n\nmormiView "+info.Current+" is still in place.") {
			return false
		}
	}
	// The new version is in place. Unsaved changes are asked about now, not before the download: the picture could be changed meanwhile.
	if !a.discardOK("restart with the new version") {
		a.updateAsk(wruntime.InfoDialog, title, fmt.Sprintf("mormiView %s is installed. This window stays open with the old version; the next one you open is the new one.", info.Latest), "OK", "", "")
		return false
	}
	a.SaveWindow()
	if err := startUpdated(dest); err != nil {
		a.updateAsk(wruntime.WarningDialog, title, fmt.Sprintf("mormiView %s is installed, but it could not be started: %v. Close this window and open mormiView again.", info.Latest, err), "OK", "", "")
		return false
	}
	return true
}

// updateProgress shows how far the check or download is in the window title ("" puts the usual title back).
func (a *App) updateProgress(s string) {
	if a.ctx == nil {
		return
	}
	if s == "" {
		a.titleWindow()
		return
	}
	wruntime.WindowSetTitle(a.ctx, s+" – mormiView")
}

// tryAgain says what went wrong and asks whether to try once more.
func (a *App) tryAgain(title, msg string) bool {
	return a.updateAsk(wruntime.WarningDialog, title, msg, "Try again", "Close", "") == "Try again"
}

// updateAsk shows a message box and answers the label of the button chosen ("" when it was closed). yes is the first
// button; no (the cancel button) and extra can be "". macOS (and the web version) show the buttons as named; the
// message boxes of Windows and Linux have fixed buttons, so there a question with no is Yes/No (Yes is yes; extra is
// left out) and a message without it has OK only. A message that asks no question gets "<yes>?" added.
func (a *App) updateAsk(kind wruntime.DialogType, title, msg, yes, no, extra string) string {
	if v, ok := a.mockAnswer("update", title+" | "+msg); ok { // control mode: the label of a button, or (nothing queued) none
		return v
	}
	if a.ctx == nil {
		return ""
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "js" {
		buttons := []string{yes}
		if extra != "" {
			buttons = append(buttons, extra)
		}
		if no != "" {
			buttons = append(buttons, no)
		}
		res, err := wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{
			Type: kind, Title: title, Message: msg, Buttons: buttons, DefaultButton: yes, CancelButton: no,
		})
		if err != nil {
			return ""
		}
		return res
	}
	if no == "" {
		wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{Type: kind, Title: title, Message: msg})
		return yes
	}
	if !strings.Contains(msg, "?") {
		msg += "\n\n" + yes + "?"
	}
	res, err := wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{Type: wruntime.QuestionDialog, Title: title, Message: msg})
	if err == nil && strings.EqualFold(res, "Yes") {
		return yes
	}
	return no
}

// quittingForUpdate: an update is installed, the new version starts and the app quits for it (the unsaved changes were asked about already).
func (a *App) quittingForUpdate() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.updating == 2
}
