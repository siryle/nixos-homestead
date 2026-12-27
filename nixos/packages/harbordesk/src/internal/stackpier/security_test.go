package stackpier

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestSanitizedDockerEnvStripsSecrets(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"HOME=/root",
		"DOCKER_HOST=unix:///var/run/docker.sock",
		"DOCKER_CONFIG=/data/docker",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"XDG_RUNTIME_DIR=/run/user/1000",
		"HARBORDESK_ADMIN_PASS=super-secret",
		"FILESHELF_JWT_SECRET=jwt-secret",
		"AWS_SECRET_ACCESS_KEY=aws-secret",
		"UNRELATED_TOKEN=nope",
	}
	out := sanitizedDockerEnv(in)
	joined := strings.Join(out, "\n")
	for _, want := range []string{"PATH=", "HOME=", "DOCKER_HOST=", "DOCKER_CONFIG=", "LANG=", "LC_ALL=", "XDG_RUNTIME_DIR="} {
		if !strings.Contains(joined, want) {
			t.Errorf("sanitizedDockerEnv dropped required var %q: %v", want, out)
		}
	}
	for _, forbidden := range []string{"HARBORDESK_ADMIN_PASS", "FILESHELF_JWT_SECRET", "AWS_SECRET_ACCESS_KEY", "UNRELATED_TOKEN"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("sanitizedDockerEnv leaked secret var %q: %v", forbidden, out)
		}
	}
}

func TestValidateTokenRealmURLFailsClosedOnDNSError(t *testing.T) {
	u, err := url.Parse("https://nonexistent.invalid.example/v2/token")
	if err != nil {
		t.Fatal(err)
	}
	if err := validateTokenRealmURL(context.Background(), u, "https", false); err == nil {
		t.Fatal("expected DNS lookup failure to fail closed")
	}
}
