//go:build !windows && !js

package main

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"mormiview/internal/update"
)

// newPackage makes a package file with a new version in it, and an old version in dir/apps; it answers both paths.
func newPackage(t *testing.T, dir string) (file, dest string) {
	t.Helper()
	apps := filepath.Join(dir, "apps")
	if runtime.GOOS == "darwin" {
		dest = filepath.Join(apps, "mormiview.app")
		for v, root := range map[string]string{"old": dest, "new": filepath.Join(dir, "src", "mormiview.app")} {
			os.MkdirAll(filepath.Join(root, "Contents"), 0o755)
			os.WriteFile(filepath.Join(root, "Contents", "Info.plist"), []byte(v), 0o644)
		}
		file = filepath.Join(dir, "p.zip")
		if out, err := exec.Command("ditto", "-c", "-k", "--keepParent", filepath.Join(dir, "src", "mormiview.app"), file).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return file, dest
	}
	os.MkdirAll(apps, 0o755)
	dest = filepath.Join(apps, "mormiview")
	os.WriteFile(dest, []byte("old"), 0o755)
	file = filepath.Join(dir, "p.tar.gz")
	f, _ := os.Create(file)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "./mormiview", Mode: 0o755, Size: 3, Typeflag: tar.TypeReg})
	tw.Write([]byte("new"))
	tw.Close()
	gz.Close()
	f.Close()
	return file, dest
}

func versionAt(dest string) string {
	if runtime.GOOS == "darwin" {
		dest = filepath.Join(dest, "Contents", "Info.plist")
	}
	b, _ := os.ReadFile(dest)
	return string(b)
}

func TestInstallPackage(t *testing.T) {
	old := asAdmin
	defer func() { asAdmin = old }()
	admin := 0
	asAdmin = func(script string, args ...string) error { // the same script, without the password question
		admin++
		for _, p := range args {
			os.Chmod(filepath.Dir(p), 0o755) // (what an administrator may do anyway)
		}
		out, err := exec.Command("/bin/sh", append([]string{"-c", script, "x"}, args...)...).CombinedOutput()
		if err != nil {
			t.Logf("%s", out)
		}
		return err
	}
	for _, locked := range []bool{false, true} {
		dir := t.TempDir()
		file, dest := newPackage(t, dir)
		tmp := filepath.Join(dir, "tmp")
		os.MkdirAll(tmp, 0o755)
		if locked {
			if os.Getuid() == 0 {
				t.Skip("root can write everywhere")
			}
			os.Chmod(filepath.Dir(dest), 0o555)
		}
		admin = 0
		err := installPackage(installTarget{dest: dest, kind: update.Program}, file, tmp)
		os.Chmod(filepath.Dir(dest), 0o755)
		if err != nil || versionAt(dest) != "new" || (admin == 1) != locked {
			t.Errorf("locked %v: %v, version %q, %d administrator questions", locked, err, versionAt(dest), admin)
		}
		if left, _ := os.ReadDir(filepath.Dir(dest)); len(left) != 1 {
			t.Errorf("locked %v: files left behind: %v", locked, left)
		}
	}
}

// A damaged package leaves the old version where it is.
func TestInstallPackageDamaged(t *testing.T) {
	dir := t.TempDir()
	file, dest := newPackage(t, dir)
	os.WriteFile(file, []byte("not a package"), 0o644)
	if err := installPackage(installTarget{dest: dest}, file, dir); err == nil || versionAt(dest) != "old" {
		t.Errorf("%v, version %q", err, versionAt(dest))
	}
	if left, _ := os.ReadDir(filepath.Dir(dest)); len(left) != 1 {
		t.Errorf("files left behind: %v", left)
	}
}
