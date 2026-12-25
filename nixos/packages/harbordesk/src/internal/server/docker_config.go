package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"harbordesk/internal/workspace"
)

func (s *Server) importDockerConfig(root string) error {
	target := filepath.Join(root, "docker")
	if _, err := os.Stat(filepath.Join(target, "config.json")); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	source := strings.TrimSpace(os.Getenv("DOCKER_CONFIG"))
	if source == "" {
		if home, err := os.UserHomeDir(); err == nil {
			source = filepath.Join(home, ".docker")
		}
	}
	if source == "" || filepath.Clean(source) == target {
		return nil
	}
	if _, err := os.Stat(filepath.Join(source, "config.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// CLI plugins are host dependencies. Import credentials and contexts once,
	// then every workbench operation uses its application-owned Docker config.
	for _, name := range []string{"config.json", "contexts", "tls"} {
		if err := workspace.CopyExisting(filepath.Join(source, name), filepath.Join(target, name)); err != nil {
			return err
		}
	}
	return nil
}
