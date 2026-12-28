package stackpier

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateMacvlanCreateInputAndCLIArgs(t *testing.T) {
	req := NetworkCreateRequest{
		Name:       "lan",
		Driver:     "macvlan",
		Parent:     "eno1",
		Subnet:     "10.10.10.0/24",
		Gateway:    "10.10.10.254",
		IPRange:    "10.10.10.192/27",
		HostAccess: true,
	}
	if err := validateMacvlanCreateInput(&req, "10.10.10.10"); err != nil {
		t.Fatalf("expected valid macvlan input, got %v", err)
	}
	if req.AuxAddress["host"] != "10.10.10.10" {
		t.Fatalf("unexpected aux addresses: %+v", req.AuxAddress)
	}
	if _, dup := req.AuxAddress["gateway"]; dup {
		t.Fatalf("gateway must not be duplicated in AuxAddress: %+v", req.AuxAddress)
	}
	args := macvlanCreateCLIArgs(req)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"network create --driver macvlan -o parent=eno1",
		"--subnet 10.10.10.0/24",
		"--gateway 10.10.10.254",
		"--ip-range 10.10.10.192/27",
		"--aux-address host=10.10.10.10",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in CLI args %q", want, joined)
		}
	}
	if args[len(args)-1] != "lan" {
		t.Fatalf("expected network name last, got %v", args)
	}

	badRange := req
	badRange.IPRange = "10.10.10.192/26" // includes gateway .254
	if err := validateMacvlanCreateInput(&badRange, "10.10.10.10"); err == nil {
		t.Fatal("expected error when ipRange includes gateway")
	}

	badHost := req
	badHost.IPRange = "10.10.10.0/27" // includes host .10
	if err := validateMacvlanCreateInput(&badHost, "10.10.10.10"); err == nil {
		t.Fatal("expected error when ipRange includes host IP")
	}

	dyn := NetworkCreateRequest{
		Name:       "lan-dyn",
		Driver:     "macvlan",
		Mode:       "dynamic",
		Parent:     "eno1",
		Subnet:     "10.10.10.0/24",
		Gateway:    "10.10.10.254",
		HostAccess: true,
	}
	if err := validateMacvlanCreateInput(&dyn, "10.10.10.10"); err != nil {
		t.Fatalf("expected valid dynamic macvlan input, got %v", err)
	}
	if dyn.IPRange != "10.10.10.10/32" || dyn.AuxAddress["host"] != "10.10.10.10" {
		t.Fatalf("expected reserved host /32 pool blocker, got ipRange=%q aux=%+v", dyn.IPRange, dyn.AuxAddress)
	}
}

func TestManualAddressModeRequiresReservedPool(t *testing.T) {
	for _, host := range []string{"", "192.168.1.20"} {
		req := NetworkCreateRequest{Parent: "eno1", Subnet: "10.0.0.0/24", Mode: "dynamic"}
		if validateMacvlanCreateInput(&req, host) == nil {
			t.Fatal("no reserved address")
		}
		req.Gateway = "10.0.0.1"
		if err := validateMacvlanCreateInput(&req, host); err != nil || req.IPRange != "10.0.0.1/32" {
			t.Fatalf("gateway: %+v %v", req, err)
		}
		req.HostAccess = true
		if validateMacvlanCreateInput(&req, host) == nil {
			t.Fatal("missing parent in subnet")
		}
	}
}

func TestDockerAPICreateMacvlanPayload(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/networks/create" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &gotBody); err != nil {
			t.Errorf("invalid json: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"mv1"}`))
	}))
	defer srv.Close()

	c := &dockerAPIClient{client: srv.Client(), baseURL: srv.URL}
	req := NetworkCreateRequest{
		Name:       "lan",
		Driver:     "macvlan",
		Parent:     "eno1",
		Subnet:     "10.10.10.0/24",
		Gateway:    "10.10.10.254",
		IPRange:    "10.10.10.192/27",
		AuxAddress: map[string]string{"host": "10.10.10.10"},
	}
	if err := c.createNetwork(context.Background(), req, "network"); err != nil {
		t.Fatalf("createNetwork failed: %v", err)
	}
	if gotBody["Driver"] != "macvlan" || gotBody["Name"] != "lan" {
		t.Fatalf("unexpected body: %+v", gotBody)
	}
	opts, _ := gotBody["Options"].(map[string]any)
	if opts["parent"] != "eno1" {
		t.Fatalf("expected parent eno1, got %+v", opts)
	}
	ipam, _ := gotBody["IPAM"].(map[string]any)
	cfgs, _ := ipam["Config"].([]any)
	if len(cfgs) != 1 {
		t.Fatalf("expected 1 IPAM config, got %+v", ipam)
	}
	cfg := cfgs[0].(map[string]any)
	if cfg["Subnet"] != "10.10.10.0/24" || cfg["Gateway"] != "10.10.10.254" || cfg["IPRange"] != "10.10.10.192/27" {
		t.Fatalf("unexpected IPAM cfg: %+v", cfg)
	}
}
