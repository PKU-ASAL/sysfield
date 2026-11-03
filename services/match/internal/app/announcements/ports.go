// Package announcements defines application contracts shared by protocol and persistence adapters.
package announcements

import (
	"context"
	"time"
)

type Announcement struct {
	ID           int64      `json:"id"`
	CampaignID   string     `json:"campaign_id"`
	Title        string     `json:"title"`
	Content      string     `json:"content"`
	AuthorUserID string     `json:"author_user_id"`
	PublishedAt  time.Time  `json:"published_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	Pinned       bool       `json:"pinned"`
	ArchivedAt   *time.Time `json:"archived_at"`
}

type Reader interface {
	List(context.Context, string, bool) ([]Announcement, error)
}

// Writer owns mutations; readers cannot accidentally issue them.
type Writer interface {
	Create(context.Context, string, string, string, string, bool) (Announcement, error)
	Update(context.Context, int64, string, string, bool) (Announcement, error)
	Archive(context.Context, int64) error
}

// Store combines the contracts required by the HTTP service.
type Store interface {
	Reader
	Writer
}
