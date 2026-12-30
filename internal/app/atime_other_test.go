//go:build !linux

package app

import (
	"os"
	"time"
)

// accessTime is not read off Linux: the other checks of the file stand alone.
func accessTime(os.FileInfo) time.Time { return time.Time{} }
