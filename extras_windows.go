package main

import (
	"os"
	"syscall"
)

func isLink(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&os.ModeSymlink != 0 || (ok && data.FileAttributes&0x400 != 0)
}

func publishExclusive(from, to string) error {
	err := syscall.MoveFile(utf16(from), utf16(to))
	if err == syscall.Errno(80) || err == syscall.Errno(183) {
		return os.ErrExist
	}
	return err
}
