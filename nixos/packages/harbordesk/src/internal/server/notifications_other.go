//go:build windows

package server

func diskFreeStats(_ string) (total, free uint64, ok bool) {
	return 0, 0, false
}
