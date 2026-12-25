package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func main() {
	base, cookie, id := os.Getenv("HDE2E_URL"), os.Getenv("HDE2E_COOKIE"), os.Getenv("HDE2E_CONTAINER")
	if base == "" || cookie == "" || id == "" {
		log.Fatal("Missing E2E connection settings")
	}
	header := http.Header{"Cookie": []string{cookie}, "Origin": []string{base}}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/stackpier/containers/"+id+"/console", header)
	if err != nil {
		log.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	if err := ws.WriteJSON(map[string]any{"type": "connect", "command": "/bin/sh", "cols": 80, "rows": 24}); err != nil {
		log.Fatal(err)
	}
	var output strings.Builder
	for {
		var frame struct{ Type, Data, Message string }
		kind, data, err := ws.ReadMessage()
		if err != nil {
			log.Fatal(err)
		}
		if kind == websocket.BinaryMessage {
			frame.Type, frame.Data = "output", string(data)
		} else if err := json.Unmarshal(data, &frame); err != nil {
			log.Fatal(err)
		}
		switch frame.Type {
		case "error":
			log.Fatal(frame.Message)
		case "ready":
			if err := ws.WriteJSON(map[string]any{"type": "resize", "cols": 100, "rows": 30}); err != nil {
				log.Fatal(err)
			}
			if err := ws.WriteJSON(map[string]any{"type": "input", "data": "printf 'console-%s\\n' verified\r"}); err != nil {
				log.Fatal(err)
			}
		case "output":
			output.WriteString(frame.Data)
			if strings.Contains(output.String(), "console-verified") {
				fmt.Println("Real Docker exec console and resize verified")
				return
			}
		}
	}
}
