package configenv

import "testing"

func TestPublicOrigin(t *testing.T) {
	for _, value := range []string{"https://sysfield.pku.edu.cn", "https://field.example:8443", "http://127.0.0.1:39888", "http://localhost:5173", "http://[::1]:39888"} {
		if err := ValidateOrigin(value); err != nil {
			t.Errorf("valid origin %q: %v", value, err)
		}
	}
	for _, value := range []string{"", "https://field.example/", "https://field.example/path", "https://field.example?", "https://field.example?a=1", "https://field.example#part", "https://field.example#", "https://user:pass@field.example", "http://field.example", "ftp://field.example", "//field.example"} {
		if err := ValidateOrigin(value); err == nil {
			t.Errorf("invalid origin accepted: %q", value)
		}
	}
}
