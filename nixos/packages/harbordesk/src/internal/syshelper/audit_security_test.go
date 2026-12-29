package syshelper

import (
	"testing"
)

func TestValidateSMBConfHardening(t *testing.T) {
	badConfigs := []struct {
		name string
		conf string
	}{
		{"wide links", "[share]\npath = /srv/storage/data\nwide links = yes\n"},
		{"allow insecure wide links", "[share]\npath = /srv/storage/data\nallow insecure wide links = yes\n"},
		{"follow symlinks", "[share]\npath = /srv/storage/data\nfollow symlinks = yes\n"},
		{"unix extensions", "[global]\nunix extensions = yes\n"},
		{"recycle repo traversal", "[share]\npath = /srv/storage/data\nvfs objects = recycle\nrecycle:repository = ../escape\n"},
		{"recycle repo absolute", "[share]\npath = /srv/storage/data\nvfs objects = recycle\nrecycle:repository = /tmp/bin\n"},
		{"unknown recycle key", "[share]\npath = /srv/storage/data\nvfs objects = recycle\nrecycle:evil = yes\n"},
		{"continued wide links", "[share]\npath = /srv/storage/data\nwide \\\nlinks = yes\n"},
	}
	for _, tc := range badConfigs {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateSMBConfRaw(tc.conf); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	good := "[global]\nworkgroup = WORKGROUP\ninterfaces = lo eth0\n[data]\npath = /srv/storage/data\nvfs objects = recycle\nrecycle:repository = .smb_recycle\n"
	if err := ValidateSMBConfRaw(good); err != nil {
		t.Fatalf("expected valid config to pass, got %v", err)
	}

	// ParseSMBConf should join backslash continuations consistently with ValidateSMBConfRaw.
	cont := "[data]\npath = /srv/storage/\\\ndata\n"
	parsed := ParseSMBConf(cont)
	if len(parsed.Shares) != 1 || parsed.Shares[0].Path != "/srv/storage/ data" {
		t.Fatalf("unexpected continuation parse: %+v", parsed.Shares)
	}
}

func TestValidateMacvlanState(t *testing.T) {
	valid := &MacvlanState{
		Version: 1,
		Entries: []MacvlanEntry{
			{
				NetworkName: "lan-mv",
				Parent:      "eno1",
				ShimName:    "hdmv-eno1",
				Mode:        MacvlanModeDynamic,
				Subnet:      "10.10.10.0/24",
				Gateway:     "10.10.10.1",
				HostIP:      "10.10.10.10",
			},
		},
	}
	if err := ValidateMacvlanState(valid); err != nil {
		t.Fatalf("expected valid macvlan state: %v", err)
	}
	bad := &MacvlanState{
		Version: 1,
		Entries: []MacvlanEntry{
			{NetworkName: "bad", Parent: "eno1;rm", Subnet: "not-a-cidr"},
		},
	}
	if err := ValidateMacvlanState(bad); err == nil {
		t.Fatal("expected invalid macvlan state to fail")
	}
}
