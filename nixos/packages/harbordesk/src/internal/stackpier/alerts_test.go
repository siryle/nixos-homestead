package stackpier

import "testing"

func TestEngineHandleDockerEventAlerts(t *testing.T) {
	type captured struct {
		event, severity, dedupKey, title, body string
	}
	var got []captured
	e := &Engine{
		OnAlert: func(event, severity, dedupKey, title, body string) {
			got = append(got, captured{event, severity, dedupKey, title, body})
		},
	}

	// Graceful exit (0) should NOT alert
	e.handleDockerEvent("container", "die", "abc123", map[string]string{"name": "app", "exitCode": "0", "image": "nginx"})
	if len(got) != 0 {
		t.Fatalf("exitCode 0 should not alert, got %+v", got)
	}

	// Non-zero exit alerts
	e.handleDockerEvent("container", "die", "abc123", map[string]string{"name": "app", "exitCode": "1", "image": "nginx"})
	// OOM alerts critical
	e.handleDockerEvent("container", "oom", "abc123", map[string]string{"name": "db", "image": "postgres"})
	// Unhealthy alerts warning
	e.handleDockerEvent("container", "health_status: unhealthy", "abc123", map[string]string{"name": "api", "image": "api:latest"})
	// Healthy does NOT alert
	e.handleDockerEvent("container", "health_status: healthy", "abc123", map[string]string{"name": "api"})
	// Non-container ignored
	e.handleDockerEvent("image", "oom", "img1", map[string]string{"name": "x"})

	if len(got) != 3 {
		t.Fatalf("expected 3 alerts, got %+v", got)
	}
	if got[0].event != "container" || got[0].dedupKey != "app:die" || got[0].severity != "warning" {
		t.Fatalf("unexpected die alert: %+v", got[0])
	}
	if got[1].event != "container" || got[1].dedupKey != "db:oom" || got[1].severity != "critical" {
		t.Fatalf("unexpected oom alert: %+v", got[1])
	}
	if got[2].event != "container" || got[2].dedupKey != "api:unhealthy" || got[2].severity != "warning" {
		t.Fatalf("unexpected unhealthy alert: %+v", got[2])
	}
}
