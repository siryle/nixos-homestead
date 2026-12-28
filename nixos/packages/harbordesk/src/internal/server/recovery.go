package server

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"
)

func (s *Server) recoveryManifest(ctx context.Context) json.RawMessage {
	var profile map[string]any
	if json.Unmarshal([]byte(os.Getenv("HD_RECOVERY")), &profile) != nil || profile == nil {
		return nil
	}
	port, _ := strconv.Atoi(s.cfg.Port)
	profile["port"] = port
	if fw, ok := profile["firewall"].(map[string]any); ok {
		fw["firewallPorts"] = []int{port}
	}
	profile["harborDesk"] = Version
	if target, e := os.Readlink("/run/current-system"); e == nil {
		profile["system"] = target
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var inventory []json.RawMessage
	ids, err := dockerRead(ctx, "ps", "-aq", "--no-trunc")
	if err == nil && ids != "" {
		args := []string{"inspect", "--type", "container", "--format", `{"name":{{json .Name}},"image":{{json .Config.Image}},"mounts":{{json .Mounts}},"stack":{{json (index .Config.Labels "com.docker.compose.project")}},"depends":{{json (index .Config.Labels "com.docker.compose.depends_on")}}}`}
		for _, id := range strings.Fields(ids) {
			if dockerID.MatchString(id) {
				args = append(args, id)
			}
		}
		var body string
		body, err = dockerRead(ctx, args...)
		if err == nil {
			for _, line := range strings.Split(body, "\n") {
				if json.Valid([]byte(line)) {
					inventory = append(inventory, json.RawMessage(line))
				}
			}
		}
	}
	profile["inventoryComplete"] = err == nil
	profile["containers"] = inventory
	b, _ := json.Marshal(profile)
	if len(b) > 900*1024 {
		delete(profile, "containers")
		profile["inventoryComplete"] = false
		b, _ = json.Marshal(profile)
	}
	return b
}
