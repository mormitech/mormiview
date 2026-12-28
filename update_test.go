package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mormiview/internal/update"
)

func fakeUpdate(t *testing.T, now string, rel update.Release, err error) {
	t.Helper()
	oldL, oldN := updateLatest, updateNow
	updateLatest = func(context.Context) (update.Release, error) { return rel, err }
	updateNow = func() string { return now }
	t.Cleanup(func() { updateLatest, updateNow = oldL, oldN })
}

func TestCheckUpdate(t *testing.T) {
	rel := update.Release{Tag: "v9.9.9", Page: "https://github.com/x", Assets: []update.Asset{{Name: "SHA256SUMS.txt"}}}
	for _, k := range []update.Kind{update.Program, update.Setup, update.Deb, update.RPM} {
		rel.Assets = append(rel.Assets, update.Asset{Name: update.PackageName(runtime.GOOS, runtime.GOARCH, "9.9.9", k)})
	}

	fakeUpdate(t, "0.58.0", rel, nil)
	info, _, err := checkUpdate()
	if err != nil || !info.Newer || info.Latest != "9.9.9" || info.Current != "0.58.0" {
		t.Fatalf("%+v %v", info, err)
	}
	if !info.CanInstall || info.Why != "" { // whatever kind of copy runs
		t.Errorf("CanInstall %v, Why %q", info.CanInstall, info.Why)
	}

	fakeUpdate(t, "9.9.9", rel, nil)
	if info, _, _ := checkUpdate(); info.Newer || info.CanInstall {
		t.Errorf("the same version counts as newer: %+v", info)
	}

	fakeUpdate(t, "0.58.0", update.Release{}, errors.New("offline"))
	if _, _, err := checkUpdate(); err == nil {
		t.Error("no error when GitHub cannot be reached")
	}

	fakeUpdate(t, "9.9.9", rel, nil)
	if _, err := installUpdate(rel, nil); err == nil || !strings.Contains(err.Error(), "already the latest") {
		t.Errorf("installing the running version: %v", err)
	}
}

func TestUpdateInstallPlan(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("macOS bundle layout, Apple silicon package")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "mormiview.app", "Contents", "MacOS", "mormiview")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	old := updateExe
	updateExe = func() (string, error) { return exe, nil }
	defer func() { updateExe = old }()

	rel := update.Release{Tag: "v9.9.9"}
	if _, why := installPlan(rel); !strings.Contains(why, "has no") {
		t.Errorf("a release without the package: %q", why)
	}
	rel.Assets = []update.Asset{{Name: update.PackageName("darwin", "arm64", "9.9.9", update.Program)}}
	if _, why := installPlan(rel); !strings.Contains(why, "checksums") {
		t.Errorf("a release without SHA256SUMS.txt (the releases before 0.59.0): %q", why)
	}
	rel.Assets = append(rel.Assets, update.Asset{Name: "SHA256SUMS.txt"})
	tg, why := installPlan(rel)
	if why != "" || tg.dest != filepath.Join(dir, "mormiview.app") {
		t.Errorf("%+v %q", tg, why)
	}
	// a program outside a bundle, on the disk image, or run by macOS from its hidden read-only place: to the Applications folder
	for _, p := range []string{"/opt/homebrew/bin/mormiview", "/Volumes/no such image/mormiview.app/Contents/MacOS/mormiview",
		"/private/var/folders/x/T/AppTranslocation/1/d/mormiview.app/Contents/MacOS/mormiview"} {
		updateExe = func() (string, error) { return p, nil }
		if tg, why := installPlan(rel); why != "" || tg.dest != "/Applications/mormiview.app" || tg.note == "" {
			t.Errorf("%s: %+v %q", p, tg, why)
		}
	}
}

func TestBundleOf(t *testing.T) {
	p := filepath.FromSlash
	if got := bundleOf(p("/Applications/mormiview.app/Contents/MacOS/mormiview")); got != p("/Applications/mormiview.app") {
		t.Error(got)
	}
	if got := bundleOf(p("/usr/bin/mormiview")); got != "" {
		t.Error(got)
	}
}

// update_windows.go looks for the installer's folder of a per-user install, and tells the installer to leave the windows open.
func TestInstallerFitsTheUpdate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("packaging", "windows", "installer.iss"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`DefaultDirName={autopf}\mormiview`, "PrivilegesRequired=lowest", "{param:KEEPWINDOWS|0}", `{app}\mormiview-old-*`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("installer.iss has no %s (see update_windows.go)", want)
		}
	}
}

// The app updates itself: no question of the update may offer or open a web page, and no update may start a command prompt or a script file.
func TestUpdateStaysInTheApp(t *testing.T) {
	files, _ := filepath.Glob("update*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, bad := range []string{"BrowserOpenURL", "releases page", "rel.Page", "mormitech.com", `"cmd.exe"`, `"cmd"`, ".cmd\"", ".bat\"", "tasklist", "powershell"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s has %s", f, bad)
			}
		}
	}
}

// Every program that can be started on Windows goes through hideWindow, or a console window shows.
func TestNoConsoleWindows(t *testing.T) {
	for f, n := range map[string]int{"scan.go": 1, "print.go": 1, "chat.go": 3, "clip.go": 2, "selection.go": 1} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(b), "hideWindow("); got < n {
			t.Errorf("%s calls hideWindow %d times, want %d", f, got, n)
		}
	}
}

// What the user is asked, with the answers of control mode: a failed check offers another try, and Close ends it.
func TestUpdateQuestions(t *testing.T) {
	calls := 0
	fakeUpdate(t, "0.58.0", update.Release{}, nil)
	updateLatest = func(context.Context) (update.Release, error) { calls++; return update.Release{}, errors.New("offline") }
	a := NewApp()
	a.ctl = a.newControl(true)
	a.ctl.answers["update"] = []string{"Try again", "Close"}
	if a.runUpdateCheck() || calls != 2 {
		t.Errorf("%d checks, want 2", calls)
	}
	for _, q := range a.ctl.asked {
		if !strings.Contains(q, "offline") || strings.Contains(q, "page") {
			t.Errorf("asked %q", q)
		}
	}
}

func TestSwapPath(t *testing.T) {
	dir := t.TempDir()
	p := func(n string) string { return filepath.Join(dir, n) }
	read := func(n string) string { b, _ := os.ReadFile(p(n)); return string(b) }
	os.WriteFile(p("app"), []byte("old"), 0o644)
	os.WriteFile(p("fresh"), []byte("new"), 0o644)
	if err := swapPath(p("app"), p("fresh"), p("aside")); err != nil || read("app") != "new" || read("aside") != "old" {
		t.Errorf("%v: app %q, aside %q", err, read("app"), read("aside"))
	}
	if err := swapPath(p("app"), p("nothing"), p("aside2")); err == nil || read("app") != "new" {
		t.Errorf("a failed swap: %v, app %q (want the old one back)", err, read("app"))
	}
	os.WriteFile(p("fresh"), []byte("first"), 0o644)
	if err := swapPath(p("app2"), p("fresh"), p("aside3")); err != nil || read("app2") != "first" { // (nothing was there yet)
		t.Errorf("%v: app2 %q", err, read("app2"))
	}
}

// The release job must publish SHA256SUMS.txt (the install checks the download against it), and the packages must keep
// the names update.PackageName looks for.
func TestReleaseHasUpdateFiles(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(".github", "workflows", "build.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"SHA256SUMS.txt", "-macos-arm64.zip", "-linux-x64.tar.gz", "-linux-amd64.deb", "-linux-x86_64.rpm", "-windows-x64.zip"} {
		if !strings.Contains(s, want) {
			t.Errorf("build.yml has no %s", want)
		}
	}
	iss, _ := os.ReadFile(filepath.Join("packaging", "windows", "installer.iss"))
	if !strings.Contains(string(iss), "OutputBaseFilename=mormiview-setup-__VERSION__-windows-x64") {
		t.Error("the installer's file name is not the one update.PackageName looks for")
	}
}

func TestRemindDue(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		p    updatePrefs
		want bool
	}{
		{updatePrefs{}, false},
		{updatePrefs{Remind: true}, true},
		{updatePrefs{Remind: true, Asked: now.Add(-6 * 24 * time.Hour).Unix()}, false},
		{updatePrefs{Remind: true, Asked: now.Add(-7 * 24 * time.Hour).Unix()}, true},
		{updatePrefs{Remind: false, Asked: 1}, false},
	} {
		if got := remindDue(c.p, now); got != c.want {
			t.Errorf("remindDue(%+v) = %v, want %v", c.p, got, c.want)
		}
	}
}
