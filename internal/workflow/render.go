package workflow

import (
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
	content = strings.ReplaceAll(content, instanceCIDRPlaceholder, fmt.Sprintf("10.200.%d.0/24", ordinal))
	content = strings.ReplaceAll(content, instanceIPPlaceholder, fmt.Sprintf("10.200.%d.10/24", ordinal))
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
		if token != instanceCIDRPlaceholder && token != instanceIPPlaceholder {
			return fmt.Errorf("topology contains unsupported CyberField placeholder %s", token)
		}
	}
	return nil
}
