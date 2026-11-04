package httpapi

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

// encodedBundleFiles rejects duplicate decoded JSON keys before a map can
// silently replace one file's bytes with another (including escaped keys).
type encodedBundleFiles map[string]string

func (files *encodedBundleFiles) UnmarshalJSON(raw []byte) error {
	if !validJSONUnicode(raw) {
		return userError("赛题文件路径编码无效：必须为有效 UTF-8 和 Unicode")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return userError("files 必须是文件路径到 base64 内容的对象")
	}
	result := encodedBundleFiles{}
	for decoder.More() {
		token, err = decoder.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok {
			return userError("赛题文件路径必须是文本")
		}
		if _, exists := result[name]; exists {
			return userError("赛题文件路径重复")
		}
		var content string
		if err = decoder.Decode(&content); err != nil {
			return err
		}
		result[name] = content
	}
	if _, err = decoder.Token(); err != nil {
		return err
	}
	*files = result
	return nil
}

// encoding/json accepts malformed Unicode by replacing it with U+FFFD. Reject
// it before decoding so uploaded path bytes cannot silently change identity.
// JSON syntax is checked by encoding/json before UnmarshalJSON is invoked.
func validJSONUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		value, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
		if value < 0xd800 || value > 0xdbff {
			continue
		}
		if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
