package oauth

import (
	"strings"
	"testing"
)

func FuzzChallenge(f *testing.F) {
	for _, seed := range []string{`Bearer resource_metadata="https://x.example/a", scope="a b"`, `bearer a=b,c="d\"e"`, `Bearer a="`, `Bearer ===`, "Basic x"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, header string) {
		for key := range Challenge(header) {
			if key != strings.ToLower(key) {
				t.Fatalf("%q is not a lower-case name", key)
			}
		}
	})
}

func FuzzResource(f *testing.F) {
	for _, seed := range []string{"https://MCP.example.com/mcp#x", "http://127.0.0.1:80/", "http://evil.example", "https://user:pw@x.example", "://"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, server string) {
		resource, err := Resource(server)
		if err != nil {
			return
		}
		u, err := CheckURL(resource)
		if err != nil {
			t.Fatalf("%q became %q, which is refused: %v", server, resource, err)
		}
		if u.Scheme != "https" && !Loopback(u.Hostname()) {
			t.Fatalf("%q may be used without encryption", resource)
		}
	})
}
