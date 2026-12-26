package stackpier

import (
	bytebuf "bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCalculateCPUPercentGuardsUnderflow(t *testing.T) {
	if got := calculateCPUPercent(100, 200, 500, 100, 4, 4); got != 0 {
		t.Fatalf("expected 0 on total < preTotal, got %v", got)
	}
	if got := calculateCPUPercent(200, 100, 100, 500, 4, 4); got != 0 {
		t.Fatalf("expected 0 on sys < preSys, got %v", got)
	}
	if got := calculateCPUPercent(200, 100, 500, 100, 2, 0); got != 50 {
		t.Fatalf("expected 50, got %v", got)
	}
}

func TestTailWriterCompactsAndShrinks(t *testing.T) {
	w := &tailWriter{limit: 16}
	for i := 0; i < 20; i++ {
		_, _ = w.Write([]byte("0123456789abcdef"))
	}
	if got := w.String(); len(got) != 16 || got != "0123456789abcdef" {
		t.Fatalf("unexpected tail: %q", got)
	}
	// Force a huge write so cap exceeds 2*limit and verify shrink.
	_, _ = w.Write(bytebuf.Repeat([]byte("z"), 1024))
	if cap(w.data) > 2*w.limit {
		t.Fatalf("tailWriter backing array leaked: cap=%d limit=%d", cap(w.data), w.limit)
	}
	if w.String() != strings.Repeat("z", 16) {
		t.Fatalf("unexpected tail after huge write: %q", w.String())
	}
}

func TestValidateTokenRealmURLAndCrossHostRedirect(t *testing.T) {
	ctx := context.Background()
	metaURL, _ := url.Parse("https://169.254.169.254/latest/meta-data/")
	if err := validateTokenRealmURL(ctx, metaURL, "https", true); err == nil {
		t.Fatal("expected metadata IP blocked even when allowPrivate=true")
	}
	lanURL, _ := url.Parse("https://192.168.1.10:5000/v2/token")
	if err := validateTokenRealmURL(ctx, lanURL, "https", false); err == nil {
		t.Fatal("expected private IP blocked for public registry")
	}
	if err := validateTokenRealmURL(ctx, lanURL, "https", true); err != nil {
		t.Fatalf("expected private IP allowed for homelab LAN registry: %v", err)
	}

	var gotAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"token":"ok"}`))
	}))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/final", http.StatusFound)
	}))
	defer redir.Close()

	e := &Engine{}
	tok, err := e.fetchBearerToken(ctx, redir.Client(), "http", `Bearer realm="`+redir.URL+`/token"`, "alice", "secret", "127.0.0.1:5000")
	if err != nil || tok != "ok" {
		t.Fatalf("fetchBearerToken: (%q, %v)", tok, err)
	}
	if gotAuth != "" {
		t.Fatalf("expected Authorization stripped on cross-host redirect, got %q", gotAuth)
	}
}

func TestStreamingCommandBlocklist(t *testing.T) {
	blocked := [][]string{
		{"compose", "logs", "-f"},
		{"compose", "-f", "compose.yaml", "logs", "--follow", "web"},
		{"attach", "web"},
		{"exec", "-it", "web", "sh"},
		{"wait", "web"},
		{"service", "logs", "-f", "api"},
	}
	for _, args := range blocked {
		if err := streamingCommand(args); err == nil {
			t.Fatalf("expected %v blocked", args)
		}
	}
	allowed := [][]string{
		{"compose", "logs", "--tail", "20"},
		{"exec", "web", "ls", "-la"},
		{"stats", "--no-stream"},
	}
	for _, args := range allowed {
		if err := streamingCommand(args); err != nil {
			t.Fatalf("expected %v allowed, got %v", args, err)
		}
	}
}

func TestNetworksIgnoresIndividual404(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/networks":
			_, _ = w.Write([]byte(`[{"Id":"n1","Name":"keep","Driver":"bridge"},{"Id":"n2","Name":"gone","Driver":"bridge"}]`))
		case "/networks/n1":
			_, _ = w.Write([]byte(`{"Id":"n1","Name":"keep","Driver":"bridge"}`))
		case "/networks/n2":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"network not found"}`))
		}
	}))
	defer srv.Close()
	c := &dockerAPIClient{client: srv.Client(), baseURL: srv.URL}
	nets, err := c.networks(context.Background())
	if err != nil {
		t.Fatalf("expected 404 network ignored, got %v", err)
	}
	if len(nets) != 1 || nets[0].ID != "n1" {
		t.Fatalf("unexpected networks: %+v", nets)
	}
}

func TestLocalOnlyImageDetection(t *testing.T) {
	composeBuilt := localImageInfo{
		ID:          "sha256:aaa",
		RepoDigests: []string{"linky@sha256:aaa"},
	}
	composeBuilt.Config.Labels = map[string]string{"com.docker.compose.project": "linky"}
	if !isLocalOnlyImage([]localImageInfo{composeBuilt}, true) {
		t.Fatal("expected docker-compose built image treated as local even with containerd RepoDigests")
	}

	pulled := localImageInfo{
		ID:          "sha256:bbb",
		RepoDigests: []string{"gitea/gitea@sha256:bbb"},
	}
	if isLocalOnlyImage([]localImageInfo{pulled}, true) {
		t.Fatal("expected pulled registry image not treated as local")
	}

	if !isBareImageTagLocal("waymark:local") || !isBareImageTagLocal("mirage:LOCAL") {
		t.Fatal("expected bare :local images treated as local")
	}
	if isBareImageTagLocal("gitea.example.com/team/app:local") || isBareImageTagLocal("nginx:alpine") {
		t.Fatal("did not expect namespaced :local or official :alpine treated as bare local")
	}
	if !isBareDockerHubImage("javstrm:latest") || isBareDockerHubImage("org/app:latest") || isBareDockerHubImage("ghcr.io/org/app:latest") {
		t.Fatal("unexpected isBareDockerHubImage classification")
	}
	if !isRegistryMissingOrDenied("errors:\ndenied: requested access to the resource is denied\nunauthorized: authentication required") {
		t.Fatal("expected denied/unauthorized manifest error detected")
	}
	if !isRegistryMissingOrDenied("unexpected registry status 404") || isRegistryMissingOrDenied("token status 401") || isRegistryMissingOrDenied("toomanyrequests: HTTP 429") {
		t.Fatal("unexpected isRegistryMissingOrDenied classification")
	}
}
