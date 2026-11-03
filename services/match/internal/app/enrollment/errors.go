package enrollment

import "errors"

// ErrCampaignNotOpen preserves the existing public error text while remaining independent of storage.
var ErrCampaignNotOpen = errors.New("postgres: campaign not open")
