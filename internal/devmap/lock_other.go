//go:build !unix

package devmap

import "os"

func tryLock(*os.File) error { return nil }
