//go:build !windows && !js

// Installing an update on macOS and Linux (update.go): the new copy is unpacked next to the one it replaces (the same volume, so the
// swap is a rename) and takes its place; windows that run the old copy are not disturbed. Where only an administrator may do that,
// the system's own password question is asked (macOS: osascript, Linux: pkexec).

package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"mormiview/internal/update"
)

// variables, so that the tests can use folders of their own and try the administrator's script without a password
var (
	applicationsDir = "/Applications"
	asAdmin         = runAsAdmin
	packageOwner    = ownerPackage
)

func planFor(exe string) installTarget {
	if runtime.GOOS == "darwin" {
		app := bundleOf(exe)
		if app == "" || strings.HasPrefix(app, "/Volumes/") && !dirWritable(filepath.Dir(app)) || strings.Contains(app, "/AppTranslocation/") {
			return installTarget{dest: filepath.Join(applicationsDir, "mormiview.app"),
				note: "This copy runs from a place that cannot be changed (a disk image or a fresh download), so the new version is put in the Applications folder. Open mormiView from there from now on."}
		}
		return installTarget{dest: app}
	}
	return installTarget{dest: exe, kind: packageOwner(exe)}
}

// ownerPackage tells whether the program file belongs to an installed .deb or .rpm.
func ownerPackage(exe string) update.Kind {
	if dirWritable(filepath.Dir(exe)) {
		return update.Program
	}
	if exec.Command("dpkg", "-S", exe).Run() == nil {
		return update.Deb
	}
	if exec.Command("rpm", "-qf", exe).Run() == nil {
		return update.RPM
	}
	return update.Program
}

// installPackage puts what is in the downloaded package file (in the folder tmp) in the place of t.dest.
func installPackage(t installTarget, file, tmp string) error {
	switch t.kind {
	case update.Deb: // (apt also gets what a new version may need; without apt, dpkg)
		return asAdmin(`if command -v apt-get >/dev/null; then DEBIAN_FRONTEND=noninteractive apt-get install -y "$1"; else dpkg -i "$1"; fi`, file)
	case update.RPM:
		return asAdmin(`if command -v dnf >/dev/null; then dnf install -y --nogpgcheck "$1"
elif command -v zypper >/dev/null; then zypper --non-interactive --no-gpg-checks install --allow-unsigned-rpm "$1"
else rpm -U "$1"; fi`, file)
	}
	stage, err := os.MkdirTemp(filepath.Dir(t.dest), ".mormiview-update-")
	if err == nil {
		defer os.RemoveAll(stage)
	} else {
		stage = tmp // only an administrator can change the folder
	}
	fresh, uerr := unpackProgram(file, stage)
	if uerr != nil {
		return uerr
	}
	if err == nil {
		if err = swapPath(t.dest, fresh, filepath.Join(stage, "previous")); err == nil {
			return nil
		}
	}
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	return asAdmin(adminSwap, fresh, t.dest)
}

// adminSwap is what the administrator's part of a swap does: $1 the new copy, $2 what it replaces. The old copy is put back when the new
// one cannot be moved in, and the new one belongs to whom the old one did.
const adminSwap = `set -e
new="$2.new-$$" old="$2.old-$$"
trap 'rm -rf "$new"' EXIT
cp -R -p "$1" "$new"
if [ -e "$2" ]; then
  owner=$(stat -c %u:%g "$2" 2>/dev/null || stat -f %u:%g "$2")
  chown -R "$owner" "$new"
  mv "$2" "$old"
  mv "$new" "$2" || { mv "$old" "$2"; exit 1; }
  rm -rf "$old"
else
  mv "$new" "$2"
fi`

// runAsAdmin runs a shell script with its arguments as the administrator, after the system has asked for the password.
func runAsAdmin(script string, args ...string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("osascript", append([]string{
			"-e", "on run argv", "-e", `set c to "/bin/sh -c"`,
			"-e", `repeat with a in argv`, "-e", `set c to c & " " & quoted form of (a as text)`, "-e", "end repeat",
			"-e", `do shell script c with prompt "mormiView wants to install its update." with administrator privileges`,
			"-e", "end run", script, "mormiview-update"}, args...)...)
	} else {
		p, err := exec.LookPath("pkexec")
		if err != nil {
			return errors.New("an administrator has to install it (this system has no pkexec to ask for the password)")
		}
		cmd = exec.Command(p, append([]string{"/bin/sh", "-c", script, "mormiview-update"}, args...)...)
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	var exit *exec.ExitError
	if strings.Contains(msg, "(-128)") || errors.As(err, &exit) && runtime.GOOS == "linux" && (exit.ExitCode() == 126 || exit.ExitCode() == 127) {
		return errors.New("the password was not given")
	}
	if len(msg) > 400 {
		msg = "…" + msg[len(msg)-400:]
	}
	return fmt.Errorf("%v %s", err, msg)
}

// unpackProgram unpacks the new copy (the .app bundle or the program file) into dir and answers its path.
func unpackProgram(file, dir string) (string, error) {
	if runtime.GOOS != "darwin" {
		fresh := filepath.Join(dir, "mormiview")
		return fresh, untarProgram(file, "mormiview", fresh)
	}
	if out, err := exec.Command("ditto", "-x", "-k", file, dir).CombinedOutput(); err != nil {
		return "", fmt.Errorf("could not unpack the update: %v %s", err, out)
	}
	fresh := filepath.Join(dir, "mormiview.app")
	if fi, err := os.Stat(filepath.Join(fresh, "Contents", "Info.plist")); err != nil || fi.IsDir() {
		return "", errors.New("the update has no mormiview.app")
	}
	exec.Command("xattr", "-dr", "com.apple.quarantine", fresh).Run() // (Go's download sets none; to be sure)
	return fresh, nil
}

// startUpdated starts the new version. macOS: open -n, because mormiView runs one process per window, and without -n open would only
// bring one of the other windows (still the old version) to the front.
func startUpdated(dest string) error {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("open", "-n", dest).CombinedOutput(); err != nil {
			return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	cmd := exec.Command(dest)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// removeOldCopies has work on Windows only: here an old copy can be removed while it runs.
func removeOldCopies() {}

// untarProgram copies the file name from the top of a .tar.gz to dst, executable.
func untarProgram(file, name, dst string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("could not unpack the update: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return errors.New("the update has no " + name)
		}
		if err != nil {
			return fmt.Errorf("could not unpack the update: %w", err)
		}
		if h.Typeflag != tar.TypeReg || filepath.Clean(h.Name) != name {
			continue
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, 1<<30)); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
}
