package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type Announcement struct {
	ID              int64      `json:"id"`
	CampaignID      string     `json:"campaign_id"`
	Title           string     `json:"title"`
	Content         string     `json:"content"`
	AuthorStudentID string     `json:"author_student_id"`
	PublishedAt     time.Time  `json:"published_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Pinned          bool       `json:"pinned"`
	ArchivedAt      *time.Time `json:"archived_at"`
}
type AnnouncementStore struct{ pool *pgxpool.Pool }

func NewAnnouncementStore(pool *pgxpool.Pool) *AnnouncementStore {
	return &AnnouncementStore{pool: pool}
}
func (s *AnnouncementStore) List(ctx context.Context, campaign string, includeArchived bool) ([]Announcement, error) {
	q := `SELECT id,campaign_id,title,content,author_student_id,published_at,updated_at,pinned,archived_at FROM campaign_announcements WHERE campaign_id=$1`
	if !includeArchived {
		q += ` AND archived_at IS NULL`
	}
	q += ` ORDER BY pinned DESC,published_at DESC`
	rows, err := s.pool.Query(ctx, q, campaign)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Announcement{}
	for rows.Next() {
		var a Announcement
		if err := rows.Scan(&a.ID, &a.CampaignID, &a.Title, &a.Content, &a.AuthorStudentID, &a.PublishedAt, &a.UpdatedAt, &a.Pinned, &a.ArchivedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *AnnouncementStore) Create(ctx context.Context, campaign, title, content, author string, pinned bool) (Announcement, error) {
	var a Announcement
	err := s.pool.QueryRow(ctx, `INSERT INTO campaign_announcements(campaign_id,title,content,author_student_id,pinned) VALUES($1,$2,$3,$4,$5) RETURNING id,campaign_id,title,content,author_student_id,published_at,updated_at,pinned,archived_at`, campaign, title, content, author, pinned).Scan(&a.ID, &a.CampaignID, &a.Title, &a.Content, &a.AuthorStudentID, &a.PublishedAt, &a.UpdatedAt, &a.Pinned, &a.ArchivedAt)
	return a, err
}
func (s *AnnouncementStore) Update(ctx context.Context, id int64, title, content string, pinned bool) (Announcement, error) {
	var a Announcement
	err := s.pool.QueryRow(ctx, `UPDATE campaign_announcements SET title=$2,content=$3,pinned=$4,updated_at=now() WHERE id=$1 RETURNING id,campaign_id,title,content,author_student_id,published_at,updated_at,pinned,archived_at`, id, title, content, pinned).Scan(&a.ID, &a.CampaignID, &a.Title, &a.Content, &a.AuthorStudentID, &a.PublishedAt, &a.UpdatedAt, &a.Pinned, &a.ArchivedAt)
	return a, err
}
func (s *AnnouncementStore) Archive(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE campaign_announcements SET archived_at=COALESCE(archived_at,now()),updated_at=now() WHERE id=$1`, id)
	return err
}

var _ = pgx.ErrNoRows
