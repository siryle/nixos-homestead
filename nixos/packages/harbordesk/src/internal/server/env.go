package server

import (
	"os"
	"strings"
)

var secretEnvPrefixes = []string{
	"HARBORDESK_ADMIN_PASS=",
	"HARBORDESK_SESSION_SECRET=",
	"HARBORDESK_SECRET=",
	"FILESHELF_JWT_SECRET=",
	"FILESHELF_ADMIN_PASS=",
	"FILESHELF_SECRET=",
}

// sanitizeSubprocessEnv returns a copy of env with HarborDesk/FileShelf secret
// variables stripped so user scripts and terminal shells cannot read them.
func sanitizeSubprocessEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		drop := false
		for _, prefix := range secretEnvPrefixes {
			if strings.HasPrefix(kv, prefix) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

func currentSanitizedEnv() []string {
	return sanitizeSubprocessEnv(os.Environ())
}
