package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type mount struct {
	Type, Name, Source, Destination string
}

type container struct {
	Config struct {
		Env    []string
		Cmd    []string
		Labels map[string]string
	}
	Mounts          []mount
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP, HostPort string
		}
		Networks map[string]struct{ Gateway string }
	}
}

func main() {
	project := flag.String("project", "cyberfield-prod", "running Compose project")
	output := flag.String("output", "deploy/compose/.env", "private output file")
	force := flag.Bool("force", false, "replace an existing regular output file")
	flag.Parse()
	if err := run(*project, *output, *force); err != nil {
		fmt.Fprintln(os.Stderr, "compose-env:", err)
		os.Exit(1)
	}
	fmt.Printf("compose-env: wrote %s with mode 0600\n", *output)
}

func run(project, output string, force bool) error {
	if project == "" || strings.ContainsAny(project, " \t\r\n") {
		return errors.New("project must be a non-empty Compose project name")
	}
	containers := make(map[string]container)
	containerIDs := make(map[string]string)
	for _, service := range []string{"postgres", "cyberfield-api", "cyberfield-worker", "ingress-agent"} {
		id, err := containerID(project, service)
		if err != nil {
			return err
		}
		containerIDs[service] = id
		containers[service], err = inspectContainer(id)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", service, err)
		}
	}

	workerEnv := environment(containers["cyberfield-worker"].Config.Env)

	// 保留现有 .env 里的手动配置(SYSBOX_HOME、SOURCE_DIRECTORY 等构建期/挂载期变量无法从运行栈读回)
	merged := map[string]string{}
	if raw, err := os.ReadFile(output); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if key, value, ok := strings.Cut(line, "="); ok && key != "" {
				merged[key] = value
			}
		}
	}

	// 只收集运行时派生的值(发布端口、API URL、health URL、deployment ID)
	values := map[string]string{"CYBERFIELD_COMPOSE_PROJECT": project}
	values["CYBERFIELD_DEPLOYMENT_ID"] = containers["cyberfield-api"].Config.Labels["io.cyberfield.deployment"]
	if values["CYBERFIELD_DEPLOYMENT_ID"] == "" {
		var deploymentID [16]byte
		if _, err := rand.Read(deploymentID[:]); err != nil {
			return fmt.Errorf("generate deployment ID: %w", err)
		}
		values["CYBERFIELD_DEPLOYMENT_ID"] = hex.EncodeToString(deploymentID[:])
	}
	values["CYBERFIELD_POSTGRES_HOST_ADDR"], values["CYBERFIELD_POSTGRES_HOST_PORT"] = publishedAddress(containers["postgres"], "5432/tcp")
	values["CYBERFIELD_API_HOST_ADDR"], values["CYBERFIELD_API_PORT"] = publishedAddress(containers["cyberfield-api"], "9880/tcp")
	apiHost := values["CYBERFIELD_API_HOST_ADDR"]
	if apiHost == "0.0.0.0" || apiHost == "::" {
		apiHost = "127.0.0.1"
	}
	values["CYBERFIELD_API_URL"] = "http://" + net.JoinHostPort(apiHost, values["CYBERFIELD_API_PORT"])

	sysboxURL, err := url.Parse(workerEnv["CYBERFIELD_SYSBOX_URL"])
	if err != nil || sysboxURL.Host == "" {
		return errors.New("running Worker has an invalid Sysbox URL")
	}
	hostGateway := firstGateway(containers["cyberfield-worker"])
	if sysboxURL.Hostname() == "host.docker.internal" {
		hostGateway, err = resolveDockerHost(containerIDs["cyberfield-worker"], "host.docker.internal")
		if err != nil {
			return fmt.Errorf("resolve host.docker.internal from Worker: %w", err)
		}
	}
	values["CYBERFIELD_SYSBOX_HEALTH_URL"] = hostHealthURL(sysboxURL, hostGateway)

	for key, value := range values {
		merged[key] = value
	}
	for key, value := range merged {
		if !safeValue(value) {
			return fmt.Errorf("setting %s cannot be represented safely in a Compose env file", key)
		}
	}
	return writeEnvironment(output, merged, force)
}

func containerID(project, service string) (string, error) {
	command := exec.Command("docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=com.docker.compose.service="+service)
	raw, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("query %s container: %w", service, err)
	}
	ids := strings.Fields(string(raw))
	if len(ids) != 1 {
		return "", fmt.Errorf("expected one running %s container, found %d", service, len(ids))
	}
	return ids[0], nil
}

func inspectContainer(id string) (container, error) {
	raw, err := exec.Command("docker", "inspect", id).Output()
	if err != nil {
		return container{}, err
	}
	var result []container
	if err := json.Unmarshal(raw, &result); err != nil || len(result) != 1 {
		return container{}, errors.New("invalid Docker inspect response")
	}
	return result[0], nil
}

func environment(entries []string) map[string]string {
	result := make(map[string]string)
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			result[key] = value
		}
	}
	return result
}

func publishedAddress(value container, port string) (string, string) {
	bindings := value.NetworkSettings.Ports[port]
	if len(bindings) != 1 {
		return "", ""
	}
	return bindings[0].HostIP, bindings[0].HostPort
}

func firstGateway(value container) string {
	for _, network := range value.NetworkSettings.Networks {
		if network.Gateway != "" {
			return network.Gateway
		}
	}
	return ""
}

func resolveDockerHost(containerID, hostname string) (string, error) {
	raw, err := exec.Command("docker", "exec", containerID, "python3", "-c", "import socket,sys; print(socket.gethostbyname(sys.argv[1]))", hostname).Output()
	if err != nil {
		return "", err
	}
	address := strings.TrimSpace(string(raw))
	if net.ParseIP(address) == nil {
		return "", errors.New("container returned an invalid host address")
	}
	return address, nil
}

func hostHealthURL(parsed *url.URL, gateway string) string {
	copy := *parsed
	host := parsed.Hostname()
	if host == "host.docker.internal" && gateway != "" {
		host = gateway
	}
	copy.Host = net.JoinHostPort(host, parsed.Port())
	return copy.String()
}

var safeEnvironmentValue = regexp.MustCompile(`^[A-Za-z0-9_./:@,+%?&=\[\]-]*$`)

func safeValue(value string) bool { return safeEnvironmentValue.MatchString(value) }

func writeEnvironment(path string, values map[string]string, force bool) error {
	if info, err := os.Lstat(path); err == nil {
		if !force {
			return errors.New("output already exists; use -force only after verifying the target")
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to replace non-regular output")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".cyberfield-env-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := fmt.Fprintf(temp, "%s=%s\n", key, values[key]); err != nil {
			temp.Close()
			return err
		}
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err == nil {
		err = directory.Sync()
		directory.Close()
	}
	return err
}
