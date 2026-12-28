//go:build !linux

package fsops

import "os"

func PublishExclusive(root *os.Root, src, dst string) error {
	if err := root.Link(src, dst); err != nil {
		return err
	}
	return root.Remove(src)
}
