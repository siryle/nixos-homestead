//go:build !linux

package syshelper

import (
	"context"
	"fmt"
)

type Config struct {
	SocketPath   string
	SocketGroup  string
	StateDir     string
	DataDir      string
	FlakeRoot    string
	FlakeAttr    string
	SystemAction string
	ExtraProtect []string
}

type Service struct{}

func NewService(cfg Config) (*Service, error) {
	return nil, fmt.Errorf("harbordesk-syshelper 仅支持 Linux")
}

func (s *Service) Serve(ctx context.Context) error {
	return fmt.Errorf("harbordesk-syshelper 仅支持 Linux")
}

func (s *Service) MountAll(ctx context.Context) error {
	return fmt.Errorf("harbordesk-syshelper 仅支持 Linux")
}

func (s *Service) SyncAllMacvlan(ctx context.Context) error {
	return fmt.Errorf("harbordesk-syshelper 仅支持 Linux")
}

func (s *Service) ExportBackup() (*BackupBundle, []byte, error) {
	return nil, nil, fmt.Errorf("harbordesk-syshelper 仅支持 Linux")
}

func (s *Service) RestoreBackup(data []byte) error {
	return fmt.Errorf("harbordesk-syshelper 仅支持 Linux")
}
