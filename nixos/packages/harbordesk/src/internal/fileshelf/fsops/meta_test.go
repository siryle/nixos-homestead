package fsops

import (
	"testing"
)

func TestParseIDMap(t *testing.T) {
	passwd := `# comment
root:x:0:0:root:/root:/bin/bash
sean:x:1000:100:Sean:/home/sean:/bin/zsh
invalid:line
nobody:x:65534:65534:Nobody:/nonexistent:/sbin/nologin
`
	m := parseIDMap(passwd)
	if m[0] != "root" || m[1000] != "sean" || m[65534] != "nobody" {
		t.Fatalf("unexpected passwd map: %+v", m)
	}
	if _, ok := m[999]; ok {
		t.Fatalf("did not expect uid 999 in map")
	}

	group := `root:x:0:
users:x:100:sean
docker:x:998:sean
`
	gm := parseIDMap(group)
	if gm[0] != "root" || gm[100] != "users" || gm[998] != "docker" {
		t.Fatalf("unexpected group map: %+v", gm)
	}
}
