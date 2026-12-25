package tunnel

import (
	"encoding/base64"
	"testing"
)

func TestCleanToken(t *testing.T) {
	tok := base64.StdEncoding.EncodeToString([]byte(`{"a":"0123456789abcdef","t":"11111111-2222-3333-4444-555555555555","s":"c2VjcmV0"}`))
	for _, in := range []string{tok, "  " + tok + "\n", "cloudflared.exe service install " + tok, "cloudflared tunnel run --token " + tok, "--token=" + tok, `"` + tok + `"`} {
		if got, err := CleanToken(in); err != nil || got != tok {
			t.Errorf("%q: %v", in[:12], err)
		}
	}
	for _, in := range []string{"hello", "cloudflared tunnel run", tok[:20], base64.StdEncoding.EncodeToString([]byte(`{"a":"x"}`))} {
		if _, err := CleanToken(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

func TestHostFromLog(t *testing.T) {
	line := `2026-12-25T06:00:00Z INF Updated to new configuration config="{\"ingress\":[{\"hostname\":\"radio.example.org\",\"service\":\"http://127.0.0.1:80\"},{\"service\":\"http_status:404\"}],\"warp-routing\":{\"enabled\":false}}" version=1`
	if h := hostFromLog(line); h != "radio.example.org" {
		t.Errorf("got %q", h)
	}
	if h := hostFromLog("INF Registered tunnel connection"); h != "" {
		t.Errorf("got %q", h)
	}
}
