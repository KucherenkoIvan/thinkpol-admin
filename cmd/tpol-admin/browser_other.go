//go:build !darwin && !windows

package main

func openBrowser(string) error { return nil }
