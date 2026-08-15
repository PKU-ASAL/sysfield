package workflow

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pku-asal/cyberfield/internal/core"
)

const instanceCIDRPlaceholder = "${CYBERFIELD_INSTANCE_CIDR}"
const instanceIPPlaceholder = "${CYBERFIELD_INSTANCE_IP}"

var sandboxOrdinal = regexp.MustCompile(`-(\d{3})$`)
var cyberFieldToken = regexp.MustCompile(`\$\{CYBERFIELD_[A-Za-z0-9_]+\}`)
var instanceHostPlaceholder = regexp.MustCompile(`^\$\{CYBERFIELD_INSTANCE_IP_([0-9]{1,3})\}$`)

func RenderInstanceRevision(revision core.ScenarioRevision, sandboxID string) (core.ScenarioRevision, error) {
	content := string(revision.Content())
	if !strings.Contains(content, instanceCIDRPlaceholder) {
		return revision, nil
	}
	match := sandboxOrdinal.FindStringSubmatch(sandboxID)
	if len(match) != 2 {
		return core.ScenarioRevision{}, fmt.Errorf("sandbox ID has no three-digit ordinal")
	}
	ordinal, _ := strconv.Atoi(match[1])
	if ordinal < 1 || ordinal > 254 {
		return core.ScenarioRevision{}, fmt.Errorf("sandbox ordinal must be between 1 and 254")
	}
	revisionIdentity := strings.TrimSuffix(sandboxID, match[0])
	digest := sha256.Sum256([]byte(revisionIdentity))
	base := uint32(digest[0])<<8 | uint32(digest[1])
	index := (base + uint32(ordinal)) & 0xffff
	prefix := fmt.Sprintf("10.%d.%d", index>>8, index&0xff)
	content = strings.ReplaceAll(content, instanceCIDRPlaceholder, prefix+".0/24")
	content = strings.ReplaceAll(content, instanceIPPlaceholder, prefix+".10/24")
	var hostErr error
	content = cyberFieldToken.ReplaceAllStringFunc(content, func(token string) string {
		host, ok := instanceHost(token)
		if !ok {
			return token
		}
		if host < 1 || host > 254 {
			hostErr = fmt.Errorf("instance IP host must be between 1 and 254")
			return token
		}
		return fmt.Sprintf("%s.%d/24", prefix, host)
	})
	if hostErr != nil {
		return core.ScenarioRevision{}, hostErr
	}
	if strings.Contains(content, "${CYBERFIELD_") {
		return core.ScenarioRevision{}, fmt.Errorf("topology contains unresolved CYBERFIELD placeholder")
	}
	return core.NewScenarioRevision(revision.ScenarioID, revision.Provider, revision.Source, []byte(content))
}

func ValidateInstanceTemplate(revision core.ScenarioRevision) error {
	content := string(revision.Content())
	if !strings.Contains(content, instanceCIDRPlaceholder) {
		return fmt.Errorf("topology is missing %s placeholder", instanceCIDRPlaceholder)
	}
	for _, token := range cyberFieldToken.FindAllString(content, -1) {
		if token == instanceCIDRPlaceholder || token == instanceIPPlaceholder {
			continue
		}
		if host, ok := instanceHost(token); ok {
			if host < 1 || host > 254 {
				return fmt.Errorf("instance IP host must be between 1 and 254")
			}
			continue
		}
		if token != instanceCIDRPlaceholder && token != instanceIPPlaceholder {
			return fmt.Errorf("topology contains unsupported CyberField placeholder %s", token)
		}
	}
	return nil
}

func instanceHost(token string) (int, bool) {
	match := instanceHostPlaceholder.FindStringSubmatch(token)
	if len(match) != 2 {
		return 0, false
	}
	host, err := strconv.Atoi(match[1])
	return host, err == nil
}
