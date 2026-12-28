package main

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a helper program (PowerShell, Claude Code) from opening a console window (CREATE_NO_WINDOW). Every program that is started on
// Windows has to go through it, except mormiView itself and its installer, which have no console (TestNoConsoleWindows). The windows such a
// program opens itself, like the scan dialog, show as usual.
func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} }
