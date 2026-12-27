package syshelper

import (
	"fmt"
	"strconv"
	"strings"
)

// parseAllowedUIDs parses HARBORDESK_ALLOWED_UIDS (comma-separated uint32 UIDs).
// When unset or empty, it defaults to allowing root (0) and the current process UID.
func parseAllowedUIDs(raw string, selfUID int) (map[uint32]bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		allowed := map[uint32]bool{0: true}
		if selfUID >= 0 {
			allowed[uint32(selfUID)] = true
		}
		return allowed, nil
	}
	allowed := map[uint32]bool{}
	for _, part := range strings.Split(trimmed, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		uid, err := strconv.ParseUint(tok, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("HARBORDESK_ALLOWED_UIDS 包含无效 UID %q: %w", tok, err)
		}
		allowed[uint32(uid)] = true
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("HARBORDESK_ALLOWED_UIDS 不能为空列表")
	}
	return allowed, nil
}

func isPeerUIDAllowed(uid uint32, allowed map[uint32]bool) bool {
	if len(allowed) == 0 {
		return false
	}
	return allowed[uid]
}
