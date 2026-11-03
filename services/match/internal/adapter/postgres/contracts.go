package postgres

import (
	"github.com/pku-asal/cyberfield/internal/app/accesscode"
	"github.com/pku-asal/cyberfield/internal/app/admins"
	"github.com/pku-asal/cyberfield/internal/app/announcements"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/app/browserauth"
	"github.com/pku-asal/cyberfield/internal/app/campaignquery"
	"github.com/pku-asal/cyberfield/internal/app/enrollment"
)

// Persistence implements application-owned contracts. HTTP depends only on
// those contracts; changes to either side are checked here at compile time.
var (
	_ assignmentquery.Reader          = (*AssignmentRepository)(nil)
	_ campaignquery.Reader            = (*CampaignRepository)(nil)
	_ campaignquery.ParticipantReader = (*IdentityRepository)(nil)
	_ browserauth.OAuthStore          = (*IdentityRepository)(nil)
	_ browserauth.LocalCredentials    = (*LocalAdminStore)(nil)
	_ enrollment.Store                = (*TeamEnrollmentStore)(nil)
	_ announcements.Store             = (*AnnouncementStore)(nil)
	_ admins.Store                    = (*AdminStore)(nil)
	_ accesscode.Store                = (*CampaignRepository)(nil)
)
