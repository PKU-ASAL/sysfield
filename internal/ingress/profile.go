package ingress

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"golang.org/x/crypto/curve25519"
)

var ErrInvalidProfile = errors.New("invalid wireguard profile")

type KeyPair struct {
	PrivateKey  string
	PublicKey   string
	Fingerprint string
}

func GenerateKeyPair() (KeyPair, error) {
	var private [32]byte
	if _, err := rand.Read(private[:]); err != nil {
		return KeyPair{}, err
	}
	public, err := curve25519.X25519(private[:], curve25519.Basepoint)
	if err != nil {
		return KeyPair{}, err
	}
	priv := base64.StdEncoding.EncodeToString(private[:])
	pub := base64.StdEncoding.EncodeToString(public)
	digest := sha256.Sum256(public)
	return KeyPair{PrivateKey: priv, PublicKey: pub, Fingerprint: hex.EncodeToString(digest[:])}, nil
}

type ProfileInput struct {
	PrivateKey, GatewayPublicKey, Endpoint string
	ClientAddress                          netip.Addr
	SandboxCIDR                            netip.Prefix
	DNS                                    netip.Addr
	ExpiresAt                              string
}

func RenderProfile(in ProfileInput) (string, error) {
	if in.PrivateKey == "" || in.GatewayPublicKey == "" || in.Endpoint == "" || !in.ClientAddress.IsValid() || !in.SandboxCIDR.IsValid() {
		return "", ErrInvalidProfile
	}
	allowed := in.SandboxCIDR.String()
	dns := ""
	if in.DNS.IsValid() {
		dns = in.DNS.String()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = %s/32\n", in.PrivateKey, in.ClientAddress)
	if dns != "" {
		fmt.Fprintf(&b, "DNS = %s\n", dns)
	}
	fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n", in.GatewayPublicKey, in.Endpoint, allowed)
	return b.String(), nil
}
