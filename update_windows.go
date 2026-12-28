// Installing an update on Windows (update.go). Windows does not let a running program be overwritten, but it lets it be renamed: the
// running mormiview.exe is moved aside, the new one takes its name, and the old file is removed once no window runs it any more.
// Until 0.61.0 a batch file did this after the app had quit; it could leave a console window open that never went away, and nobody
// was told when it failed. Nothing here starts cmd.exe or any other console program.

package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"mormiview/internal/update"
)

// oldCopy is the start of the names of programs that were moved aside (packaging/windows/installer.iss removes them too).
const oldCopy = "mormiview-old-"

// userInstall is where the installer puts the program ({autopf}\mormiview for a per-user install).
func userInstall() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "mormiview", "mormiview.exe")
}

// installedByInstaller: the program is a copy of the installer, which leaves its uninstaller next to it.
func installedByInstaller(exe string) bool {
	un, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "unins*.exe"))
	return len(un) > 0 || strings.EqualFold(filepath.Clean(exe), filepath.Clean(userInstall()))
}

func planFor(exe string) installTarget {
	switch {
	case installedByInstaller(exe):
		return installTarget{kind: update.Setup, dest: exe}
	case dirWritable(filepath.Dir(exe)):
		return installTarget{kind: update.Program, dest: exe}
	}
	return installTarget{kind: update.Setup, dest: userInstall(),
		note: "This copy is in a folder that cannot be changed, so the new version is installed in your own programs folder and the Start menu."}
}

// installPackage puts the program of the downloaded package file in the place of t.dest.
func installPackage(t installTarget, file, tmp string) error {
	aside := filepath.Join(filepath.Dir(t.dest), fmt.Sprintf("%s%d.exe", oldCopy, time.Now().UnixNano()))
	if t.kind == update.Program {
		fresh := aside + ".new"
		defer os.Remove(fresh)
		if err := unzipProgram(file, "mormiview.exe", fresh); err != nil {
			return err
		}
		return swapPath(t.dest, fresh, aside)
	}
	// the installer: with the running program out of its way it has nothing to close, so the other windows stay open (/KEEPWINDOWS)
	moved := false
	if _, err := os.Stat(t.dest); err == nil {
		if err := renameSoon(t.dest, aside); err != nil {
			return err
		}
		moved = true
	}
	err := exec.Command(file, "/SILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/KEEPWINDOWS=1").Run()
	if err == nil {
		if _, serr := os.Stat(t.dest); serr != nil {
			err = errors.New("the installer did not put it in " + filepath.Dir(t.dest))
		}
	} else {
		err = fmt.Errorf("the installer stopped: %w", err)
	}
	if err != nil && moved {
		os.Remove(t.dest)
		if back := renameSoon(aside, t.dest); back != nil {
			return fmt.Errorf("%w (the old version is now %s)", err, aside)
		}
	}
	return err
}

// unzipProgram copies the file name from the top of a zip to dst.
func unzipProgram(file, name, dst string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return fmt.Errorf("could not unpack the update: %w", err)
	}
	defer z.Close()
	for _, f := range z.File {
		if !strings.EqualFold(f.Name, name) {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return fmt.Errorf("could not unpack the update: %w", err)
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(in, 1<<30)); err != nil {
			out.Close()
			return fmt.Errorf("could not unpack the update: %w", err)
		}
		return out.Close()
	}
	return errors.New("the update has no " + name)
}

// startUpdated starts the new version.
func startUpdated(dest string) error {
	cmd := exec.Command(dest)
	cmd.Dir = filepath.Dir(dest)
	if err := cmd.Start(); err != nil {
		return err
	}
	windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(uintptr(cmd.Process.Pid)) // (its window comes to the front)
	return cmd.Process.Release()
}

// removeOldCopies removes the programs that updates moved aside. One that a window still runs cannot be removed: it is tried again for a
// while (the window that did the update is closing just now), and at every later start.
func removeOldCopies() {
	exe, err := updateExe()
	if err != nil {
		return
	}
	for i := 0; i < 20; i++ {
		old, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), oldCopy+"*"))
		left := false
		for _, f := range old {
			// (the files of an update that runs right now in another window are young; the .new one is let be until it is not)
			if fi, err := os.Stat(f); strings.HasSuffix(f, ".new") && err == nil && time.Since(fi.ModTime()) < time.Hour {
				continue
			}
			left = os.Remove(f) != nil || left
		}
		if !left {
			return
		}
		time.Sleep(3 * time.Second)
	}
}
