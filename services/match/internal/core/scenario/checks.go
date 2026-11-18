package scenario

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNoChecks is the sentinel for a bundle whose root HCL declares no check
// block. It is deliberately part of the "incomplete bundle" family: the bundle
// is structurally publishable but unusable as a competition environment.
var ErrNoChecks = errors.New("赛题缺少可验证的 check")

// MissingChecksError reports a bundle that would publish a topology nothing can
// ever certify. The runtime only sets Asserted after evaluating a check block; with
// no check, Ready stays Unknown and the assignment can never become ready.
type MissingChecksError struct{}

func (e *MissingChecksError) Error() string {
	return "赛题缺少 check：sysbox/ 根目录的 HCL 至少需要一个 check \"<name>\" 块，并在其中用 assert 验证拓扑真的可用；没有 check 的环境永远无法判定为 Ready"
}

func (e *MissingChecksError) UserMessage() string { return e.Error() }

// Is makes the existing "incomplete bundle" handling (HTTP 400) cover this
// error without teaching every caller a second sentinel.
func (e *MissingChecksError) Is(target error) bool {
	return target == ErrNoChecks || target == ErrIncompleteBundle
}

// ErrSplitTopology rejects a bundle that asks the runtime to split one environment
// across hosts. Every worker runs its own runtime, so an environment runs on
// exactly one of them.
var ErrSplitTopology = fmt.Errorf("%w: 赛题声明了跨宿主分片（%s），一个环境只能运行在一个 worker 上", ErrIncompleteBundle, splitManifest)

const splitManifest = "distributed.sysbox.json"

// RequireChecks requires a root check and refuses a split topology.
// This is a publish-time guard, not an HCL parser: the runtime owns HCL
// syntax and validates the check shape when the project is loaded. The scan is
// deliberately conservative in the safe direction — a block it cannot see
// rejects the bundle, while an unusual spelling it accepts still has to pass
// the runtime at apply time.
func RequireChecks(files BundleFiles) error {
	if _, split := files[TopologyDirectoryPrefix+splitManifest]; split {
		return ErrSplitTopology
	}
	for path, content := range files {
		if !strings.HasPrefix(path, TopologyDirectoryPrefix) {
			continue
		}
		relative := strings.TrimPrefix(path, TopologyDirectoryPrefix)
		if relative == "" || strings.Contains(relative, "/") || !strings.HasSuffix(relative, ".hcl") {
			continue
		}
		if hasRootCheckBlock(content) {
			return nil
		}
	}
	return &MissingChecksError{}
}

// hasRootCheckBlock reports whether the source declares a top-level
// `check "<label>"` block. Comments, quoted strings and heredocs are skipped so
// text inside them cannot satisfy the requirement, and brace depth keeps a
// check nested in another block from counting.
func hasRootCheckBlock(src []byte) bool {
	depth := 0
	for i := 0; i < len(src); {
		switch c := src[i]; {
		case c == '#':
			i = skipLine(src, i+1)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			i = skipLine(src, i+2)
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < len(src) {
				i += 2
			} else {
				i = len(src)
			}
		case c == '"':
			i = skipQuoted(src, i)
		case c == '<' && i+1 < len(src) && src[i+1] == '<':
			i = skipHeredoc(src, i)
		case c == '{':
			depth++
			i++
		case c == '}':
			if depth > 0 {
				depth--
			}
			i++
		case depth == 0 && isIdentStart(c):
			start := i
			for i < len(src) && isIdentByte(src[i]) {
				i++
			}
			if string(src[start:i]) != "check" {
				continue
			}
			j := i
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				j++
			}
			if j < len(src) && src[j] == '"' {
				return true
			}
			i = j
		default:
			i++
		}
	}
	return false
}

// skipLine consumes through (and including) the next newline. Consuming it is
// what guarantees progress in the heredoc scanner.
func skipLine(src []byte, i int) int {
	for i < len(src) && src[i] != '\n' {
		i++
	}
	if i < len(src) {
		i++
	}
	return i
}

func skipQuoted(src []byte, i int) int {
	i++
	for i < len(src) && src[i] != '"' {
		if src[i] == '\\' {
			i++
		}
		i++
	}
	if i < len(src) {
		i++
	}
	return i
}

// skipHeredoc consumes `<<MARKER`, `<<-MARKER` and everything through the
// closing marker line. An unterminated heredoc consumes the rest of the file,
// which means no later text can be mistaken for a check block.
func skipHeredoc(src []byte, i int) int {
	i += 2
	if i < len(src) && src[i] == '-' {
		i++
	}
	start := i
	for i < len(src) && src[i] != '\n' && src[i] != '\r' {
		i++
	}
	marker := strings.TrimSpace(string(src[start:i]))
	if marker == "" {
		return i
	}
	i = skipLine(src, i)
	for i < len(src) {
		lineStart := i
		for i < len(src) && src[i] != '\n' && src[i] != '\r' {
			i++
		}
		line := strings.TrimSpace(string(src[lineStart:i]))
		i = skipLine(src, i)
		if line == marker {
			break
		}
	}
	return i
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentByte(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '-'
}
