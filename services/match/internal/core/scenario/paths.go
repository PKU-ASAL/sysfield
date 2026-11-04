package scenario

import (
	"io/fs"
	"path"
	"strings"
	"unicode"
)

// PathError rejects ambiguous file names rather than normalizing digest inputs.
// No caller-supplied path is reflected into the public error.
type PathError struct{}

func (*PathError) Error() string {
	return "赛题文件路径无效：请使用无歧义的相对文件路径，不允许绝对路径、点路径段、反斜杠、冒号、控制字符或文件与目录冲突"
}
func (e *PathError) UserMessage() string { return e.Error() }
func (*PathError) Unwrap() error         { return ErrIncompleteBundle }

// ValidatePaths checks all files, including competition metadata outside sysbox/.
// io/fs defines slash-separated paths independent of the control-plane host OS.
func ValidatePaths(files BundleFiles) error {
	for name := range files {
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) || strings.ContainsFunc(name, unicode.IsControl) {
			return &PathError{}
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if _, exists := files[parent]; exists {
				return &PathError{}
			}
		}
	}
	return nil
}
