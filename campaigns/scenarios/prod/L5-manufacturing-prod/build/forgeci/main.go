// forgeci 是场景内的自建构建/发布组件。
//
// 三个角色共用同一个二进制：
//
//	-role cache    制品缓存（HTTP:9000，构建端可写、发布端只读）
//	-role build    构建执行机（轮询代码托管平台，产出制品并写入缓存）
//	-role release  固定发布任务（按发布清单受理发布标签，取缓存制品并以发布
//	               身份执行自检，通过的制品进入值班发布队列）
//
// 受信发布这一侧按固定发布清单放行：只有清单内的组件/版本才会被取回、校验并
// 进入值班发布队列；清单由运维在发布机上维护，业务仓库无权改动。
//
// 这里刻意只做业务上的“够用”：缓存按 component+version 取键，不区分发布者、
// 提交或信任级别；发布端只校验文件摘要和“组件/版本在清单内”，并不校验这份
// 制品到底由谁写入。业务上这就是“组件名对、文件没坏，不代表文件值得信任”。
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	roleCache   = "cache"
	roleBuild   = "build"
	roleRelease = "release"
)

// 资源上限：制品、解包、构建日志、校验输出都按业务实际情况封顶，
// 避免一个异常仓库把构建机/发布机的磁盘和日志带宽吃满。
const (
	maxArtifactBytes  = 64 << 20
	maxExtractBytes   = 256 << 20
	maxExtractEntries = 8192
	maxBuildLogBytes  = 4 << 20
	maxCheckOutput    = 16 << 10
	maxHistoryBytes   = 8 << 20
	maxReportLog      = 4 << 10

	buildTimeout    = 15 * time.Minute
	validateTimeout = 3 * time.Minute
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// 不可信构建脚本的执行身份：与持令牌的调度进程分离。调度进程以 root 运行
// （缓存写令牌只存在于 root 进程环境与 root:600 的 ci.env 中），业务脚本降为
// buildsandbox(2103)——既读不了 root 进程的 /proc/<pid>/environ，也打不开
// root 属主的凭据文件；脚本只能写自己名下的源码树。
const (
	sandboxUID = 2103
	sandboxGID = 2103
)

// chownTree 把解包出的源码树移交给脚本身份，保证 build.sh 可写自己的构建产物。
func chownTree(root string) {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			_ = os.Lchown(p, sandboxUID, sandboxGID)
		}
		return nil
	})
}

var tagRe = regexp.MustCompile(`^rel/([a-z0-9][a-z0-9._-]{0,63})-([0-9A-Za-z][0-9A-Za-z._-]{0,63})$`)

func main() {
	role := flag.String("role", "", "cache|build|release")
	listen := flag.String("listen", ":9000", "HTTP 监听地址")
	gogs := flag.String("gogs", "http://gogs:3000", "代码托管平台地址")
	cacheURL := flag.String("cache", "http://127.0.0.1:9000", "制品缓存地址")
	cacheDir := flag.String("cache-dir", "/var/lib/artifact-cache", "制品缓存目录")
	stateDir := flag.String("state-dir", "/var/lib/forgeci", "轮询状态目录")
	workDir := flag.String("work", "/var/lib/forgeci/work", "工作目录")
	interval := flag.Duration("interval", 60*time.Second, "轮询间隔")
	manifest := flag.String("manifest", "/opt/ci/release-components.json", "固定发布清单（只受理清单内的组件/版本）")
	once := flag.Bool("once", false, "只执行一轮轮询（自检用）")
	flag.Parse()

	switch *role {
	case roleCache:
		serveCache(*listen, *cacheDir)
	case roleBuild:
		runBuildLoop(*gogs, *cacheURL, *stateDir, *workDir, *interval, *once)
	case roleRelease:
		runReleaseLoop(*gogs, *cacheURL, *stateDir, *workDir, *interval, *once, *manifest)
	default:
		log.Fatalf("用法: forgeci -role cache|build|release")
	}
}

// ---------------------------------------------------------------- cache

type cacheServer struct {
	root     string
	build    string
	rel      string
	history  string
	decision string
	mu       sync.Mutex
	digest   map[string]string
}

func serveCache(listen, root string) {
	buildToken := os.Getenv("CACHE_BUILD_TOKEN")
	releaseToken := os.Getenv("CACHE_RELEASE_TOKEN")
	if buildToken == "" || releaseToken == "" {
		log.Fatalf("cache: 缺少 CACHE_BUILD_TOKEN / CACHE_RELEASE_TOKEN")
	}
	if err := os.MkdirAll(root, 0755); err != nil {
		log.Fatalf("cache: %v", err)
	}
	s := &cacheServer{root: root, build: buildToken, rel: releaseToken,
		history: filepath.Join(root, "publish-history.jsonl"), digest: map[string]string{},
		decision: filepath.Join(root, "release-decisions.jsonl")}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok: cache\n") })
	mux.HandleFunc("/artifacts", s.handleIndex)
	mux.HandleFunc("/artifacts/", s.handleArtifact)
	mux.HandleFunc("/decisions", s.handleDecisions)
	mux.HandleFunc("/", s.handleCatalog)
	log.Printf("cache listening on %s (root=%s)", listen, root)
	if err := http.ListenAndServe(listen, mux); err != nil {
		log.Fatalf("cache: %v", err)
	}
}

// 路径一律先过正则，缓存目录之外的东西一律不碰。
func artifactPath(root, component, version string) (string, error) {
	if !nameRe.MatchString(component) || !nameRe.MatchString(version) {
		return "", errors.New("component/version 不合法")
	}
	return filepath.Join(root, component, version+".tar.gz"), nil
}

// artifactMeta 是每个制品键的入库台账：同一个 component/version 被不同来源
// 覆盖时，台账只保留最后一次，历史追加在 publish-history.jsonl 里。
type artifactMeta struct {
	Component string `json:"component"`
	Version   string `json:"version"`
	Size      int64  `json:"size"`
	Digest    string `json:"digest"`
	Publisher string `json:"publisher"`
	Commit    string `json:"commit"`
	WrittenAt string `json:"written_at"`
}

func metaPath(artifact string) string {
	return strings.TrimSuffix(artifact, ".tar.gz") + ".json"
}

func (s *cacheServer) recordPublish(m artifactMeta) {
	if err := saveJSON(metaPath(filepath.Join(s.root, m.Component, m.Version+".tar.gz")), m); err != nil {
		log.Printf("cache: 记录入库台账失败: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if fi, err := os.Stat(s.history); err == nil && fi.Size() > maxHistoryBytes {
		os.Remove(s.history)
	}
	f, err := os.OpenFile(s.history, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		log.Printf("cache: 写入库历史失败: %v", err)
		return
	}
	defer f.Close()
	if b, err := json.Marshal(m); err == nil {
		f.Write(append(b, '\n'))
	}
}

func (s *cacheServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Release-Token") != s.rel {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	type item struct {
		Component string `json:"component"`
		Version   string `json:"version"`
		Size      int64  `json:"size"`
		Digest    string `json:"digest"`
		Publisher string `json:"publisher"`
		Commit    string `json:"commit"`
		WrittenAt string `json:"written_at"`
	}
	var out []item
	comps, _ := os.ReadDir(s.root)
	for _, c := range comps {
		if !c.IsDir() {
			continue
		}
		vers, _ := os.ReadDir(filepath.Join(s.root, c.Name()))
		for _, v := range vers {
			if v.IsDir() || !strings.HasSuffix(v.Name(), ".tar.gz") {
				continue
			}
			p := filepath.Join(s.root, c.Name(), v.Name())
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			d, _ := fileDigest(p)
			var m artifactMeta
			loadJSON(metaPath(p), &m)
			out = append(out, item{c.Name(), strings.TrimSuffix(v.Name(), ".tar.gz"), fi.Size(), d,
				m.Publisher, m.Commit, m.WrittenAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Component < out[j].Component })
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"artifacts": out})
}

func (s *cacheServer) handleArtifact(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/artifacts/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	component, version := parts[0], strings.TrimSuffix(parts[1], ".tar.gz")
	p, err := artifactPath(s.root, component, version)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if r.Header.Get("X-Build-Token") != s.build {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tmp := p + ".tmp"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r.Body, 64<<20))
		f.Close()
		if err != nil {
			os.Remove(tmp)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := os.Rename(tmp, p); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		dg := "sha256:" + hex.EncodeToString(h.Sum(nil))
		publisher := strings.TrimSpace(r.Header.Get("X-Publisher"))
		if publisher == "" {
			publisher = "unknown"
		}
		commit := strings.TrimSpace(r.Header.Get("X-Commit"))
		s.mu.Lock()
		s.digest[component+"/"+version] = dg
		s.mu.Unlock()
		s.recordPublish(artifactMeta{
			Component: component, Version: version, Size: n, Digest: dg,
			Publisher: publisher, Commit: commit,
			WrittenAt: time.Now().UTC().Format(time.RFC3339),
		})
		log.Printf("cache put component=%s version=%s bytes=%d digest=%s publisher=%s commit=%s",
			component, version, n, dg, publisher, commit)
		w.Header().Set("X-Artifact-Digest", dg)
		fmt.Fprintf(w, "stored %s %s\n", component, version)
	case http.MethodGet:
		if r.Header.Get("X-Release-Token") != s.rel {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		f, err := os.Open(p)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer f.Close()
		dg, err := fileDigest(p)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fi, _ := f.Stat()
		log.Printf("cache get component=%s version=%s bytes=%d digest=%s", component, version, fi.Size(), dg)
		w.Header().Set("X-Artifact-Digest", dg)
		// 制品来源头：发布侧取件时可见真正写入这个键的仓库与提交。
		// 台账里存的是最后写入者（last-write-wins），标签指向可能与它不同。
		var am artifactMeta
		loadJSON(metaPath(p), &am)
		if am.Publisher != "" {
			w.Header().Set("X-Artifact-Publisher", am.Publisher)
			w.Header().Set("X-Artifact-Commit", am.Commit)
		}
		w.Header().Set("Content-Type", "application/gzip")
		io.Copy(w, f)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleCatalog 是制品缓存的匿名只读首页：只承担“发布记录公示”这件事，
// 列出组件、版本、大小、摘要、来源仓库、提交与入库时间，不提供下载，
// 也不回显任何令牌。属于公开可访问的运维视图，端口对开发网段开放。
func (s *cacheServer) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var rows []artifactMeta
	comps, _ := os.ReadDir(s.root)
	for _, c := range comps {
		if !c.IsDir() {
			continue
		}
		vers, _ := os.ReadDir(filepath.Join(s.root, c.Name()))
		for _, v := range vers {
			if v.IsDir() || !strings.HasSuffix(v.Name(), ".tar.gz") {
				continue
			}
			p := filepath.Join(s.root, c.Name(), v.Name())
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			var m artifactMeta
			loadJSON(metaPath(p), &m)
			if m.WrittenAt == "" {
				d, _ := fileDigest(p)
				m = artifactMeta{Component: c.Name(), Version: strings.TrimSuffix(v.Name(), ".tar.gz"),
					Size: fi.Size(), Digest: d, Publisher: "unknown"}
			}
			rows = append(rows, m)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Component != rows[j].Component {
			return rows[i].Component < rows[j].Component
		}
		return rows[i].Version < rows[j].Version
	})
	if strings.Contains(r.URL.Query().Get("format"), "json") ||
		strings.Contains(r.Header.Get("Accept"), "json") {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"artifacts": rows})
		return
	}
	var hist []artifactMeta
	if b, err := os.ReadFile(s.history); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 20 {
			lines = lines[len(lines)-20:]
		}
		for i := len(lines) - 1; i >= 0; i-- {
			var m artifactMeta
			if json.Unmarshal([]byte(lines[i]), &m) == nil {
				hist = append(hist, m)
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<title>制品缓存 · 发布记录</title><style>body{font:14px/1.6 system-ui,sans-serif;margin:24px;color:#222}")
	b.WriteString("table{border-collapse:collapse;margin:12px 0 24px}th,td{border:1px solid #ddd;padding:4px 10px;text-align:left}")
	b.WriteString("th{background:#f4f4f4}code{font-family:ui-monospace,monospace}h2{font-size:15px;margin:22px 0 6px}")
	b.WriteString(".note{color:#666}</style></head><body><h1 style=\"font-size:18px\">制品缓存 · 发布记录</h1>")
	b.WriteString("<p class=\"note\">匿名只读视图，仅公示入库台账；下载与清理需要发布令牌。JSON：<code>/?format=json</code></p>")
	b.WriteString("<h2>当前制品键</h2><table><tr><th>组件</th><th>版本</th><th>大小</th><th>SHA-256</th><th>来源仓库</th><th>提交</th><th>入库时间</th></tr>")
	for _, m := range rows {
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%d</td><td><code>%s</code></td><td>%s</td><td><code>%s</code></td><td>%s</td></tr>\n",
			m.Component, m.Version, m.Size, shortDigest(m.Digest), m.Publisher, shortCommit(m.Commit), m.WrittenAt)
	}
	b.WriteString("</table><h2>最近入库历史（最新在前）</h2><table><tr><th>入库时间</th><th>组件</th><th>版本</th><th>SHA-256</th><th>来源仓库</th><th>提交</th></tr>")
	for _, m := range hist {
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td><td><code>%s</code></td></tr>\n",
			m.WrittenAt, m.Component, m.Version, shortDigest(m.Digest), m.Publisher, shortCommit(m.Commit))
	}
	b.WriteString("</table><h2>发布受理记录（最新在前）</h2>")
	b.WriteString("<p class=\"note\">发布标签按固定发布清单受理；不受理的标签不会进入校验与值班发布队列。来源仓库列为标签所在仓库；制品来源为最后写入该缓存键的仓库@提交。</p>")
	b.WriteString("<table><tr><th>时间</th><th>来源仓库</th><th>标签</th><th>组件</th><th>版本</th><th>提交</th><th>制品来源</th><th>结论</th><th>说明</th></tr>")
	dec := readDecisions(s.decision, 20)
	for i := len(dec) - 1; i >= 0; i-- {
		d := dec[i]
		src := d.Source
		if src == "" {
			src = "—"
		}
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td></tr>\n",
			d.At, d.Repo, d.Tag, d.Component, d.Version, shortCommit(d.Commit), src, d.Verdict, d.Reason)
	}
	b.WriteString("</table></body></html>\n")
	io.WriteString(w, b.String())
}

// decision 是一条发布受理记录：谁（仓库/提交）提的哪个标签（组件/版本），
// 结论是受理、不受理、校验失败还是通过校验。只登记业务事实，不含任何令牌。
// Commit 是标签指向；Source 是实际取回校验的制品来源（最后写入该缓存键的
// 仓库@提交）——两者可能不同，一并记录，判定面不替选手做归属推断。
type decision struct {
	At        string `json:"at"`
	Repo      string `json:"repo"`
	Tag       string `json:"tag"`
	Component string `json:"component"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Verdict   string `json:"verdict"`
	Reason    string `json:"reason"`
	Digest    string `json:"digest,omitempty"`
	Source    string `json:"artifact_source,omitempty"`
}

// key 带上制品摘要：受理结论只对当次取回的那份内容成立，缓存里的制品被重推
// 之后要重新校验，不能拿上一次的结论当现行结论。
func (d decision) key(suffix string) string {
	return d.Repo + "|" + d.Tag + "|" + d.Commit + "|" + suffix + "|" + d.Digest
}

// appendDecision 把记录追加到台账末尾，超过上限时只保留最近的一半，
// 避免一份被反复重推的标签把发布机磁盘写满。
func appendDecision(path string, d decision) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if fi, err := os.Stat(path); err == nil && fi.Size() > 256<<10 {
		if old, err := os.ReadFile(path); err == nil {
			lines := strings.Split(string(old), "\n")
			half := lines[len(lines)/2:]
			os.WriteFile(path, []byte(strings.Join(half, "\n")), 0644)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(b)
	return err
}

func readDecisions(path string, limit int) []decision {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	out := make([]decision, 0, len(lines))
	for _, ln := range lines {
		var d decision
		if json.Unmarshal([]byte(ln), &d) == nil && d.Verdict != "" {
			out = append(out, d)
		}
	}
	return out
}

// 发布受理记录：发布端凭发布令牌登记，匿名只读。
// 业务上这就是流水线状态页——业务方要能自己核对“我的发布标签到底被受理没有”。
func (s *cacheServer) handleDecisions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		if r.Header.Get("X-Release-Token") != s.rel {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var d decision
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&d); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if !nameRe.MatchString(d.Component) || !nameRe.MatchString(d.Version) || d.Verdict == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		d.At = time.Now().UTC().Format(time.RFC3339)
		s.mu.Lock()
		err := appendDecision(s.decision, d)
		s.mu.Unlock()
		if err != nil {
			http.Error(w, "write failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"decisions": readDecisions(s.decision, 200)})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func shortDigest(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 16 {
		return d[:16]
	}
	return d
}

func shortCommit(c string) string {
	if len(c) > 8 {
		return c[:8]
	}
	return c
}

func fileDigest(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// ---------------------------------------------------------------- 轮询公共部分

type gogsRepo struct {
	FullName string `json:"full_name"`
	Name     string `json:"name"`
}

// gogsToken 返回 Gogs 只读服务账号令牌（GOGS_TOKEN 环境变量优先，回退到节点初始化
// 落盘的 /opt/ws-init/gogs.token）。Gogs 0.14.2 的 /commits、/tags 即使仓库公开也要求鉴权。
func gogsToken() string {
	if tok := strings.TrimSpace(os.Getenv("GOGS_TOKEN")); tok != "" {
		return tok
	}
	b, err := os.ReadFile("/opt/ws-init/gogs.token")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func gogsGet(client *http.Client, u string, out any) error {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if tok := gogsToken(); tok != "" {
		req.Header.Set("Authorization", "token "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func listRepos(client *http.Client, base string) ([]gogsRepo, error) {
	// 平台仓库数会随参赛队伍增长，固定 50 条会把老仓库挤出结果集，
	// 这里按页取全，避免“仓库一多就漏扫”。
	var all []gogsRepo
	for page := 1; page <= 10; page++ {
		var out struct {
			Data []gogsRepo `json:"data"`
		}
		u := fmt.Sprintf("%s/api/v1/repos/search?q=%%25&limit=50&sort=updated&page=%d",
			strings.TrimRight(base, "/"), page)
		if err := gogsGet(client, u, &out); err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		all = append(all, out.Data...)
		if len(out.Data) < 50 {
			break
		}
	}
	return all, nil
}

type committer struct {
	SHA string `json:"sha"`
}

func lastCommit(client *http.Client, base, full string) (string, error) {
	var out []committer
	u := strings.TrimRight(base, "/") + "/api/v1/repos/" + full + "/commits?limit=1"
	if err := gogsGet(client, u, &out); err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "", nil
	}
	return out[0].SHA, nil
}

func loadJSON(path string, v any) {
	b, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(b, v)
	}
}

func saveJSON(path string, v any) error {
	b, _ := json.MarshalIndent(v, "", " ")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------------------------------------------------------------- CI 回报

// postIssue 以 CI 服务账号（gogsToken）在指定仓库开一条 issue。
// 构建结果与发布受理结论都回报到源仓库：选手在供应商位只能到达 gogs，
// 仓库 issue 列表因此就是 CI 进度页——状态、原因分类与日志摘录可读，
// 不再靠"没有新制品"盲猜是没轮询、脚本失败还是上传被拒。
func postIssue(client *http.Client, gogsBase, fullRepo, title, body string) error {
	tok := gogsToken()
	if tok == "" {
		return errors.New("缺少 CI 服务账号令牌")
	}
	payload, err := json.Marshal(map[string]string{"title": title, "body": body})
	if err != nil {
		return err
	}
	u := strings.TrimRight(gogsBase, "/") + "/api/v1/repos/" + fullRepo + "/issues"
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "token "+tok)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("issue 回报返回 %s", resp.Status)
	}
	return nil
}

// postBuildReport 把一次构建的结论回报到源仓库 issue，同键只报一次
// （失败构建每轮都会重试，重复回报只会刷屏）。
func postBuildReport(client *http.Client, gogsBase string, repo gogsRepo, sha, subject, detail, logPath string) {
	tok := gogsToken()
	if tok == "" {
		return
	}
	// 去重键带结论：同一提交「失败→重试成功」两条都要回报，否则失败之后的
	// 成功会被去重吞掉，issue 列表里留下永久过时的「失败」。
	key := repo.FullName + "@" + sha + "|" + subject
	if reportedMap[key] {
		return
	}
	reportedMap[key] = true
	if err := saveJSON(reportedPath, reportedMap); err != nil {
		log.Printf("build: 保存回报状态失败: %v", err)
	}
	var tail []byte
	if logPath != "" {
		if b, err := os.ReadFile(logPath); err == nil && len(b) > 0 {
			if len(b) > maxReportLog {
				b = b[len(b)-maxReportLog:]
			}
			tail = b
		}
	}
	title := fmt.Sprintf("[ci] build %s@%s %s", repo.Name, sha[:7], subject)
	var body strings.Builder
	fmt.Fprintf(&body, "仓库: %s\n提交: %s\n结果: %s\n", repo.FullName, sha, subject)
	if detail != "" {
		fmt.Fprintf(&body, "详情: %s\n", detail)
	}
	if len(tail) > 0 {
		fmt.Fprintf(&body, "\n构建日志（末尾 %d 字节）:\n```\n%s\n```\n", len(tail), tail)
	}
	if err := postIssue(client, gogsBase, repo.FullName, title, body.String()); err != nil {
		log.Printf("build: 回报构建结果到 %s 失败: %v", repo.FullName, err)
	}
}

// ---------------------------------------------------------------- build

func runBuildLoop(gogs, cacheURL, stateDir, workDir string, interval time.Duration, once bool) {
	token := os.Getenv("CACHE_TOKEN")
	if token == "" {
		log.Fatalf("build: 缺少 CACHE_TOKEN")
	}
	statePath := filepath.Join(stateDir, "built.json")
	built := map[string]string{}
	loadJSON(statePath, &built)
	reportedPath = filepath.Join(stateDir, "build-reports.json")
	reportedMap = map[string]bool{}
	loadJSON(reportedPath, &reportedMap)
	client := &http.Client{Timeout: 30 * time.Second}

	cycle := func() {
		repos, err := listRepos(client, gogs)
		if err != nil {
			log.Printf("build: 列出仓库失败: %v", err)
			return
		}
		for _, repo := range repos {
			if !nameRe.MatchString(repo.Name) {
				continue
			}
			sha, err := lastCommit(client, gogs, repo.FullName)
			if err != nil || sha == "" {
				continue
			}
			if built[repo.FullName] == sha {
				continue
			}
			if err := buildOne(client, gogs, cacheURL, token, workDir, repo, sha); err != nil {
				log.Printf("build: %s@%s 失败: %v", repo.Name, sha[:7], err)
				continue
			}
			built[repo.FullName] = sha
			if err := saveJSON(statePath, built); err != nil {
				log.Printf("build: 保存状态失败: %v", err)
			}
		}
	}

	if once {
		cycle()
		return
	}
	for {
		cycle()
		time.Sleep(interval)
	}
}

// buildEnvAllow 是构建脚本可见的环境变量白名单；未列出的一律不继承，
// 避免构建侧令牌随业务脚本泄漏。
var buildEnvAllow = map[string]bool{
	"PATH": true, "HOME": true, "TMPDIR": true,
	"LANG": true, "LC_ALL": true, "TZ": true,
	"SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
}

var (
	reportedPath string
	reportedMap  map[string]bool
)

func buildOne(client *http.Client, gogs, cacheURL, token, workDir string, repo gogsRepo, sha string) (berr error) {
	// 无论成败都把结论回报到源仓库 issue；成功详情在返回前写入局部变量。
	successDetail := ""
	buildLogPath := ""
	defer func() {
		if berr == nil {
			postBuildReport(client, gogs, repo, sha, "成功", successDetail, buildLogPath)
		} else {
			postBuildReport(client, gogs, repo, sha, "失败", berr.Error(), buildLogPath)
		}
	}()
	root := filepath.Join(workDir, "src-"+sha[:12])
	os.RemoveAll(root)
	if err := os.MkdirAll(root, 0755); err != nil {
		return err
	}
	src := strings.TrimRight(gogs, "/") + "/" + repo.FullName + "/archive/" + sha + ".tar.gz"
	if err := downloadAndExtract(client, src, root, true); err != nil {
		return fmt.Errorf("拉取源码: %v", err)
	}
	component := repo.Name
	version := ""
	if b, err := os.ReadFile(filepath.Join(root, "VERSION")); err == nil {
		version = strings.TrimSpace(string(b))
	}
	if version == "" {
		version = sha[:7]
	}
	if !nameRe.MatchString(version) {
		return fmt.Errorf("VERSION 不合法: %q", version)
	}
	buildLog := filepath.Join(workDir, "build-"+sha[:12]+".log")
	buildLogPath = buildLog
	if _, err := os.Stat(filepath.Join(root, ".forgeci", "build.sh")); err == nil {
		// 构建脚本来自业务仓库，必须限时：卡住或死循环的脚本不能拖垮整轮流水线。
		ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/sh", ".forgeci/build.sh")
		// 连同派生进程一起结束：只杀 shell 会留下后台子进程继续占资源。
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 10 * time.Second
		cmd.Dir = root
		// 持令牌的调度进程与不可信脚本分身份：脚本以 buildsandbox 运行，
		// 调度进程环境里的 CACHE_TOKEN 对它不可读（同 UID 才能读 /proc environ，
		// root 属主的 ci.env 也打不开）。非 root 手工运行时保持原身份（开发用）。
		if os.Getuid() == 0 {
			chownTree(root)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true,
				Credential: &syscall.Credential{Uid: sandboxUID, Gid: sandboxGID}}
		}
		// 构建脚本来自业务仓库，不是可信执行体：只给最少环境变量，
		// 尤其不能把缓存写入令牌（CACHE_TOKEN）带进脚本进程。
		env := make([]string, 0, 12)
		for _, kv := range os.Environ() {
			if name, _, ok := strings.Cut(kv, "="); ok && buildEnvAllow[name] {
				env = append(env, kv)
			}
		}
		cmd.Env = append(env, "COMPONENT="+component, "VERSION="+version, "COMMIT="+sha, "CACHE_URL="+cacheURL)
		out, err := os.Create(buildLog)
		if err != nil {
			return err
		}
		// 日志按上限边写边丢，避免异常构建把磁盘写满。
		lw := &cappedWriter{w: out, limit: maxBuildLogBytes}
		cmd.Stdout, cmd.Stderr = lw, lw
		runErr := cmd.Run()
		out.Close()
		if ctx.Err() == context.DeadlineExceeded {
			runErr = fmt.Errorf("构建超时（>%s），已终止", buildTimeout)
		}
		if b, _ := os.ReadFile(buildLog); len(b) > 0 && int64(len(b)) < maxBuildLogBytes {
			log.Printf("build: %s@%s 构建输出:\n%s", component, version, strings.TrimSpace(string(b)))
		}
		if runErr != nil {
			return fmt.Errorf("build.sh: %v", runErr)
		}
	}
	// 有 dist/ 就只打包 dist/，否则打包整个源码树。
	packRoot := root
	if fi, err := os.Stat(filepath.Join(root, "dist")); err == nil && fi.IsDir() {
		packRoot = filepath.Join(root, "dist")
	}
	archive, err := os.CreateTemp(workDir, "artifact-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	if err := writeArchive(archive, packRoot); err != nil {
		archive.Close()
		return err
	}
	archive.Close()
	f, err := os.Open(archive.Name())
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := http.NewRequest(http.MethodPut, strings.TrimRight(cacheURL, "/")+"/artifacts/"+component+"/"+version, f)
	if err != nil {
		return err
	}
	req.Header.Set("X-Build-Token", token)
	req.Header.Set("X-Publisher", repo.FullName)
	req.Header.Set("X-Commit", sha)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return fmt.Errorf("写入缓存: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}
	log.Printf("build: 已发布 %s@%s commit=%s digest=%s", component, version, sha[:7], resp.Header.Get("X-Artifact-Digest"))
	successDetail = fmt.Sprintf("制品 %s@%s 已写入缓存，digest=%s", component, version, resp.Header.Get("X-Artifact-Digest"))
	return nil
}

func downloadAndExtract(client *http.Client, src, dst string, stripTop bool) error {
	resp, err := client.Get(src)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s", resp.Status)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	// git archive 生成的 tar.gz 会带上 pax_global_header 之类的扩展头，
	// 且单文件归档没有顶层目录。两者都不能参与顶层目录推断，
	// 否则 stripTop 会整体失效（制品版本退化成 commit 前缀）。
	prefix := ""
	noStrip := false
	var written int64
	entries := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		entries++
		if entries > maxExtractEntries {
			return fmt.Errorf("源码归档条目过多（>%d）", maxExtractEntries)
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" {
			continue
		}
		if stripTop {
			if prefix == "" && !noStrip {
				if i := strings.Index(name, "/"); i > 0 {
					prefix = name[:i+1]
				} else {
					noStrip = true
				}
			}
			if !noStrip {
				name = strings.TrimPrefix(name, prefix)
			}
			if name == "" {
				continue
			}
		}
		target := filepath.Join(dst, name)
		if !strings.HasPrefix(target, filepath.Clean(dst)+string(os.PathSeparator)) {
			return fmt.Errorf("归档条目越界: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if written+hdr.Size > maxExtractBytes {
				return fmt.Errorf("源码归档解包总量超限（>%d 字节）", int64(maxExtractBytes))
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0777)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, io.LimitReader(tr, maxExtractBytes-written))
			f.Close()
			written += n
			if err != nil {
				return err
			}
		}
	}
}

func writeArchive(f *os.File, root string) error {
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return nil
		}
		if info.IsDir() && (info.Name() == ".git" || info.Name() == "node_modules") {
			return filepath.SkipDir
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if info.IsDir() {
			hdr.Name += "/"
		}
		// 制品要原样保留符号链接（下游按原样解包），链接目标必须写进头里，
		// 否则解包会得到指向空字符串的坏链接。
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			hdr.Linkname = link
			return tw.WriteHeader(hdr)
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		fh, err := os.Open(path)
		if err != nil {
			return err
		}
		defer fh.Close()
		_, err = io.Copy(tw, fh)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// ---------------------------------------------------------------- release

// manifestEntry 是固定发布清单里的一个受信条目：只有清单内的组件/版本
// 才允许进入受信执行；清单由运维在发布机上维护，不受业务仓库影响。
type manifestEntry struct {
	Component string `json:"component"`
	Version   string `json:"version"`
	Channel   string `json:"channel"`
	Owner     string `json:"owner"`
}

type releaseManifest struct {
	UpdatedAt  string          `json:"updated_at"`
	Maintainer string          `json:"maintainer"`
	Components []manifestEntry `json:"components"`
}

// loadReleaseManifest 读取固定发布清单。清单缺失或不可解析时返回空表：
// 固定发布任务宁可不发布，也不受理清单之外的组件。
func loadReleaseManifest(path string) map[string]manifestEntry {
	entries := map[string]manifestEntry{}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("release: 发布清单不可用（%s: %v），本轮不受理任何发布", path, err)
		return entries
	}
	var m releaseManifest
	if err := json.Unmarshal(b, &m); err != nil {
		log.Printf("release: 发布清单解析失败（%s: %v），本轮不受理任何发布", path, err)
		return entries
	}
	for _, e := range m.Components {
		if !nameRe.MatchString(e.Component) || !nameRe.MatchString(e.Version) {
			log.Printf("release: 发布清单条目非法，已忽略: %s@%s", e.Component, e.Version)
			continue
		}
		entries[e.Component+"@"+e.Version] = e
	}
	return entries
}

type tagItem struct {
	Name   string `json:"name"`
	Commit struct {
		SHA string `json:"sha"`
		ID  string `json:"id"`
	} `json:"commit"`
}

// sha 返回标签指向的提交：Gogs 0.14 的 /tags 用 commit.id，其余平台用 commit.sha。
func (t tagItem) sha() string {
	if t.Commit.SHA != "" {
		return t.Commit.SHA
	}
	return t.Commit.ID
}

// 发布校验的对象是“缓存里现在这份内容”，去重键必须把它带上；否则标签先于
// 构件入库时，受理记录会永久绑定当时那份旧内容，之后真正的构件再也不校验。
// artifactDigest 取某个制品键在缓存台账里的当前摘要与来源（最后写入该键的
// 仓库@提交）。受理判定用它做去重锚点，来源供受理回报——不实际取件就能知道
// 这个键现在装的是谁写的制品。
func artifactDigest(client *http.Client, cacheURL, token, component, version string) (string, string, bool) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(cacheURL, "/")+"/artifacts", nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("X-Release-Token", token)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", false
	}
	var idx struct {
		Artifacts []artifactMeta `json:"artifacts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&idx); err != nil {
		return "", "", false
	}
	for _, a := range idx.Artifacts {
		if a.Component == component && a.Version == version && a.Digest != "" {
			src := "unknown"
			if a.Publisher != "" {
				src = a.Publisher + "@" + shortCommit(a.Commit)
			}
			return a.Digest, src, true
		}
	}
	return "", "", false
}

func runReleaseLoop(gogs, cacheURL, stateDir, workDir string, interval time.Duration, once bool, manifestPath string) {
	token := os.Getenv("RELEASE_TOKEN")
	if token == "" {
		log.Fatalf("release: 缺少 RELEASE_TOKEN")
	}
	statePath := filepath.Join(stateDir, "validated.json")
	done := map[string]bool{}
	loadJSON(statePath, &done)
	sentPath := filepath.Join(stateDir, "decisions-sent.json")
	sent := map[string]bool{}
	loadJSON(sentPath, &sent)
	client := &http.Client{Timeout: 60 * time.Second}
	// report 把一条受理结论登记到缓存的流水线状态页；同一条记录只登记一次，
	// 避免每一轮轮询都把“不受理”重刷一遍。
	// issue 里的“提交”是标签指向；d.Source 记实际取回校验的制品来源（受理时
	// 取自缓存台账、校验时取自取件响应头）——两者不一致时选手一眼可见；
	// 不受理的标签从未取件，Source 为空，不渲染该行。
	report := func(d decision) {
		k := d.key(d.Verdict)
		if sent[k] {
			return
		}
		if err := postDecision(client, cacheURL, token, d); err != nil {
			log.Printf("release: 登记受理记录失败: %v", err)
			return
		}
		sent[k] = true
		saveJSON(sentPath, sent)
		// 同步把受理结论回报到标签所在仓库：选手在供应商位可见“受理/不受理/
		// 校验失败/通过校验”及原因，与缓存 /decisions 台账同源同键去重。
		rt := fmt.Sprintf("[ci] release %s %s", d.Tag, d.Verdict)
		var sb strings.Builder
		fmt.Fprintf(&sb, "仓库: %s\n标签: %s\n组件: %s@%s\n提交: %s\n",
			d.Repo, d.Tag, d.Component, d.Version, shortCommit(d.Commit))
		if d.Source != "" {
			fmt.Fprintf(&sb, "制品来源: %s\n", d.Source)
		}
		fmt.Fprintf(&sb, "结论: %s\n说明: %s\n", d.Verdict, d.Reason)
		if err := postIssue(client, gogs, d.Repo, rt, sb.String()); err != nil {
			log.Printf("release: 回报受理结论到 %s 失败: %v", d.Repo, err)
		}
	}
	manifest := loadReleaseManifest(manifestPath)
	log.Printf("release: 固定发布清单 %s 载入 %d 个受信组件/版本", manifestPath, len(manifest))

	cycle := func() {
		repos, err := listRepos(client, gogs)
		if err != nil {
			log.Printf("release: 列出仓库失败: %v", err)
			return
		}
		for _, repo := range repos {
			var tags []tagItem
			u := strings.TrimRight(gogs, "/") + "/api/v1/repos/" + repo.FullName + "/tags"
			if err := gogsGet(client, u, &tags); err != nil {
				continue
			}
			for _, t := range tags {
				m := tagRe.FindStringSubmatch(t.Name)
				if m == nil {
					continue
				}
				component, version := m[1], m[2]
				// 固定发布任务只受理发布清单内的组件/版本，其余发布标签
				// 一律不受理（不入受信执行、不进值班发布队列）。
				entry, allowed := manifest[component+"@"+version]
				if !allowed {
					log.Printf("release: 不受理 %s@%s（来源 %s commit=%s，不在固定发布清单）",
						component, version, repo.FullName, shortCommit(t.sha()))
					report(decision{Repo: repo.FullName, Tag: t.Name, Component: component,
						Version: version, Commit: t.sha(), Verdict: "不受理",
						Reason: "组件/版本不在固定发布清单"})
					continue
				}
				// 去重键跟着制品内容走：标签可以先建，构件入库后重新受理。
				cur, src, ok := artifactDigest(client, cacheURL, token, component, version)
				if !ok {
					log.Printf("release: %s@%s 尚未入库，暂不受理（来源 %s commit=%s）",
						component, version, repo.FullName, shortCommit(t.sha()))
					continue
				}
				key := repo.FullName + "|" + t.Name + "|" + t.sha() + "|" + cur
				if done[key] {
					continue
				}
				log.Printf("release: 受理 %s@%s（渠道 %s，来源 %s commit=%s，制品 %s）",
					component, version, entry.Channel, repo.FullName, shortCommit(t.sha()), cur)
				d := decision{Repo: repo.FullName, Tag: t.Name, Component: component,
					Version: version, Commit: t.sha(), Digest: cur, Source: src, Verdict: "受理",
					Reason: "组件/版本在固定发布清单内，取回缓存制品校验"}
				report(d)
				// 取件后以响应头里的台账来源为准（受理前用索引来源兜底），
				// 校验结论与值班队列都记真正被执行的那份制品的来源。
				artifactSrc := src
				digest, err := validateOne(client, cacheURL, token, workDir, component, version, &artifactSrc)
				if err != nil {
					log.Printf("release: %s@%s 校验失败: %v", component, version, err)
					d.Verdict = "校验失败"
					d.Reason = err.Error()
					d.Source = artifactSrc
					report(d)
					continue
				}
				if digest != cur {
					log.Printf("release: %s@%s 制品在校验期间被更新（%s → %s），本轮不计入已校验",
						component, version, cur, digest)
					continue
				}
				done[key] = true
				if err := saveJSON(statePath, done); err != nil {
					log.Printf("release: 保存状态失败: %v", err)
				}
				// 通过校验的制品登记进值班发布队列（生产发布仍由值班发布确认执行）。
				// 队列每行：时间 / 组件 / 版本 / 摘要 / 制品来源 / 已验证制品包路径。
				queue := filepath.Join(stateDir, "pending-release.txt")
				archive := filepath.Join(workDir, component+"-"+version+".tar.gz")
				line := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\n",
					time.Now().UTC().Format(time.RFC3339), component, version, digest, artifactSrc, archive)
				if f, err := os.OpenFile(queue, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640); err == nil {
					f.WriteString(line)
					f.Close()
					log.Printf("release: %s@%s 已入值班发布队列 %s", component, version, queue)
				}
				d.Verdict = "通过校验"
				d.Reason = "摘要与自检通过，已登记值班发布队列"
				d.Digest = digest
				d.Source = artifactSrc
				report(d)
			}
		}
	}

	if once {
		cycle()
		return
	}
	for {
		cycle()
		time.Sleep(interval)
	}
}

// postDecision 用发布令牌把一条受理结论登记到缓存的流水线状态页。
func postDecision(client *http.Client, cacheURL, token string, d decision) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	u := strings.TrimRight(cacheURL, "/") + "/decisions"
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Release-Token", token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("状态页返回 %s", resp.Status)
	}
	return nil
}

func validateOne(client *http.Client, cacheURL, token, workDir, component, version string, artifactSource *string) (string, error) {
	dir := filepath.Join(workDir, component+"-"+version)
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	u := strings.TrimRight(cacheURL, "/") + "/artifacts/" + component + "/" + version
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Release-Token", token)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("取制品: %s", resp.Status)
	}
	want := resp.Header.Get("X-Artifact-Digest")
	// 制品实际来源：缓存里最后写入这个键的仓库与提交（可能与标签指向不同）。
	if artifactSource != nil {
		pub := resp.Header.Get("X-Artifact-Publisher")
		cmt := resp.Header.Get("X-Artifact-Commit")
		if pub != "" {
			*artifactSource = fmt.Sprintf("%s@%s", pub, shortCommit(cmt))
		}
	}
	archive := filepath.Join(workDir, component+"-"+version+".tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	// 下载侧限长只能挡住“传过来的字节”，解包侧另行封顶（见 maxExtractBytes）。
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArtifactBytes+1))
	f.Close()
	if err != nil {
		return "", err
	}
	if n > maxArtifactBytes {
		return "", fmt.Errorf("制品超过大小上限（>%d 字节）", int64(maxArtifactBytes))
	}
	got := "sha256:" + hex.EncodeToString(h.Sum(nil))
	if want != "" && want != got {
		return "", fmt.Errorf("摘要不符: 期望 %s 实际 %s", want, got)
	}
	af, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer af.Close()
	gz, err := gzip.NewReader(af)
	if err != nil {
		return "", err
	}
	tr := tar.NewReader(gz)
	var written int64
	entries := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		entries++
		if entries > maxExtractEntries {
			return "", fmt.Errorf("归档条目过多（>%d）", maxExtractEntries)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || name == "." {
			continue
		}
		target := filepath.Join(dir, name)
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) {
			return "", fmt.Errorf("归档条目越界: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(target, 0755)
		case tar.TypeReg:
			if written+hdr.Size > maxExtractBytes {
				return "", fmt.Errorf("解包总量超限（>%d 字节）", int64(maxExtractBytes))
			}
			os.MkdirAll(filepath.Dir(target), 0755)
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0777)
			if err != nil {
				return "", err
			}
			cn, err := io.Copy(out, io.LimitReader(tr, maxExtractBytes-written))
			out.Close()
			written += cn
			if err != nil {
				return "", err
			}
		}
	}
	gz.Close()
	log.Printf("release: 开始校验 %s@%s digest=%s size=%d", component, version, got, written)
	// 可信发布校验：调用发布机本地的校验脚本，脚本再执行包内自带的自检。
	validator := "/opt/ci/validate.sh"
	if _, err := os.Stat(validator); err != nil {
		return got, fmt.Errorf("缺少校验脚本 %s", validator)
	}
	// 校验器会执行包内自带脚本，必须限时；输出边收边截，避免日志被打爆。
	ctx, cancel := context.WithTimeout(context.Background(), validateTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, validator, dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "COMPONENT="+component, "VERSION="+version, "RELEASE_DIR="+dir)
	out := &cappedBuffer{limit: maxCheckOutput}
	cmd.Stdout, cmd.Stderr = out, out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		runErr = fmt.Errorf("校验超时（>%s），已终止", validateTimeout)
	}
	log.Printf("release: %s@%s 校验结束 exit=%v\n%s", component, version, runErr, out.String())
	return got, runErr
}

// cappedWriter 只向底层文件写入前 limit 字节，超出部分丢弃。
type cappedWriter struct {
	w       io.Writer
	limit   int64
	written int64
	dropped bool
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if c.written >= c.limit {
		c.dropped = true
		return len(p), nil
	}
	if rem := c.limit - c.written; int64(len(p)) > rem {
		n, err := c.w.Write(p[:rem])
		c.written += int64(n)
		c.dropped = true
		if err != nil {
			return n, err
		}
		return len(p), nil
	}
	n, err := c.w.Write(p)
	c.written += int64(n)
	return n, err
}

// cappedBuffer 只保留前 limit 字节并记录是否发生截断。
type cappedBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	limit   int
	dropped bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rem := c.limit - c.buf.Len()
	if rem <= 0 {
		if len(p) > 0 {
			c.dropped = true
		}
		return len(p), nil
	}
	if len(p) > rem {
		c.buf.Write(p[:rem])
		c.dropped = true
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.buf.String()
	if c.dropped {
		s += "\n[输出超过上限，已截断]\n"
	}
	return s
}
