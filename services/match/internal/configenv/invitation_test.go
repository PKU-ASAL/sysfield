package configenv

import (
	"testing"
	"time"
)

func TestInvitationTTL(t *testing.T) {
	accepted := []struct {
		raw  string
		want time.Duration
	}{
		{"", DefaultInvitationTTL},          // unset keeps the product default
		{"72h", 72 * time.Hour},             // the documented three days
		{"1h", time.Hour},                   // the shortest useful link
		{"3h30m", 3*time.Hour + 30*time.Minute},
		{"720h", 720 * time.Hour},           // the longest accepted
	}
	for _, c := range accepted {
		got, err := InvitationTTL(c.raw)
		if err != nil || got != c.want {
			t.Errorf("InvitationTTL(%q) = %v, %v; want %v", c.raw, got, err, c.want)
		}
	}
	refused := []string{"30m", "0", "-1h", "721h", "3", "3d", "seventy-two hours"}
	for _, raw := range refused {
		if got, err := InvitationTTL(raw); err == nil {
			t.Errorf("InvitationTTL(%q) accepted %v", raw, got)
		}
	}
}
