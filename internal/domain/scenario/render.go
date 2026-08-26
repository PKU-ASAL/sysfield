package scenario

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

const instanceCIDRPlaceholder = "${CYBERFIELD_INSTANCE_CIDR}"
const instanceIPPlaceholder = "${CYBERFIELD_INSTANCE_IP}"

var cyberFieldToken = regexp.MustCompile(`\$\{CYBERFIELD_[A-Za-z0-9_]+\}`)
var instanceIPOrdinalPlaceholder = regexp.MustCompile(`^\$\{CYBERFIELD_INSTANCE_IP_([0-9]{1,3})\}$`)
var instanceHostPlaceholder = regexp.MustCompile(`^\$\{CYBERFIELD_INSTANCE_HOST_([0-9]{1,3})\}$`)

func RenderInstanceRevision(revision ScenarioRevision, subnet netip.Prefix) (ScenarioRevision, error) {
	content := string(revision.Content())
	if !strings.Contains(content, instanceCIDRPlaceholder) {
		return revision, nil
	}
	if !subnet.IsValid() || subnet.Addr().Is6() || subnet.Bits() != 24 {
		return ScenarioRevision{}, fmt.Errorf("instance subnet must be a valid IPv4 /24")
	}
	subnet = subnet.Masked()
	content = strings.ReplaceAll(content, instanceCIDRPlaceholder, subnet.String())
	content = strings.ReplaceAll(content, instanceIPPlaceholder, fmt.Sprintf("%s/24", netip.AddrFrom4([4]byte{subnet.Addr().As4()[0], subnet.Addr().As4()[1], subnet.Addr().As4()[2], 10})))
	var hostErr error
	content = cyberFieldToken.ReplaceAllStringFunc(content, func(token string) string {
		host, includePrefix, ok := instanceHost(token)
		if !ok {
			return token
		}
		if host < 1 || host > 254 {
			hostErr = fmt.Errorf("instance IP host must be between 1 and 254")
			return token
		}
		base := subnet.Addr().As4()
		address := fmt.Sprintf("%d.%d.%d.%d", base[0], base[1], base[2], host)
		if includePrefix {
			return address + "/24"
		}
		return address
	})
	if hostErr != nil {
		return ScenarioRevision{}, hostErr
	}
	if strings.Contains(content, "${CYBERFIELD_") {
		return ScenarioRevision{}, fmt.Errorf("topology contains unresolved CYBERFIELD placeholder")
	}
	return NewScenarioRevision(revision.ScenarioID, revision.Provider, revision.Source, []byte(content))
}

func ValidateInstanceTemplate(revision ScenarioRevision) error {
	content := string(revision.Content())
	if !strings.Contains(content, instanceCIDRPlaceholder) {
		return fmt.Errorf("topology is missing %s placeholder", instanceCIDRPlaceholder)
	}
	for _, token := range cyberFieldToken.FindAllString(content, -1) {
		if token == instanceCIDRPlaceholder || token == instanceIPPlaceholder {
			continue
		}
		if host, _, ok := instanceHost(token); ok {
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

func instanceHost(token string) (host int, includePrefix bool, ok bool) {
	match := instanceIPOrdinalPlaceholder.FindStringSubmatch(token)
	includePrefix = true
	if len(match) != 2 {
		match = instanceHostPlaceholder.FindStringSubmatch(token)
		includePrefix = false
	}
	if len(match) != 2 {
		return 0, false, false
	}
	host, err := strconv.Atoi(match[1])
	return host, includePrefix, err == nil
}
