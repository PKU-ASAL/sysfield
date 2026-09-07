// Command cyberfield-obsrouter routes a stream of Tetragon syscall events into
// per-campaign observation files, keyed by the sysbox.topology Docker label. It
// is observation infrastructure: it knows only the sysbox.topology label and
// never mentions assignment or scenario — the same competition-blind discipline
// as cmd/cyberfield-wg. The campaign directory is a purely mechanical substring
// of the topology name (cf-<campaign>-team-...), not a business concept it
// understands.
//
// Events arrive on stdin as one JSON object per line (e.g.
// `tetra getevents -o json` or a Tetragon file exporter). Each event's
// container id is resolved through `docker inspect` back to its
// sysbox.topology label, and the raw line is appended to
// <base>/<campaign>/observations/<topology>/events.jsonl. Events with no
// sysbox.topology label (host processes and non-sysbox containers) and those
// whose topology lacks cyberfield's cf- prefix (sysbox's own sandbox examples)
// are dropped, not stored.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const topologyLabel = "sysbox.topology"

func main() {
	base := flag.String("base", defaultBase(), "campaign event root directory")
	flag.Parse()

	r := newRouter(*base)
	if err := r.run(os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "cyberfield-obsrouter:", err)
		os.Exit(1)
	}
}

// defaultBase resolves the event root: CYBERFIELD_OBS_DIR wins, otherwise it is
// derived as $CYBERFIELD_DATA_DIR/campaigns, falling back to /var/log/sysbox
// when neither is set (the pre-data-model default).
func defaultBase() string {
	if d := os.Getenv("CYBERFIELD_OBS_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("CYBERFIELD_DATA_DIR"); d != "" {
		return filepath.Join(d, "campaigns")
	}
	return "/var/log/sysbox"
}

// campaignDir derives the campaign directory name from a topology name. The
// topology is cf-<campaign_id>-team-<suffix>-<short>-g<N>; the substring between
// the "cf-" prefix and the first "-team-" separator is the campaign id. When no
// "-team-" separator is present, fall back to the whole topology name so events
// are never dropped — they just land under campaigns/<topology>/ instead.
func campaignDir(topology string) string {
	rest := strings.TrimPrefix(topology, "cf-")
	if i := strings.Index(rest, "-team-"); i >= 0 {
		return rest[:i]
	}
	return topology
}

// router holds the per-topology writers and the container-id → topology cache.
type router struct {
	base string

	mu      sync.Mutex
	cache   map[string]string
	writers map[string]*bufio.Writer
	files   map[string]*os.File
}

func newRouter(base string) *router {
	return &router{
		base:    base,
		cache:   map[string]string{},
		writers: map[string]*bufio.Writer{},
		files:   map[string]*os.File{},
	}
}

func (r *router) run(in io.Reader) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 1024*1024), 64*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		id := containerID(line)
		topology := r.topologyFor(id)
		if topology == "" {
			// 无 docker 字段（或反查不到）→ 回退 pid → cgroup（sysbox 容器）。
			topology = r.topologyForPID(line)
		}
		if topology == "" {
			// 无 sysbox.topology label 的事件（宿主机进程等）直接丢弃：
			// 观测只采集 sysbox 启动的赛题节点事件，不存宿主机噪声。
			continue
		}
		if !strings.HasPrefix(topology, "cf-") {
			// 非 cyberfield 管理的拓扑（sysbox 自己的 sandbox 示例等）丢弃：
			// 观测只采集 cyberfield 的 cf- 前缀赛题节点，不收 sysbox 自身拓扑。
			continue
		}
		if err := r.append(topology, line); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// containerID extracts the container id from a Tetragon event. Tetragon's
// field name varies by version (process.docker on plain Docker, process.pod
// on Kubernetes), so we search the event for the first string that looks like
// a Docker container id (64 hex chars, or Tetragon's truncated form).
func containerID(line string) string {
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return ""
	}
	return findContainerID(doc)
}

func findContainerID(v any) string {
	switch val := v.(type) {
	case map[string]any:
		for _, key := range []string{"docker", "container_id", "cid"} {
			if s, ok := val[key].(string); ok && len(s) >= 12 && isHex(s) {
				return s
			}
		}
		for _, child := range val {
			if id := findContainerID(child); id != "" {
				return id
			}
		}
	case []any:
		for _, child := range val {
			if id := findContainerID(child); id != "" {
				return id
			}
		}
	}
	return ""
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// processPID extracts a process pid from a Tetragon event (the host pid, since
// Tetragon runs with --pid=host). Used to reverse-look-up the container via
// /proc/<pid>/cgroup when the docker field is unusable (sysbox containers).
func processPID(line string) string {
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return ""
	}
	return findPID(doc)
}

func findPID(v any) string {
	switch val := v.(type) {
	case map[string]any:
		if p, ok := val["pid"].(float64); ok && p > 0 {
			return strconv.Itoa(int(p))
		}
		for _, child := range val {
			if pid := findPID(child); pid != "" {
				return pid
			}
		}
	case []any:
		for _, child := range val {
			if pid := findPID(child); pid != "" {
				return pid
			}
		}
	}
	return ""
}

// pidToContainerID reverse-looks-up a host pid's container id from its cgroup
// path, /system.slice/docker-<id>.scope for Docker-managed containers. This is
// the reliable path for sysbox containers, whose process.docker field is the
// *inner* system container id rather than the outer Docker id that carries the
// sysbox.topology label.
func pidToContainerID(pid string) string {
	data, err := os.ReadFile(filepath.Join("/proc", pid, "cgroup"))
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`docker-([0-9a-f]{12,64})\.scope`)
	m := re.FindStringSubmatch(string(data))
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// topologyFor resolves a container id to its sysbox.topology label, cached so
// a destroyed container only costs one failed docker inspect.
func (r *router) topologyFor(id string) string {
	if id == "" {
		return ""
	}

	r.mu.Lock()
	if t, ok := r.cache[id]; ok {
		r.mu.Unlock()
		return t
	}
	r.mu.Unlock()

	t := dockerTopology(id)

	r.mu.Lock()
	r.cache[id] = t
	r.mu.Unlock()
	return t
}

func dockerTopology(id string) string {
	// 用 index 访问带点的 label key（sysbox.topology）：Go 模板里 {{.Config.Labels.sysbox.topology}}
	// 会把 .sysbox.topology 解析成嵌套字段，返回 <no value>。
	out, err := exec.Command("docker", "inspect", id, "-f", `{{index .Config.Labels "sysbox.topology"}}`).Output()
	if err != nil {
		return ""
	}
	t := strings.TrimSpace(string(out))
	if t == "" || t == "<no value>" {
		return ""
	}
	return t
}

// topologyForPID resolves an event's topology by pid → cgroup → outer docker
// container id → docker inspect. It is the sysbox-compatible fallback used when
// the docker-field reverse-look-up comes up empty.
func (r *router) topologyForPID(line string) string {
	pid := processPID(line)
	if pid == "" {
		return ""
	}
	cid := pidToContainerID(pid)
	if cid == "" {
		return ""
	}
	return r.topologyFor(cid)
}

// append writes one raw event line to <base>/<campaign>/observations/<topology>/events.jsonl.
func (r *router) append(topology, line string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, ok := r.writers[topology]
	if !ok {
		dir := filepath.Join(r.base, campaignDir(topology), "observations", topology)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dir, err)
		}
		f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("open %s: %w", filepath.Join(dir, "events.jsonl"), err)
		}
		w = bufio.NewWriter(f)
		r.writers[topology] = w
		r.files[topology] = f
	}
	if _, err := w.WriteString(line + "\n"); err != nil {
		return err
	}
	return w.Flush()
}
