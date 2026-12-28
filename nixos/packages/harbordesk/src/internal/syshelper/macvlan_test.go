package syshelper

import (
	"strings"
	"testing"
)

func TestMacvlanShimName(t *testing.T) {
	if got := MacvlanShimName("eno1"); got != "shim-eno1" {
		t.Fatalf("expected shim-eno1, got %q", got)
	}
	if !IsManagedMacvlanShim("shim-eno1") {
		t.Fatal("expected shim-eno1 to be recognized as managed shim")
	}
	long := MacvlanShimName("enx00e04c680011")
	if len(long) > 15 || !strings.HasPrefix(long, "hdmv-") || !IsManagedMacvlanShim(long) {
		t.Fatalf("unexpected hashed shim name: %q (len=%d)", long, len(long))
	}
	if got := MacvlanShimName("enx00e04c680011"); got != long {
		t.Fatalf("expected deterministic shim name, got %q vs %q", got, long)
	}
	if IsManagedMacvlanShim("eno1") || IsManagedMacvlanShim("docker0") {
		t.Fatal("physical/docker interfaces must not match managed shim")
	}
}

func TestValidateMacvlanParams(t *testing.T) {
	cidr, err := ValidateMacvlanParams("eno1", "10.10.10.0/24", "10.10.10.254", "10.10.10.192/27", []string{"10.10.10.10"})
	if err != nil {
		t.Fatalf("expected valid params, got %v", err)
	}
	if cidr != "10.10.10.192/27" {
		t.Fatalf("expected 10.10.10.192/27, got %q", cidr)
	}

	cases := []struct {
		name    string
		parent  string
		subnet  string
		gateway string
		ipRange string
		hosts   []string
	}{
		{"shim parent", "shim-eno1", "10.10.10.0/24", "10.10.10.254", "10.10.10.192/27", []string{"10.10.10.10"}},
		{"docker bridge parent", "docker0", "10.10.10.0/24", "10.10.10.254", "10.10.10.192/27", []string{"10.10.10.10"}},
		{"missing ip range", "eno1", "10.10.10.0/24", "10.10.10.254", "", []string{"10.10.10.10"}},
		{"full subnet ip range", "eno1", "10.10.10.0/24", "10.10.10.254", "10.10.10.0/24", []string{"10.10.10.10"}},
		{"range covers gateway", "eno1", "10.10.10.0/24", "10.10.10.254", "10.10.10.192/26", []string{"10.10.10.10"}},
		{"range covers host ip", "eno1", "10.10.10.0/24", "10.10.10.254", "10.10.10.0/27", []string{"10.10.10.10"}},
		{"range outside subnet", "eno1", "10.10.10.0/24", "10.10.10.254", "10.10.20.192/27", []string{"10.10.10.10"}},
		{"gateway outside subnet", "eno1", "10.10.10.0/24", "10.10.20.254", "10.10.10.192/27", []string{"10.10.10.10"}},
	}
	for _, tc := range cases {
		if _, err := ValidateMacvlanParams(tc.parent, tc.subnet, tc.gateway, tc.ipRange, tc.hosts); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

func TestSuggestMacvlanIPRange(t *testing.T) {
	got := SuggestMacvlanIPRange("10.10.10.0/24", "10.10.10.10", "10.10.10.254", nil)
	if got == "" {
		t.Fatal("expected suggested range, got empty")
	}
	if _, err := ValidateMacvlanParams("eno1", "10.10.10.0/24", "10.10.10.254", got, []string{"10.10.10.10"}); err != nil {
		t.Fatalf("suggested range %q failed validation: %v", got, err)
	}
	// Suggest a second non-overlapping range.
	got2 := SuggestMacvlanIPRange("10.10.10.0/24", "10.10.10.10", "10.10.10.254", []string{got})
	if got2 == "" || got2 == got {
		t.Fatalf("expected distinct second range, got %q (first %q)", got2, got)
	}
	if err := ValidateMacvlanNoOverlap(
		MacvlanEntry{NetworkName: "lan2", RouteCIDR: got2, HostAccess: true},
		[]MacvlanEntry{{NetworkName: "lan1", RouteCIDR: got, HostAccess: true}},
	); err != nil {
		t.Fatalf("expected no overlap between %q and %q: %v", got, got2, err)
	}
	// High subnet edge case (no uint32 overflow).
	edge := SuggestMacvlanIPRange("255.255.255.0/24", "255.255.255.10", "255.255.255.254", nil)
	if edge == "" {
		t.Fatal("expected edge-case range without overflow")
	}
}

func TestFormatMacvlanRoutesFile(t *testing.T) {
	got := FormatMacvlanRoutesFile([]MacvlanEntry{
		{NetworkName: "lan", ShimName: "shim-eno1", RouteCIDR: "10.10.10.192/27", HostAccess: true},
		{NetworkName: "iso", ShimName: "shim-eno1", RouteCIDR: "10.10.10.128/27", HostAccess: false},
		{NetworkName: "bad", ShimName: "eno1;rm", RouteCIDR: "10.10.10.64/27", HostAccess: true},
		{NetworkName: "bad2", ShimName: "shim-eno1", RouteCIDR: "not-a-cidr", HostAccess: true},
	})
	want := "shim-eno1 10.10.10.192/27\n"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestBackupBundleIncludesMacvlanState(t *testing.T) {
	if !isAllowedBundleKey(MacvlanStateRel) {
		t.Fatalf("expected %s to be allowed in backup bundle", MacvlanStateRel)
	}
}
