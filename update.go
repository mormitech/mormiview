package main

// Check for Updates… (the mormiView menu on macOS, Help on Windows and Linux), the same feature as mormiCommander's.
// Only when the user chooses the command, the app asks GitHub for the latest published release of mormitech/mormiview
// (internal/update) and says what it found. If there is a newer version, the user may have it downloaded and installed;
// nothing is downloaded or installed without that second choice, and nothing goes online in the background.
//
// Installing: the package is checked against the release's SHA256SUMS.txt and staged next to the running copy, then a
// small helper waits for this window's process to quit, puts the new copy in place and starts it.
//
//   - macOS: the .app bundle is swapped for the one in the release zip (the old one is kept until the new one is in
//     place, and put back if that fails). The folder holding the bundle must be writable (as /Applications is for an
//     admin user).
//   - Windows: the release installer runs silently (/SILENT: a progress window, no questions) for a copy that the
//     installer put in place (the per-user folder); a copy run from the zip gets the releases page instead.
//   - Linux: the program file from the tar.gz replaces the running one when its folder is writable (a tar.gz copy);
//     a copy from the .deb or .rpm, owned by the system, gets the releases page instead.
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

// releasesPage is where a release can be downloaded by hand.
const releasesPage = "https://github.com/" + update.Repo + "/releases/latest"

// updateInfo is what a check found.
type updateInfo struct {
	Current    string // the running version
	Latest     string // the newest release's version
	Newer      bool   // Latest is newer than Current
	Page       string // the release's web page
	CanInstall bool   // the app can install it itself (otherwise: the release page)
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
	info := updateInfo{Current: updateNow(), Latest: rel.Version(), Page: rel.Page}
	if info.Page == "" {
		info.Page = releasesPage
	}
	info.Newer = update.Newer(info.Latest, info.Current)
	if info.Newer {
		_, why := installPlan(rel)
		info.CanInstall, info.Why = why == "", why
	}
	return info, rel, nil
}

// installTarget is what an install replaces: the .app bundle (macOS), the program file (Linux) or the installed
// program (Windows), plus the release file it needs.
type installTarget struct {
	pkg  update.Asset
	dest string
}

// installPlan works out what an install of rel would replace; the second answer says why it cannot ("" when it can).
func installPlan(rel update.Release) (installTarget, string) {
	name := update.PackageName(runtime.GOOS, runtime.GOARCH, rel.Version())
	if name == "" {
		return installTarget{}, "There is no package for this computer."
	}
	a, ok := rel.Asset(name)
	if !ok {
		return installTarget{}, "The release has no " + name + "."
	}
	if _, ok := rel.Asset("SHA256SUMS.txt"); !ok {
		return installTarget{}, "The release has no checksums to check the download against."
	}
	exe, err := updateExe()
	if err != nil {
		return installTarget{}, "The running program could not be found."
	}
	switch runtime.GOOS {
	case "darwin":
		app := bundleOf(exe)
		if app == "" {
			return installTarget{}, "mormiView is not running from an .app bundle."
		}
		if !dirWritable(filepath.Dir(app)) {
			return installTarget{}, "The folder " + filepath.Dir(app) + " cannot be written to."
		}
		return installTarget{pkg: a, dest: app}, ""
	case "windows":
		if !installedByInstaller(exe) {
			return installTarget{}, "This copy was not installed by the installer (a copy from the zip)."
		}
		return installTarget{pkg: a, dest: exe}, ""
	case "linux":
		if !dirWritable(filepath.Dir(exe)) {
			return installTarget{}, "The folder " + filepath.Dir(exe) + " cannot be written to (installed from a package?)."
		}
		return installTarget{pkg: a, dest: exe}, ""
	}
	return installTarget{}, "There is no package for this computer."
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

// installedByInstaller: the program is where the Windows installer puts it ({autopf}\mormiview for a per-user install,
// that is %LOCALAPPDATA%\Programs\mormiview).
func installedByInstaller(exe string) bool {
	la := os.Getenv("LOCALAPPDATA")
	if la == "" {
		return false
	}
	want := filepath.Join(la, "Programs", "mormiview")
	return strings.EqualFold(filepath.Clean(filepath.Dir(exe)), filepath.Clean(want))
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

// installUpdate downloads rel's package, checks it and gets it ready: a helper waits for this process to quit, then
// puts the new version in place and starts it. progress is called now and then with the bytes so far and the size.
func installUpdate(rel update.Release, progress func(done, total int64)) error {
	if !update.Newer(rel.Version(), updateNow()) {
		return errors.New("this version is already the latest")
	}
	t, why := installPlan(rel)
	if why != "" {
		return errors.New(why)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	sums, err := update.Sums(ctx, rel)
	if err != nil {
		return err
	}
	sum := sums[t.pkg.Name]
	if sum == "" {
		return errors.New("SHA256SUMS.txt has no checksum for " + t.pkg.Name)
	}
	dir, err := os.MkdirTemp("", "mormiview-update-")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, t.pkg.Name)
	if err := update.Download(ctx, t.pkg, sum, file, progress); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err := installStaged(t, file, dir); err != nil {
		os.RemoveAll(dir)
		return err
	}
	return nil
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

// runUpdateCheck asks, downloads and stages; true when an update is ready and the app should quit.
func (a *App) runUpdateCheck() bool {
	const title = "Check for Updates"
	a.updateProgress("Checking for updates…")
	info, rel, err := checkUpdate()
	a.updateProgress("")
	if err != nil {
		a.offerPage(title, "Could not check for updates: "+err.Error(), releasesPage)
		return false
	}
	if !info.Newer {
		a.updateAsk(wruntime.InfoDialog, title, fmt.Sprintf("mormiView %s is the latest version.", info.Current), "OK", "", "")
		return false
	}
	avail := fmt.Sprintf("mormiView %s is available (you have %s).", info.Latest, info.Current)
	if !info.CanInstall {
		a.offerPage(title, avail+"\n\n"+info.Why+" Download it from the releases page.", info.Page)
		return false
	}
	switch a.updateAsk(wruntime.QuestionDialog, "Update Available",
		avail+"\n\nDownload and install it now? This window closes and opens again with the new version; other mormiView windows keep the old one until they are closed.",
		"Install and Restart", "Not Now", "Release Notes") {
	case "Release Notes":
		a.openURL(info.Page)
		return false
	case "Install and Restart":
	default:
		return false
	}
	if !a.discardOK("install the update") {
		return false
	}
	err = installUpdate(rel, func(done, total int64) {
		if total > 0 {
			a.updateProgress(fmt.Sprintf("Downloading the update… %d%%", done*100/total))
		} else {
			a.updateProgress(fmt.Sprintf("Downloading the update… %.1f MB", float64(done)/1048576))
		}
	})
	if err != nil {
		a.updateProgress("")
		a.offerPage(title, "The update could not be installed: "+err.Error(), info.Page)
		return false
	}
	a.updateProgress("Restarting with the new version…")
	a.SaveWindow()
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

// offerPage says what went wrong (or why the app cannot install) and offers the releases page.
func (a *App) offerPage(title, msg, page string) {
	if a.updateAsk(wruntime.WarningDialog, title, msg, "Open Releases Page", "Close", "") == "Open Releases Page" {
		a.openURL(page)
	}
}

func (a *App) openURL(u string) {
	if a.ctx != nil {
		wruntime.BrowserOpenURL(a.ctx, u)
	}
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

// quittingForUpdate: an update is staged and the app quits for it (the unsaved changes were asked about already).
func (a *App) quittingForUpdate() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.updating == 2
}
