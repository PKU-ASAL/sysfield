package configenv

import (
	"errors"
	"net/url"
)

// ValidateOrigin allows HTTPS deployment origins and loopback HTTP development.
func ValidateOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || raw != u.Scheme+"://"+u.Host || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return errors.New("SYSFIELD_AUTH_ORIGIN must be an HTTPS origin or loopback HTTP origin without a path")
	}
	return nil
}
