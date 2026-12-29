package main

import (
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// openBrowser has the link in the arguments of the browser at most, which Windows shows to
// this user and the administrators only.
func openBrowser(link string) error {
	open, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, open, target, nil, nil, windows.SW_SHOWNORMAL)
}

// showFile gives Explorer its command line as it reads one: the quotes are for the path alone.
func showFile(path string) error {
	explorer := exec.Command("explorer.exe")
	explorer.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return explorer.Start() // it ends with 1 when all is well
}

func thinkpolProgram() (string, error) {
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", err
	}
	return exec.LookPath(filepath.Join(programs, "thinkpol", "thinkpol.exe"))
}
