package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/announcements"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

func TestAnnouncementWireNames(t *testing.T) {
	raw, err := json.Marshal(announcements.Announcement{ID: 1, Title: "通知", Content: "内容", PublishedAt: time.Now(), Pinned: true})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "title", "content", "published_at", "pinned", "archived_at"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
}
func TestAnnouncementRejectsOtherCampaign(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/contestant/campaigns/other/announcements", nil)
	r.SetPathValue("campaign_id", "other")
	r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{CampaignID: "mine", TeamID: "team"}))
	w := httptest.NewRecorder()
	(&Server{}).handleListContestantAnnouncements(w, r)
	if w.Code != 403 {
		t.Fatalf("got %d", w.Code)
	}
}
