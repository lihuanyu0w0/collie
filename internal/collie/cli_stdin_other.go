//go:build !linux && !darwin

package collie

import "os"

func filePendingReadBytes(*os.File) (int, bool) {
	return 0, false
}
