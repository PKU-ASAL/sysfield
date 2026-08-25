package ansible

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/initialization"
)

const (
	workPrefix                 = ".cyberfield-ansible-"
	defaultMaxOutput           = 1 << 20
	defaultMaxTimeout          = 30 * time.Minute
	staleWorkGrace             = 5 * time.Minute
	maxBundleEntries           = 4096
	maxBundleFileSize          = int64(64 << 20)
	maxBundleSize              = int64(256 << 20)
	maxOperationTimeoutSeconds = 120
)

var ansibleVersion = regexp.MustCompile(`(?m)^ansible-playbook \[core (\d+)\.(\d+)(?:\.\d+)?\]`)

type Config struct {
	Binary         string
	PluginPath     string
	WorkRoot       string
	SysboxToken    string
	MaxOutputBytes int
	MaxTimeout     time.Duration
}

type HostExecutor struct {
	binary         string
	pluginPath     string
	workRoot       string
	sysboxToken    string
	maxOutputBytes int
	maxTimeout     time.Duration
}

func NewHostExecutor(cfg Config) (*HostExecutor, error) {
	if cfg.Binary == "" {
		return nil, fmt.Errorf("ansible-playbook binary is required")
	}
	binary, err := exec.LookPath(cfg.Binary)
	if err != nil {
		return nil, fmt.Errorf("find ansible-playbook binary: %w", err)
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return nil, fmt.Errorf("resolve ansible-playbook binary: %w", err)
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil {
		return nil, fmt.Errorf("resolve ansible-playbook binary: %w", err)
	}
	if err := validateTrusted(binary, false, true); err != nil {
		return nil, fmt.Errorf("untrusted ansible-playbook binary: %w", err)
	}
	if err := validateTrustedAncestors(binary); err != nil {
		return nil, fmt.Errorf("untrusted ansible-playbook ancestor: %w", err)
	}
	if cfg.PluginPath == "" || !filepath.IsAbs(cfg.PluginPath) {
		return nil, fmt.Errorf("Ansible connection plugin path must be absolute")
	}
	pluginPath, err := canonicalTrustedInput(cfg.PluginPath, true)
	if err != nil {
		return nil, fmt.Errorf("untrusted Ansible connection plugin path: %w", err)
	}
	if cfg.WorkRoot == "" || !filepath.IsAbs(cfg.WorkRoot) {
		return nil, fmt.Errorf("Ansible work root must be absolute")
	}
	if _, err := os.Lstat(cfg.WorkRoot); os.IsNotExist(err) {
		if err := validateNearestExistingAncestor(filepath.Dir(cfg.WorkRoot)); err != nil {
			return nil, fmt.Errorf("untrusted Ansible work root ancestor: %w", err)
		}
		if err := os.MkdirAll(cfg.WorkRoot, 0o700); err != nil {
			return nil, fmt.Errorf("create Ansible work root: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("inspect Ansible work root: %w", err)
	}
	workRoot, err := canonicalTrustedInput(cfg.WorkRoot, true)
	if err != nil {
		return nil, fmt.Errorf("untrusted Ansible work root: %w", err)
	}
	rootInfo, err := os.Stat(workRoot)
	if err != nil || rootInfo.Mode().Perm() != 0o700 {
		return nil, fmt.Errorf("Ansible work root must have mode 0700")
	}
	if cfg.SysboxToken == "" {
		return nil, fmt.Errorf("Sysbox token is required")
	}
	if len(cfg.SysboxToken) > 8192 {
		return nil, fmt.Errorf("Sysbox token exceeds 8192-byte limit")
	}
	if cfg.MaxOutputBytes == 0 {
		cfg.MaxOutputBytes = defaultMaxOutput
	}
	if cfg.MaxOutputBytes < 1024 || cfg.MaxOutputBytes > 16<<20 {
		return nil, fmt.Errorf("Ansible output limit must be between 1024 bytes and 16 MiB")
	}
	if cfg.MaxTimeout == 0 {
		cfg.MaxTimeout = defaultMaxTimeout
	}
	if cfg.MaxTimeout <= 0 || cfg.MaxTimeout > time.Hour {
		return nil, fmt.Errorf("Ansible timeout ceiling must be positive and at most 1 hour")
	}
	e := &HostExecutor{binary: binary, pluginPath: pluginPath, workRoot: workRoot, sysboxToken: cfg.SysboxToken, maxOutputBytes: cfg.MaxOutputBytes, maxTimeout: cfg.MaxTimeout}
	if err := e.cleanupStale(); err != nil {
		return nil, err
	}
	if err := e.checkVersion(); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *HostExecutor) checkVersion() error {
	config, err := os.CreateTemp(e.workRoot, ".cyberfield-version-*.cfg")
	if err != nil {
		return fmt.Errorf("create Ansible version config: %w", err)
	}
	configPath := config.Name()
	defer os.Remove(configPath)
	if _, err := config.WriteString("[defaults]\n"); err != nil {
		_ = config.Close()
		return fmt.Errorf("write Ansible version config: %w", err)
	}
	if err := config.Close(); err != nil {
		return fmt.Errorf("close Ansible version config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.binary, "--version")
	cmd.Env = []string{"HOME=" + e.workRoot, "PATH=" + os.Getenv("PATH"), "ANSIBLE_CONFIG=" + configPath, "ANSIBLE_LOCAL_TEMP=" + e.workRoot, "ANSIBLE_NOCOLOR=1"}
	configureProcessGroup(cmd)
	var output limitedBuffer
	output.limit = 4096
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ansible-playbook version check: %w", err)
	}
	defer killProcessGroup(cmd)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("check ansible-playbook version: %w", err)
	}
	match := ansibleVersion.FindStringSubmatch(output.String())
	if len(match) != 3 || match[1] != "2" {
		return fmt.Errorf("unsupported ansible-core version")
	}
	minor := 0
	for _, digit := range match[2] {
		minor = minor*10 + int(digit-'0')
	}
	if minor != 21 {
		return fmt.Errorf("unsupported ansible-core version %s.%s", match[1], match[2])
	}
	return nil
}

func (e *HostExecutor) Run(ctx context.Context, req initialization.AnsibleRunRequest) (initialization.AnsibleRunResult, error) {
	started := time.Now()
	if err := validateRequest(req); err != nil {
		return initialization.AnsibleRunResult{}, err
	}
	timeout := req.Timeout
	if timeout > e.maxTimeout {
		timeout = e.maxTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dir, err := os.MkdirTemp(e.workRoot, workPrefix)
	if err != nil {
		return initialization.AnsibleRunResult{}, fmt.Errorf("create Ansible execution directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return initialization.AnsibleRunResult{}, fmt.Errorf("secure Ansible execution directory: %w", err)
	}
	defer os.RemoveAll(dir)
	snapshotRoot := filepath.Join(dir, "bundle")
	if err := snapshotBundle(req.BundleDir, snapshotRoot); err != nil {
		return initialization.AnsibleRunResult{}, err
	}
	playbook := filepath.Join(snapshotRoot, filepath.FromSlash(req.Playbook))
	playbookInfo, err := os.Lstat(playbook)
	if err != nil || !playbookInfo.Mode().IsRegular() {
		return initialization.AnsibleRunResult{}, fmt.Errorf("snapshot playbook must be a regular file")
	}

	inventoryPath := filepath.Join(dir, "inventory.json")
	varsPath := filepath.Join(dir, "vars.json")
	configPath := filepath.Join(dir, "ansible.cfg")
	if err := writeJSON0600(inventoryPath, inventory(req)); err != nil {
		return initialization.AnsibleRunResult{}, err
	}
	values := make(map[string]string, len(req.Values))
	redactions := []string{e.sysboxToken}
	for key, value := range req.Values {
		values[key] = string(value)
		if len(value) > 0 {
			redactions = append(redactions, string(value))
		}
	}
	if err := writeJSON0600(varsPath, map[string]any{"cyberfield_values": values}); err != nil {
		return initialization.AnsibleRunResult{}, err
	}
	configuration := "[defaults]\nhost_key_checking = False\nretry_files_enabled = False\ninterpreter_python = auto_silent\nstdout_callback = minimal\n"
	if err := os.WriteFile(configPath, []byte(configuration), 0o600); err != nil {
		return initialization.AnsibleRunResult{}, fmt.Errorf("write Ansible configuration: %w", err)
	}

	argv := []string{"-i", inventoryPath, "--extra-vars", "@" + varsPath, playbook}
	cmd := exec.CommandContext(runCtx, e.binary, argv...)
	cmd.Dir = dir
	configureProcessGroup(cmd)
	env := map[string]string{
		"HOME": dir, "PATH": os.Getenv("PATH"), "ANSIBLE_CONFIG": configPath,
		"ANSIBLE_CONNECTION_PLUGINS": e.pluginPath, "ANSIBLE_LOCAL_TEMP": e.workRoot, "ANSIBLE_NOCOLOR": "1",
		"CYBERFIELD_SYSBOX_TOKEN": e.sysboxToken,
	}
	cmd.Env = sortedEnv(env)
	output, err := newDiagnosticBuffer(e.maxOutputBytes, redactions)
	if err != nil {
		return initialization.AnsibleRunResult{}, err
	}
	cmd.Stdout, cmd.Stderr = &output, &output
	runErr := cmd.Start()
	if runErr == nil {
		runErr = cmd.Wait()
		killProcessGroup(cmd)
	}
	diagnostics := output.Sanitized(redactions, e.maxOutputBytes)
	result := initialization.AnsibleRunResult{ExitCode: -1, Duration: time.Since(started), Diagnostics: diagnostics}
	if runErr == nil {
		result.ExitCode = 0
		return result, nil
	}
	if cause := runCtx.Err(); cause != nil {
		return result, cause
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, nil
	}
	return result, fmt.Errorf("execute ansible-playbook: %w", runErr)
}

func validateRequest(req initialization.AnsibleRunRequest) error {
	if req.BundleDir == "" || !filepath.IsAbs(req.BundleDir) {
		return fmt.Errorf("Bundle directory must be absolute")
	}
	if req.Playbook == "" || filepath.IsAbs(req.Playbook) || filepath.Clean(req.Playbook) != req.Playbook || req.Playbook == ".." || strings.HasPrefix(req.Playbook, ".."+string(filepath.Separator)) {
		return fmt.Errorf("invalid playbook path")
	}
	parsed, err := url.Parse(req.SysboxURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("invalid Sysbox URL")
	}
	if req.Topology == "" || strings.ContainsRune(req.Topology, '\x00') || len(req.Nodes) == 0 || req.Timeout <= 0 {
		return fmt.Errorf("invalid Ansible run request")
	}
	seen := map[string]bool{}
	for _, node := range req.Nodes {
		if node == "" || strings.ContainsRune(node, '\x00') || seen[node] {
			return fmt.Errorf("invalid logical node")
		}
		seen[node] = true
	}
	for key, value := range req.Values {
		if key == "" || strings.ContainsRune(key, '\x00') {
			return fmt.Errorf("invalid generated value key")
		}
		if len(value) > 4096 {
			return fmt.Errorf("generated value %q exceeds 4096-byte limit", key)
		}
	}
	return nil
}

func inventory(req initialization.AnsibleRunRequest) map[string]any {
	hosts := make(map[string]any, len(req.Nodes))
	operationTimeout := int(req.Timeout / time.Second)
	if operationTimeout < 1 {
		operationTimeout = 1
	}
	if operationTimeout > maxOperationTimeoutSeconds {
		operationTimeout = maxOperationTimeoutSeconds
	}
	for _, node := range req.Nodes {
		hosts[node] = map[string]any{
			"ansible_connection": "cyberfield_sysbox", "ansible_command_timeout": operationTimeout,
			"ansible_remote_tmp": "/tmp/.cyberfield-ansible",
			"cyberfield_sysbox_url": req.SysboxURL, "cyberfield_topology": req.Topology, "cyberfield_node": node,
		}
	}
	return map[string]any{"all": map[string]any{"hosts": hosts}}
}

func writeJSON0600(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode Ansible runtime file: %w", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("write Ansible runtime file: %w", err)
	}
	return nil
}

func (e *HostExecutor) cleanupStale() error {
	entries, err := os.ReadDir(e.workRoot)
	if err != nil {
		return fmt.Errorf("scan Ansible work root: %w", err)
	}
	cutoff := time.Now().Add(-(e.maxTimeout + staleWorkGrace))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), workPrefix) {
			path := filepath.Join(e.workRoot, entry.Name())
			info, err := os.Lstat(path)
			if err != nil {
				return fmt.Errorf("inspect stale Ansible path: %w", err)
			}
			// Symlinks with our private prefix are never followed; unlink the entry only.
			if info.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(path); err != nil {
					return fmt.Errorf("remove stale Ansible symlink: %w", err)
				}
				continue
			}
			if !info.IsDir() || !info.ModTime().Before(cutoff) {
				continue
			}
			if err := os.RemoveAll(path); err != nil {
				return fmt.Errorf("remove stale Ansible directory: %w", err)
			}
		}
	}
	return nil
}

func canonicalTrustedInput(path string, directory bool) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("input path is a symbolic link")
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if err := validateTrusted(canonical, directory, false); err != nil {
		return "", err
	}
	if err := validateTrustedAncestors(canonical); err != nil {
		return "", fmt.Errorf("untrusted ancestor: %w", err)
	}
	return canonical, nil
}

func validateTrusted(path string, directory, executable bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if directory && !info.IsDir() {
		return fmt.Errorf("must be a directory")
	}
	if !directory && !info.Mode().IsRegular() {
		return fmt.Errorf("must be a regular file")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("must not be group or world writable")
	}
	if executable && info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("must be executable")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != 0 && stat.Uid != uint32(os.Geteuid())) {
		return fmt.Errorf("must be owned by root or current user")
	}
	return nil
}

func validateTrustedAncestors(path string) error {
	current := filepath.Clean(path)
	var chain []string
	for {
		chain = append(chain, current)
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	for i := len(chain) - 1; i >= 0; i-- {
		info, err := os.Stat(chain[i])
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (stat.Uid != 0 && stat.Uid != uint32(os.Geteuid())) {
			return fmt.Errorf("%q has untrusted owner", chain[i])
		}
		if info.Mode().Perm()&0o022 != 0 {
			stickyRoot := info.IsDir() && info.Mode()&os.ModeSticky != 0 && stat.Uid == 0
			if !stickyRoot {
				return fmt.Errorf("%q is group or world writable", chain[i])
			}
		}
	}
	return nil
}

func validateNearestExistingAncestor(path string) error {
	current := filepath.Clean(path)
	for {
		if _, err := os.Stat(current); err == nil {
			return validateTrustedAncestors(current)
		} else if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return fmt.Errorf("no existing trusted ancestor")
		}
		current = parent
	}
}

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func snapshotBundle(source, destination string) error {
	rootFD, err := syscall.Open(source, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open Bundle source directory: %w", err)
	}
	root := os.NewFile(uintptr(rootFD), source)
	defer root.Close()
	if err := os.Mkdir(destination, 0o700); err != nil {
		return fmt.Errorf("create Bundle snapshot: %w", err)
	}
	err = snapshotDirectory(root, destination, "", &snapshotLimits{})
	if err != nil {
		return fmt.Errorf("snapshot Bundle: %w", err)
	}
	return nil
}

type snapshotLimits struct {
	entries int
	total   int64
}

func snapshotDirectory(source *os.File, destination, relative string, limits *snapshotLimits) error {
	entries, err := source.ReadDir(-1)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
			return fmt.Errorf("unsafe Bundle path")
		}
		rel := name
		if relative != "" {
			rel = filepath.Join(relative, name)
		}
		limits.entries++
		if limits.entries > maxBundleEntries {
			return fmt.Errorf("Bundle exceeds entry limit")
		}
		flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
		if entry.IsDir() {
			flags |= syscall.O_DIRECTORY
		}
		fd, err := syscall.Openat(int(source.Fd()), name, flags, 0)
		if err != nil {
			return fmt.Errorf("open Bundle entry %q: %w", rel, err)
		}
		item := os.NewFile(uintptr(fd), rel)
		info, statErr := item.Stat()
		if statErr != nil {
			item.Close()
			return statErr
		}
		target := filepath.Join(destination, name)
		if info.IsDir() {
			if err := os.Mkdir(target, 0o700); err != nil {
				item.Close()
				return err
			}
			err := snapshotDirectory(item, target, rel, limits)
			item.Close()
			if err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			item.Close()
			return fmt.Errorf("Bundle entry %q must be regular", rel)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Nlink != 1 {
			item.Close()
			return fmt.Errorf("Bundle entry %q is a hardlink", rel)
		}
		if info.Size() < 0 || info.Size() > maxBundleFileSize {
			item.Close()
			return fmt.Errorf("Bundle entry %q exceeds file size limit", rel)
		}
		limits.total += info.Size()
		if limits.total > maxBundleSize {
			item.Close()
			return fmt.Errorf("Bundle exceeds total size limit")
		}
		mode := os.FileMode(0o600)
		if info.Mode().Perm()&0o111 != 0 {
			mode = 0o700
		}
		dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			item.Close()
			return err
		}
		written, copyErr := io.CopyN(dst, item, info.Size())
		closeErr := dst.Close()
		final, finalErr := item.Stat()
		item.Close()
		if copyErr != nil || written != info.Size() {
			return fmt.Errorf("copy Bundle entry %q: %w", rel, copyErr)
		}
		if closeErr != nil {
			return closeErr
		}
		if finalErr != nil || final.Size() != info.Size() || final.ModTime() != info.ModTime() {
			return fmt.Errorf("Bundle entry %q changed", rel)
		}
	}
	return nil
}

func redact(value string, secrets []string) string {
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, secret := range secrets {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[REDACTED]")
		}
	}
	return value
}

func sortedEnv(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for key, value := range values {
		result = append(result, key+"="+value)
	}
	sort.Strings(result)
	return result
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

type diagnosticBuffer struct{ limitedBuffer }

func newDiagnosticBuffer(maxOutput int, secrets []string) (diagnosticBuffer, error) {
	maxSecret := 0
	for _, secret := range secrets {
		if len(secret) > maxSecret {
			maxSecret = len(secret)
		}
	}
	maxInt := int(^uint(0) >> 1)
	if maxOutput < 0 || maxSecret > maxInt-maxOutput {
		return diagnosticBuffer{}, fmt.Errorf("diagnostic buffer size overflow")
	}
	return diagnosticBuffer{limitedBuffer: limitedBuffer{limit: maxOutput + maxSecret}}, nil
}

func (b *diagnosticBuffer) Sanitized(secrets []string, maxOutput int) string {
	value := redact(b.String(), secrets)
	if len(value) > maxOutput {
		value = value[:maxOutput]
	}
	return value
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	original := len(p)
	remaining := b.limit - b.Len()
	if remaining > 0 {
		_, _ = b.Buffer.Write(p[:min(remaining, len(p))])
	}
	return original, nil
}

var _ io.Writer = (*limitedBuffer)(nil)
