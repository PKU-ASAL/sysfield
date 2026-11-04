package httpapi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/accesscode"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
)

// accessCodeWords is the word list access codes draw from. Codes look like
// "panda-river-quick-fox" — four lowercase words joined by "-". 100 words give
// 10^8 combinations, which is ample for an online-verified code (each attempt
// is an API call, so offline brute force does not apply).
var accessCodeWords = []string{
	"alpha", "amber", "apple", "arrow", "atlas", "aurora", "bamboo", "banana",
	"basil", "bison", "blaze", "bloom", "breeze", "brook", "cactus", "canyon",
	"cedar", "cherry", "clover", "cobalt", "coral", "cosmos", "crane", "crystal",
	"cypress", "dahlia", "delta", "dolphin", "dragon", "eagle", "echo", "ember",
	"falcon", "fern", "forest", "fossil", "fox", "garden", "gecko", "glacier",
	"grape", "harbor", "hawk", "hazel", "honey", "indigo", "iris", "island",
	"ivory", "jade", "jasper", "jungle", "kite", "kiwi", "lagoon", "larkspur",
	"lemon", "lilac", "lily", "lotus", "lynx", "mango", "maple", "meadow",
	"moss", "nebula", "ocean", "olive", "onyx", "orchid", "otter", "panda",
	"pebble", "peony", "petal", "pine", "quartz", "raven", "reed", "river",
	"rose", "saffron", "sage", "sakura", "salmon", "sierra", "sky", "sparrow",
	"stone", "tiger", "tulip", "umber", "valley", "violet", "willow", "wolf",
	"yonder", "zephyr", "zinnia",
}

// generateAccessCode draws four words and joins them with "-".
func generateAccessCode() (string, error) {
	words := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(accessCodeWords))))
		if err != nil {
			return "", err
		}
		words = append(words, accessCodeWords[n.Int64()])
	}
	return strings.Join(words, "-"), nil
}

// accessCodeHash returns the lookup digest; display content is separately encrypted.
func accessCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func (s *Server) codeCipher() (cipher.AEAD, error) {
	// Persisted cryptographic domain: branding changes must not change existing values.
	key := sha256.Sum256(append([]byte("cyberfield:access-code:v1:"), s.masterKey...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (s *Server) encryptCode(id, code string) (string, error) {
	a, err := s.codeCipher()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(a.Seal(nonce, nonce, []byte(code), []byte(id))), nil
}
func (s *Server) writeAccessCode(w http.ResponseWriter, id string, c accesscode.Code) {
	w.Header().Set("Cache-Control", "no-store")
	code := ""
	if c.Encrypted != "" {
		a, err := s.codeCipher()
		if err != nil {
			writeError(w, 500, err)
			return
		}
		raw, err := base64.RawStdEncoding.DecodeString(c.Encrypted)
		if err != nil || len(raw) < a.NonceSize() {
			writeError(w, 500, userError("比赛码读取失败"))
			return
		}
		plain, err := a.Open(nil, raw[:a.NonceSize()], raw[a.NonceSize():], []byte(id))
		if err != nil {
			writeError(w, 500, userError("比赛码解密失败，请检查主密钥"))
			return
		}
		code = string(plain)
	}
	writeJSON(w, 200, map[string]any{"access_code": code, "configured": c.Hash != "", "needs_reset": c.Hash != "" && c.Encrypted == ""})
}
func (s *Server) handleReadAccessCode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("campaign_id")
	c, err := s.codes.ReadAccessCode(r.Context(), id)
	if err != nil {
		accessCodeError(w, err)
		return
	}
	s.writeAccessCode(w, id, c)
}
func (s *Server) handleGenerateAccessCode(w http.ResponseWriter, r *http.Request) {
	s.saveAccessCode(w, r, false)
}
func (s *Server) handleResetAccessCode(w http.ResponseWriter, r *http.Request) {
	s.saveAccessCode(w, r, true)
}
func (s *Server) saveAccessCode(w http.ResponseWriter, r *http.Request, reset bool) {
	id := r.PathValue("campaign_id")
	code, err := generateAccessCode()
	if err != nil {
		accessCodeError(w, err)
		return
	}
	encrypted, err := s.encryptCode(id, code)
	if err != nil {
		accessCodeError(w, err)
		return
	}
	c, err := s.codes.SaveAccessCode(r.Context(), id, accessCodeHash(code), encrypted, reset)
	if err != nil {
		accessCodeError(w, err)
		return
	}
	s.writeAccessCode(w, id, c)
}
func accessCodeError(w http.ResponseWriter, err error) {
	status := 500
	if errors.Is(err, query.ErrNotFound) {
		status = 404
	}
	writeError(w, status, err)
}
