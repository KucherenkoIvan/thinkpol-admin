package main

import "golang.org/x/sys/windows"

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
