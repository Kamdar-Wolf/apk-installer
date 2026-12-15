//go:build !windows

package main

import "os"

func isLink(info os.FileInfo) bool           { return info.Mode()&os.ModeSymlink != 0 }
func publishExclusive(from, to string) error { return os.Link(from, to) }
