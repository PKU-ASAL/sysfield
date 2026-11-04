package postgres

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/accesscode"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/admins"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/announcements"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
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
