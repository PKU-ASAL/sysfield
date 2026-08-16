package workflow

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/pku-asal/cyberfield/internal/core"
)

const instanceCIDRPlaceholder = "${CYBERFIELD_INSTANCE_CIDR}"
const instanceIPPlaceholder = "${CYBERFIELD_INSTANCE_IP}"

var cyberFieldToken = regexp.MustCompile(`\$\{CYBERFIELD_[A-Za-z0-9_]+\}`)
var instanceHostPlaceholder = regexp.MustCompile(`^\$\{CYBERFIELD_INSTANCE_IP_([0-9]{1,3})\}$`)

func RenderInstanceRevision(revision core.ScenarioRevision, subnet netip.Prefix) (core.ScenarioRevision, error) {
	content := string(revision.Content())
	if !strings.Contains(content, instanceCIDRPlaceholder) {
		return revision, nil
	}
	if !subnet.IsValid() || subnet.Addr().Is6() || subnet.Bits() != 24 {
		return core.ScenarioRevision{}, fmt.Errorf("instance subnet must be a valid IPv4 /24")
	}
	subnet = subnet.Masked()
	content = strings.ReplaceAll(content, instanceCIDRPlaceholder, subnet.String())
	content = strings.ReplaceAll(content, instanceIPPlaceholder, fmt.Sprintf("%s/24", netip.AddrFrom4([4]byte{subnet.Addr().As4()[0], subnet.Addr().As4()[1], subnet.Addr().As4()[2], 10})))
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
		base := subnet.Addr().As4()
		return fmt.Sprintf("%d.%d.%d.%d/24", base[0], base[1], base[2], host)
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
