package workspace

import (
	"fmt"
	"os"
	"path/filepath"
)

// AcquireLock protects the shared key/database and migration before any engine
// starts. A second HarborDesk process must not initialize the same workspace.
func AcquireLock(root string) (*os.File, error) {
	if err := os.MkdirAll(root, 0750); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(root, ".harbordesk.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file); err != nil {
		file.Close()
		return nil, fmt.Errorf("工作台数据目录已被另一个 HarborDesk 进程使用：%w", err)
	}
	return file, nil
}
