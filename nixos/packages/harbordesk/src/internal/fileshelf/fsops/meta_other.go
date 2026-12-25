//go:build !linux

package fsops

import "os"

func collectFileMeta(_ string, _ os.FileInfo) FileMeta {
	return FileMeta{}
}
