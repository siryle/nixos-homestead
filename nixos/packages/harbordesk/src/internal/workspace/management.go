package workspace

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type ManagementSettings struct {
	HTTPPort    int `json:"httpPort"`
	RunningPort int `json:"runningPort,omitempty"`
}

func ValidateHTTPPort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("HTTP 管理端口必须在 1–65535 之间")
	}
	return nil
}

func DecodeManagement(data []byte) (ManagementSettings, error) {
	var settings ManagementSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		return settings, fmt.Errorf("管理端口配置无效：%w", err)
	}
	return settings, ValidateHTTPPort(settings.HTTPPort)
}

// ReadManagementPort is read-only so health checks can use the same persisted
// port as the running workbench without taking its data-directory lock.
func ReadManagementPort(root string, fallback int) (int, error) {
	if err := ValidateHTTPPort(fallback); err != nil {
		return 0, err
	}
	filename, err := filepath.Abs(filepath.Join(root, "harbordesk.db"))
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(filename); errors.Is(err, os.ErrNotExist) {
		return fallback, nil
	} else if err != nil {
		return 0, err
	}
	path := filepath.ToSlash(filename)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var exists int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='workspace_documents'`).Scan(&exists); err != nil {
		return 0, err
	}
	if exists == 0 {
		return fallback, nil
	}
	var data []byte
	if err := db.QueryRow(`SELECT content FROM workspace_documents WHERE name='management'`).Scan(&data); errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	} else if err != nil {
		return 0, err
	}
	settings, err := DecodeManagement(data)
	if err != nil {
		return 0, err
	}
	if settings.RunningPort != 0 {
		return settings.RunningPort, ValidateHTTPPort(settings.RunningPort)
	}
	return settings.HTTPPort, nil
}
