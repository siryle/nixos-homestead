package auth

import (
	"strings"
	"testing"
	"time"
)

func TestTOTPRoundTripAndSkew(t *testing.T) {
	sec, err := GenerateTOTPSecret()
	if err != nil || len(sec) < 16 {
		t.Fatalf("unexpected secret: %q %v", sec, err)
	}
	uri := BuildOTPAuthURI("HarborDesk", "admin", sec)
	if !strings.HasPrefix(uri, "otpauth://totp/HarborDesk") || !strings.Contains(uri, "secret="+sec) {
		t.Fatalf("unexpected URI: %s", uri)
	}
	now := time.Unix(1700000015, 0)
	code, err := GenerateTOTPCode(sec, now)
	if err != nil || len(code) != 6 {
		t.Fatalf("unexpected code: %q %v", code, err)
	}
	if !VerifyTOTP(sec, code, now) {
		t.Fatal("expected exact TOTP code to verify")
	}
	if !VerifyTOTP(sec, code, now.Add(30*time.Second)) {
		t.Fatal("expected +1 skew TOTP code to verify")
	}
	if !VerifyTOTP(sec, code, now.Add(-30*time.Second)) {
		t.Fatal("expected -1 skew TOTP code to verify")
	}
	if VerifyTOTP(sec, code, now.Add(90*time.Second)) {
		t.Fatal("expected +3 skew TOTP code to be rejected")
	}
	if VerifyTOTP(sec, "abcdef", now) {
		t.Fatal("expected non-numeric code to be rejected")
	}

	plain, hashes, err := GenerateRecoveryCodes(8)
	if err != nil || len(plain) != 8 || len(hashes) != 8 {
		t.Fatalf("unexpected recovery codes: %v %v %v", plain, hashes, err)
	}
	if HashRecoveryCode(plain[0]) != hashes[0] {
		t.Fatal("recovery code hash mismatch")
	}
	if !IsStrongTOTPSecret(sec) {
		t.Fatal("generated TOTP secret should be >= 160 bits")
	}
	if IsStrongTOTPSecret("JBSWY3DPEHPK3PXP") {
		t.Fatal("80-bit secret should fail IsStrongTOTPSecret")
	}
	step, ok := VerifyTOTPStep(sec, code, now)
	if !ok || step != now.Unix()/30 {
		t.Fatalf("unexpected step match: step=%d ok=%v", step, ok)
	}
	appPw, appHash, err := GenerateWebDAVAppPassword()
	if err != nil || !strings.HasPrefix(appPw, "hd_") || HashWebDAVAppPassword(appPw) != appHash {
		t.Fatalf("unexpected WebDAV app password: %q %v", appPw, err)
	}

	lim := NewAttemptLimiter()
	for i := 0; i < 5; i++ {
		lim.RecordAccountFailure("totp", "alice")
	}
	if allowed, _ := lim.AllowAccount("totp", "alice"); allowed {
		t.Fatal("expected alice to be locked after 5 failures")
	}
	if allowed, _ := lim.AllowAccount("totp", "bob"); !allowed {
		t.Fatal("bob should not be locked by alice failures")
	}
	lim.ResetAccountFailure("totp", "alice")
	if allowed, _ := lim.AllowAccount("totp", "alice"); !allowed {
		t.Fatal("expected alice unlocked after reset")
	}
}
