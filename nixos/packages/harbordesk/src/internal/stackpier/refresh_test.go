package stackpier

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMergeContainerStatsPreservesRecentAndExpiresStale(t *testing.T) {
	now := time.Now()
	prev := []containerStat{
		{ID: "resona-full-id", CPU: 12.5, HasCPU: true, MemMB: 320, HasMemMB: true, At: now.Add(-10 * time.Second)},
		{ID: "stale-full-id", CPU: 9.0, HasCPU: true, MemMB: 128, HasMemMB: true, At: now.Add(-45 * time.Second)},
		{ID: "stopped-full-id", CPU: 1.0, HasCPU: true, MemMB: 64, HasMemMB: true, At: now.Add(-5 * time.Second)},
	}
	next := []containerStat{
		{ID: "peersync-id", CPU: 42.0, HasCPU: true, MemMB: 256, HasMemMB: true},
	}
	merged := mergeContainerStats(prev, next, []string{"peersync-id", "resona-full-id", "stale-full-id"}, now)
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged stats (fresh + recent carry-over), got %+v", merged)
	}
	var gotResona, gotStale, gotStopped bool
	for _, st := range merged {
		if st.ID == "resona-full-id" && st.MemMB == 320 && st.HasCPU {
			gotResona = true
		}
		if st.ID == "stale-full-id" {
			gotStale = true
		}
		if st.ID == "stopped-full-id" {
			gotStopped = true
		}
	}
	if !gotResona {
		t.Fatalf("expected recent carried-over reading for timed-out running container, got %+v", merged)
	}
	if gotStale {
		t.Fatalf("expected >30s stale reading dropped, got %+v", merged)
	}
	if gotStopped {
		t.Fatalf("expected stopped container dropped, got %+v", merged)
	}
}

func TestStreamEventsInvalidatesOnConnectAndHealthStatusOnly(t *testing.T) {
	payload := strings.Join([]string{
		`{"Type":"container","Action":"exec_start: /bin/sh","Actor":{"ID":"c1","Attributes":{"name":"app"}}}`,
		`{"Type":"container","Action":"health_status: healthy","Actor":{"ID":"c1","Attributes":{"name":"app"}}}`,
	}, "\n") + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := &Engine{
		ctx:    ctx,
		cancel: cancel,
		api:    &dockerAPIClient{client: srv.Client(), baseURL: srv.URL},
	}
	before := e.generation
	if err := e.streamEventsOnce(); err != nil {
		t.Fatalf("streamEventsOnce failed: %v", err)
	}
	// Expect +1 on stream connect/reconnect and +1 on health_status (skipping exec_start).
	if e.generation != before+2 {
		t.Fatalf("expected 2 invalidations (connect + health_status), got delta=%d", e.generation-before)
	}
}
