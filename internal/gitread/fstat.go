package gitread

import "os"

// degradedStat is the stamp made of what every platform's FileInfo says: mode, size and mtime.
func degradedStat(fi os.FileInfo) stamp {
	return stamp{Mode: uint64(fi.Mode()), Size: fi.Size(), MtimeNs: fi.ModTime().UnixNano()}
}
