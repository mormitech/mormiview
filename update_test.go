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
	name := update.PackageName(runtime.GOOS, runtime.GOARCH, "9.9.9")
	rel := update.Release{Tag: "v9.9.9", Page: "https://github.com/x", Assets: []update.Asset{{Name: name, URL: "u"}, {Name: "SHA256SUMS.txt"}}}

	fakeUpdate(t, "0.58.0", rel, nil)
	info, _, err := checkUpdate()
	if err != nil || !info.Newer || info.Latest != "9.9.9" || info.Current != "0.58.0" || info.Page != rel.Page {
		t.Fatalf("%+v %v", info, err)
	}
	if info.CanInstall == (info.Why != "") {
		t.Errorf("CanInstall %v but Why %q", info.CanInstall, info.Why)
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
	if err := installUpdate(rel, nil); err == nil || !strings.Contains(err.Error(), "already the latest") {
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
	rel.Assets = []update.Asset{{Name: update.PackageName("darwin", "arm64", "9.9.9")}}
	if _, why := installPlan(rel); !strings.Contains(why, "checksums") {
		t.Errorf("a release without SHA256SUMS.txt (the releases before 0.59.0): %q", why)
	}
	rel.Assets = append(rel.Assets, update.Asset{Name: "SHA256SUMS.txt"})
	tg, why := installPlan(rel)
	if why != "" || tg.dest != filepath.Join(dir, "mormiview.app") {
		t.Errorf("%+v %q", tg, why)
	}
	updateExe = func() (string, error) { return "/opt/homebrew/bin/mormiview", nil }
	if _, why := installPlan(rel); !strings.Contains(why, ".app") {
		t.Errorf("a program outside a bundle: %q", why)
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

// The Windows installer's folder for a per-user install ({autopf}\mormiview, packaging/windows/installer.iss).
func TestInstalledByInstaller(t *testing.T) {
	la := t.TempDir()
	t.Setenv("LOCALAPPDATA", la)
	if !installedByInstaller(filepath.Join(la, "Programs", "mormiview", "mormiview.exe")) {
		t.Error("the installer's folder is not recognised")
	}
	if installedByInstaller(filepath.Join(la, "Downloads", "mormiview.exe")) {
		t.Error("a copy from the zip counts as installed")
	}
	b, err := os.ReadFile(filepath.Join("packaging", "windows", "installer.iss"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, `DefaultDirName={autopf}\mormiview`) || !strings.Contains(s, "PrivilegesRequired=lowest") {
		t.Error("the installer no longer puts mormiView in %LOCALAPPDATA%\\Programs\\mormiview: change installedByInstaller")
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
	for _, want := range []string{"SHA256SUMS.txt", "-macos-arm64.zip", "-linux-x64.tar.gz"} {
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
