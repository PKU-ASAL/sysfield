package access

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// SignContestantToken mints the stateless, self-describing contestant token:
// "cyberfield.<campaign_id>.<team_id>.<hmac>". The two ids are [a-z0-9-], so a
// consumer can parse them back out of the plaintext; only the hmac is secret.
// It is the bearer credential a contestant (human or agent) presents to prove
// it is the team it claims to be, verified by VerifyContestantToken under the
// same master key.
func SignContestantToken(masterKey []byte, campaignID, teamID string) string {
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte("cyberfield:" + campaignID + ":" + teamID))
	return "cyberfield." + campaignID + "." + teamID + "." + hex.EncodeToString(mac.Sum(nil))
}

// VerifyContestantToken returns the (campaign, team) encoded in token, or false
// if the token is malformed or the signature does not match (constant-time).
func VerifyContestantToken(masterKey []byte, token string) (string, string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 4 || parts[0] != "cyberfield" {
		return "", "", false
	}
	campaignID, teamID, sig := parts[1], parts[2], parts[3]
	expected := SignContestantToken(masterKey, campaignID, teamID)
	expectedSig := expected[strings.LastIndex(expected, ".")+1:]
	if !hmac.Equal([]byte(sig), []byte(expectedSig)) {
		return "", "", false
	}
	return campaignID, teamID, true
}
