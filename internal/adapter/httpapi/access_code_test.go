package httpapi

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestPersistentCodeReadGenerateReset(t *testing.T) {
	store := &fakeStore{}
	s := newServer(store, &fakeObserver{}, nil)
	first := doRequest(t, s, "POST", "/v1/campaigns/c/access-code", "")
	require.Equal(t, 200, first.Code)
	var code struct {
		Code string `json:"access_code"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &code))
	require.NotEmpty(t, code.Code)
	require.NotContains(t, store.code.Encrypted, code.Code)
	require.JSONEq(t, first.Body.String(), doRequest(t, s, "GET", "/v1/campaigns/c/access-code", "").Body.String())
	require.JSONEq(t, first.Body.String(), doRequest(t, s, "POST", "/v1/campaigns/c/access-code", "").Body.String())
	reset := doRequest(t, s, "POST", "/v1/campaigns/c/access-code/reset", "")
	require.NotEqual(t, first.Body.String(), reset.Body.String())
	require.Equal(t, 401, doAuthRequest(t, s, "GET", "/v1/campaigns/c/access-code", "", "").Code)
}
func TestCodeCipherBindsCampaign(t *testing.T) {
	s := newServer(&fakeStore{}, &fakeObserver{}, nil)
	encrypted, err := s.encryptCode("a", "secret-code")
	require.NoError(t, err)
	store := &fakeStore{}
	store.code.Hash = "hash"
	store.code.Encrypted = encrypted
	s.codes = store
	require.Equal(t, 500, doRequest(t, s, "GET", "/v1/campaigns/b/access-code", "").Code)
}
