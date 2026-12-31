package server

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestSharedTaskContract(t *testing.T) {
	raw, err := os.ReadFile("testdata/task.json")
	if err != nil {
		t.Fatal(err)
	}
	var task workspaceTask
	if err = json.Unmarshal(raw, &task); err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	var before, after map[string]any
	if json.Unmarshal(raw, &before) != nil || json.Unmarshal(wire, &after) != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("wire contract changed: %s", wire)
	}
}
