package syshelper

import "testing"

func TestParseAndCheckAllowedUIDs(t *testing.T) {
	def, err := parseAllowedUIDs("", 1000)
	if err != nil {
		t.Fatalf("default parse failed: %v", err)
	}
	if !isPeerUIDAllowed(0, def) || !isPeerUIDAllowed(1000, def) || isPeerUIDAllowed(1001, def) {
		t.Fatalf("unexpected default allowlist: %v", def)
	}

	custom, err := parseAllowedUIDs("0, 998, 1000", 500)
	if err != nil {
		t.Fatalf("custom parse failed: %v", err)
	}
	if !isPeerUIDAllowed(0, custom) || !isPeerUIDAllowed(998, custom) || !isPeerUIDAllowed(1000, custom) {
		t.Fatalf("expected listed UIDs allowed: %v", custom)
	}
	if isPeerUIDAllowed(500, custom) {
		t.Fatalf("unlisted selfUID must be denied when HARBORDESK_ALLOWED_UIDS is set")
	}

	for _, bad := range []string{"abc", "100,-1", " , "} {
		if _, err := parseAllowedUIDs(bad, 1000); err == nil {
			t.Errorf("expected invalid allowlist %q rejected", bad)
		}
	}
}
