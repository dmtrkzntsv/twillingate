package notify

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestCloudURLsParse checks the URLs the Twillingate Cloud portal builds for
// a hosted instance's notification channel. testdata/cloud_urls.json is a
// copy of the portal's internal/channels/testdata/urls.json; keep the two in
// step. Each URL must parse here with the meaning the fixture states.
func TestCloudURLsParse(t *testing.T) {
	b, err := os.ReadFile("testdata/cloud_urls.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name    string            `json:"name"`
		URL     string            `json:"url"`
		Meaning map[string]string `json:"meaning"`
	}
	if err := json.Unmarshal(b, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatal("no fixtures")
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			s, err := Parse(f.URL)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			var got map[string]string
			switch v := s.(type) {
			case *telegram:
				got = map[string]string{"token": v.token, "chats": strings.Join(v.chats, ",")}
			case *slack:
				got = map[string]string{"path": v.path}
			case *discord:
				got = map[string]string{"id": v.id, "token": v.token}
			case *ntfy:
				got = map[string]string{"base": v.base, "topic": v.topic, "user": v.user, "pass": v.pass}
			case *smtpSender:
				got = map[string]string{"host": v.host, "port": v.port, "user": v.user, "pass": v.pass,
					"from": v.from, "to": strings.Join(v.to, ","), "starttls": strconv.FormatBool(v.starttls)}
			case *generic:
				got = map[string]string{"base": v.base, "path": v.path, "query": v.rawQuery}
			default:
				t.Fatalf("unexpected sender %T", s)
			}
			if len(got) != len(f.Meaning) {
				t.Errorf("meaning has %d keys, the %s sender %d", len(f.Meaning), s.Service(), len(got))
			}
			for k, want := range f.Meaning {
				if g, ok := got[k]; !ok || g != want {
					t.Errorf("%s = %q, want %q", k, g, want)
				}
			}
		})
	}
}
