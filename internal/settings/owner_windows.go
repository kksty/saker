//go:build windows

package settings

import "os"

func preserveOwner(string, os.FileInfo) {}
