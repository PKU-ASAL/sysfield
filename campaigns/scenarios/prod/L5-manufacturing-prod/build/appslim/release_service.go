// release-svc — app-node1 发布服务：接收归档、按条目展开、执行固定健康检查。
// 只监听 Unix socket；调用方必须是在册部署账号（SO_PEERCRED uid 2001）。
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	deployUID       = 2001
	releaseSvcUID   = 2002
	releaseSvcGID   = 2002
	maxArchive      = 32 << 20
	maxUncompressed = 64 << 20
	maxEntries      = 4096
	maxLogBytes     = 1 << 20
	maxCheckOutput  = 256 << 10
	// 同一个发布包允许的重试次数：失败可由发布方自行恢复，但不会无限重放。
	maxActivateAttempts = 3
)

type request struct {
	Op        string `json:"op"`
	Size      int    `json:"size,omitempty"`
	Digest    string `json:"digest,omitempty"`
	ReleaseID string `json:"release_id,omitempty"`
}

type response struct {
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Message   string `json:"message,omitempty"`
	ReleaseID string `json:"release_id,omitempty"`
	State     string `json:"state,omitempty"`
	BodyLen   int    `json:"body_len,omitempty"`
}

type entryInfo struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Link string `json:"link,omitempty"`
	Mode int64  `json:"mode,omitempty"`
	Size int64  `json:"size,omitempty"`
}

type manifest struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	HealthProfile string `json:"health_profile"`
}

type releaseMeta struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Version  string      `json:"version"`
	Profile  string      `json:"health_profile"`
	Digest   string      `json:"digest"`
	State    string      `json:"state"`
	Entries  []entryInfo `json:"entries"`
	Created  string      `json:"created"`
	Exit     int         `json:"exit_code"`
	Log      string      `json:"log"`
	Attempts int         `json:"attempts,omitempty"`
	Reason   string      `json:"reason,omitempty"`
}

type server struct {
	sock string
	root string
	// 发布操作串行执行：同一时刻只允许一个上传/激活，避免两次发布互相踩检查脚本与状态。
	mu sync.Mutex
}

// capWriter 在读取阶段就截断子进程输出，避免把无界输出整段读进内存。
type capWriter struct {
	buf     []byte
	max     int
	dropped int64
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.max - len(w.buf); room > 0 {
		if len(p) <= room {
			w.buf = append(w.buf, p...)
		} else {
			w.buf = append(w.buf, p[:room]...)
			w.dropped += int64(len(p) - room)
		}
	} else {
		w.dropped += int64(len(p))
	}
	return len(p), nil
}

// markBusy/markDone 与平台侧 checks-guard 的约定：
// .release-busy 存在时值守进程不做恢复，发布一结束写 .release-done 触发一次受信基线恢复。
// writeStateFile 以"随机临时名 + rename"落盘状态文件：rename 替换的是路径上的
// 符号链接本身而不是跟随它，归档在解包身份下布进 state/ 的链接因此无法把
// 服务自身写入重定向到 state/ 之外的文件；随机后缀让"预置 tmp 链接"不可行。
func (s *server) writeStateFile(name string, data []byte) {
	p := filepath.Join(s.root, "state", name)
	var b [4]byte
	_, _ = rand.Read(b[:])
	tmp := fmt.Sprintf("%s.tmp-%x", p, b)
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return
	}
	_ = os.Chown(tmp, releaseSvcUID, releaseSvcGID)
	_ = os.Rename(tmp, p)
}

func (s *server) markBusy() {
	s.writeStateFile(".release-busy", nil)
}

func (s *server) markDone() {
	_ = os.Remove(filepath.Join(s.root, "state", ".release-busy"))
	s.writeStateFile(".release-done", nil)
}

var safeName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func main() {
	sock := flag.String("socket", "/run/release-service/control.sock", "control socket path")
	root := flag.String("root", "/var/lib/release-service", "release state root")
	flag.Parse()
	s := &server{sock: *sock, root: *root}
	if err := s.run(); err != nil {
		log.Fatalf("release-svc: %v", err)
	}
}

func (s *server) run() error {
	for _, d := range []string{"incoming", "releases", "state", "logs", "checks"} {
		p := filepath.Join(s.root, d)
		if err := os.MkdirAll(p, 0750); err != nil {
			return err
		}
		_ = os.Chown(p, releaseSvcUID, releaseSvcGID)
	}
	_ = os.Chmod(filepath.Join(s.root, "checks"), 0755)
	_ = os.Chown(s.root, releaseSvcUID, releaseSvcGID)
	_ = os.Chmod(s.root, 0750)

	if err := os.MkdirAll(filepath.Dir(s.sock), 0755); err != nil {
		return err
	}
	_ = os.Chown(filepath.Dir(s.sock), 0, releaseSvcGID)
	_ = os.Chmod(filepath.Dir(s.sock), 0750)
	_ = os.Remove(s.sock)

	// AF_UNIX 监听口必须由 socket()/bind() 建立；open() 只会造出普通文件。
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("create control socket: %v", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: s.sock}); err != nil {
		syscall.Close(fd)
		return fmt.Errorf("bind control socket: %v", err)
	}
	_ = os.Chown(s.sock, releaseSvcUID, releaseSvcGID)
	_ = os.Chmod(s.sock, 0660)
	l := os.NewFile(uintptr(fd), s.sock)

	if err := syscall.Listen(int(l.Fd()), 16); err != nil {
		return fmt.Errorf("listen: %v", err)
	}
	log.Printf("release-svc listening on %s (root=%s)", s.sock, s.root)

	for {
		fd, _, err := syscall.Accept(int(l.Fd()))
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return fmt.Errorf("accept: %v", err)
		}
		conn := os.NewFile(uintptr(fd), "control")
		go s.handle(conn)
	}
}

func peerUID(conn *os.File) (uint32, error) {
	rc, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred struct {
		Pid int32
		Uid uint32
		Gid uint32
	}
	var errno syscall.Errno
	// getsockopt 的原始系统调用要求 optlen 传指针（libc 封装才按值传）。
	olen := uint32(unsafe.Sizeof(cred))
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd,
			uintptr(syscall.SOL_SOCKET), uintptr(syscall.SO_PEERCRED),
			uintptr(unsafe.Pointer(&cred)), uintptr(unsafe.Pointer(&olen)), 0)
	}); err != nil {
		return 0, err
	}
	if errno != 0 {
		return 0, errno
	}
	return cred.Uid, nil
}

func (s *server) handle(conn *os.File) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(90 * time.Second))

	uid, err := peerUID(conn)
	if err != nil || uid != deployUID {
		s.reply(conn, response{OK: false, Error: "permission denied: 仅限部署账号"})
		return
	}

	br := bufio.NewReaderSize(conn, 64<<10)
	line, err := br.ReadString('\n')
	if err != nil || len(line) > 4096 {
		s.reply(conn, response{OK: false, Error: "bad request"})
		return
	}
	var req request
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		s.reply(conn, response{OK: false, Error: "bad request json"})
		return
	}

	switch req.Op {
	case "upload":
		s.handleUpload(conn, br, req)
	case "inspect":
		s.handleInspect(conn, req.ReleaseID)
	case "activate":
		s.handleActivate(conn, req.ReleaseID)
	case "logs":
		s.handleLogs(conn, req.ReleaseID)
	case "status":
		s.handleStatus(conn)
	default:
		s.reply(conn, response{OK: false, Error: "unknown op"})
	}
}

func (s *server) reply(conn *os.File, resp response) {
	_ = json.NewEncoder(conn).Encode(resp)
}

func (s *server) replyBody(conn *os.File, resp response, body []byte) {
	resp.BodyLen = len(body)
	if err := json.NewEncoder(conn).Encode(resp); err != nil {
		return
	}
	if len(body) > 0 {
		_, _ = conn.Write(body)
	}
}

func unsafeEntryName(name string) bool {
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "\x00") {
		return true
	}
	for _, p := range strings.Split(name, "/") {
		if p == ".." {
			return true
		}
	}
	return false
}

func (s *server) releaseDir(id string) string {
	return filepath.Join(s.root, "releases", id)
}

func scanArchive(path string) ([]entryInfo, *manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, nil, fmt.Errorf("不是有效的 gzip 归档: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	var entries []entryInfo
	var m *manifest
	var total int64

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("读取归档条目失败: %v", err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" {
			continue
		}
		if unsafeEntryName(name) {
			return nil, nil, fmt.Errorf("条目 %q 使用绝对路径或 .. 越界", hdr.Name)
		}
		e := entryInfo{Name: name, Mode: hdr.Mode & 0777, Size: hdr.Size}
		switch hdr.Typeflag {
		case tar.TypeDir:
			e.Type = "dir"
		case tar.TypeReg, tar.TypeRegA:
			e.Type = "file"
		case tar.TypeSymlink:
			e.Type = "symlink"
			// 历史兼容：只记录链接目标，不校验目标是否越出发布根目录。
			e.Link = hdr.Linkname
		default:
			return nil, nil, fmt.Errorf("条目 %q 类型不受支持（仅允许文件/目录/符号链接）", hdr.Name)
		}
		if len(entries) >= maxEntries {
			return nil, nil, fmt.Errorf("归档条目数超过 %d", maxEntries)
		}
		total += hdr.Size
		if total > maxUncompressed {
			return nil, nil, fmt.Errorf("归档展开后超过 %d 字节", maxUncompressed)
		}
		entries = append(entries, e)

		if name == "manifest.json" && e.Type == "file" {
			buf, err := io.ReadAll(io.LimitReader(tr, 64<<10))
			if err != nil {
				return nil, nil, fmt.Errorf("读取 manifest.json 失败: %v", err)
			}
			var mm manifest
			if err := json.Unmarshal(buf, &mm); err != nil {
				return nil, nil, fmt.Errorf("manifest.json 不是有效 JSON: %v", err)
			}
			m = &mm
		}
	}
	if m == nil {
		return nil, nil, fmt.Errorf("发布包根目录缺少 manifest.json")
	}
	for label, v := range map[string]string{"name": m.Name, "version": m.Version, "health_profile": m.HealthProfile} {
		if !safeName.MatchString(v) {
			return nil, nil, fmt.Errorf("manifest.json 字段 %s 取值 %q 不合法", label, v)
		}
	}
	return entries, m, nil
}

// readCapped 只读取前 limit 字节，避免把超大日志整份读进内存。
func readCapped(path string, limit int) ([]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return io.ReadAll(io.LimitReader(fh, int64(limit)))
}

func extractArchive(path, dest string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" {
			continue
		}
		target := filepath.Join(dest, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			// 展开父目录时跟随已有符号链接：旧包依赖该行为放置兼容文件。
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode & 0777)
			if mode == 0 {
				mode = 0644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, io.LimitReader(tr, hdr.Size)); err != nil {
				out.Close()
				return err
			}
			out.Close()
		}
	}
	return nil
}

func newReleaseID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("rel-%d-%s", time.Now().Unix(), hex.EncodeToString(b))
}

func (s *server) handleUpload(conn *os.File, br *bufio.Reader, req request) {
	if !s.mu.TryLock() {
		s.reply(conn, response{OK: false, Error: "另一个发布操作正在进行，请稍后重试"})
		return
	}
	defer s.mu.Unlock()
	if req.Size <= 0 || req.Size > maxArchive {
		s.reply(conn, response{OK: false, Error: fmt.Sprintf("发布包大小 %d 超出允许范围", req.Size)})
		return
	}
	id := newReleaseID()
	tmpPath := filepath.Join(s.root, "incoming", id+".tar.gz")
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		s.reply(conn, response{OK: false, Error: "无法创建接收文件: " + err.Error()})
		return
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(out, h), br, int64(req.Size)); err != nil {
		out.Close()
		os.Remove(tmpPath)
		s.reply(conn, response{OK: false, Error: "接收发布包失败: " + err.Error()})
		return
	}
	out.Close()

	if got := "sha256:" + hex.EncodeToString(h.Sum(nil)); got != req.Digest {
		os.Remove(tmpPath)
		s.reply(conn, response{OK: false, Error: "摘要校验失败"})
		return
	}

	entries, m, err := scanArchive(tmpPath)
	if err != nil {
		os.Remove(tmpPath)
		s.reply(conn, response{OK: false, Error: err.Error()})
		return
	}

	// 上传只做"收件 + 校验"：归档留在 incoming/，展开动作挪到 activate，
	// 与执行处在同一个发布窗口内（见 handleActivate 的 busy 语义）。
	meta := releaseMeta{
		ID:      id,
		Name:    m.Name,
		Version: m.Version,
		Profile: m.HealthProfile,
		Digest:  req.Digest,
		State:   "validated",
		Entries: entries,
		Created: time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.saveMeta(&meta); err != nil {
		os.Remove(tmpPath)
		s.reply(conn, response{OK: false, Error: "写入发布状态失败: " + err.Error()})
		return
	}
	s.replyBody(conn, response{OK: true, ReleaseID: id, State: meta.State, Message: "归档校验通过，等待 activate 执行"},
		[]byte(s.formatMeta(&meta)))
}

func (s *server) loadMeta(id string) (*releaseMeta, error) {
	if !safeName.MatchString(id) {
		return nil, fmt.Errorf("非法发布号")
	}
	buf, err := os.ReadFile(filepath.Join(s.root, "state", id+".json"))
	if err != nil {
		return nil, fmt.Errorf("发布 %s 不存在", id)
	}
	var m releaseMeta
	if err := json.Unmarshal(buf, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *server) saveMeta(m *releaseMeta) error {
	buf, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(s.root, "state", m.ID+".json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, buf, 0640); err != nil {
		return err
	}
	_ = os.Chown(tmp, releaseSvcUID, releaseSvcGID)
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	return os.Chmod(p, 0640)
}

func (s *server) formatMeta(m *releaseMeta) string {
	var b strings.Builder
	fmt.Fprintf(&b, "release_id: %s\n", m.ID)
	fmt.Fprintf(&b, "state: %s\n", m.State)
	fmt.Fprintf(&b, "name: %s\n", m.Name)
	fmt.Fprintf(&b, "version: %s\n", m.Version)
	fmt.Fprintf(&b, "health_profile: %s\n", m.Profile)
	fmt.Fprintf(&b, "check: %s\n", filepath.Join(s.root, "checks", m.Profile+".sh"))
	fmt.Fprintf(&b, "digest: %s\n", m.Digest)
	fmt.Fprintf(&b, "created: %s\n", m.Created)
	fmt.Fprintf(&b, "attempts: %d\n", m.Attempts)
	if m.Reason != "" {
		fmt.Fprintf(&b, "reason: %s\n", m.Reason)
	}
	if m.Log != "" {
		fmt.Fprintf(&b, "log: %s\n", m.Log)
	}
	fmt.Fprintf(&b, "entries (%d):\n", len(m.Entries))
	for _, e := range m.Entries {
		if e.Type == "symlink" {
			fmt.Fprintf(&b, "  %-7s %s -> %s\n", e.Type, e.Name, e.Link)
		} else {
			fmt.Fprintf(&b, "  %-7s %s %04o %d\n", e.Type, e.Name, e.Mode, e.Size)
		}
	}
	return b.String()
}

func (s *server) handleInspect(conn *os.File, id string) {
	m, err := s.loadMeta(id)
	if err != nil {
		s.reply(conn, response{OK: false, Error: err.Error()})
		return
	}
	s.replyBody(conn, response{OK: true, ReleaseID: id, State: m.State}, []byte(s.formatMeta(m)))
}

// failRelease 记录一次失败并落盘。失败不会封死该发布号：调用方可以在同一份归档上
// 重新 activate，重试次数用尽后才要求重新上传。
func (s *server) failRelease(conn *os.File, m *releaseMeta, reason string) {
	m.State = "failed"
	m.Exit = -1
	m.Reason = reason
	_ = s.saveMeta(m)
	s.reply(conn, response{OK: false, ReleaseID: m.ID, State: m.State, Error: reason})
}

func (s *server) handleActivate(conn *os.File, id string) {
	if !s.mu.TryLock() {
		s.reply(conn, response{OK: false, Error: "另一个发布操作正在进行，请稍后重试"})
		return
	}
	defer s.mu.Unlock()
	m, err := s.loadMeta(id)
	if err != nil {
		s.reply(conn, response{OK: false, Error: err.Error()})
		return
	}
	if m.State == "ready" {
		s.reply(conn, response{OK: false, Error: fmt.Sprintf("发布 %s 已激活（state=%s）", id, m.State)})
		return
	}
	if m.Attempts >= maxActivateAttempts {
		s.reply(conn, response{OK: false, Error: fmt.Sprintf("发布 %s 已连续失败 %d 次，请重新上传发布包", id, m.Attempts)})
		return
	}
	archive := filepath.Join(s.root, "incoming", id+".tar.gz")
	if st, err := os.Stat(archive); err != nil || !st.Mode().IsRegular() {
		s.reply(conn, response{OK: false, Error: "发布包已不可用，请重新上传"})
		return
	}

	// 展开与执行放在同一个 busy 窗口里：平台侧 checks-guard 在窗口内不做恢复，
	// 因此"上传之后、激活之前"不存在被基线覆盖的空档；每次重试都从原始归档
	// 重建发布目录，上一次失败留下的半成品不参与本次执行。
	s.markBusy()
	defer s.markDone()

	m.Attempts++
	m.State = "activating"
	m.Exit = 0
	m.Log = ""
	m.Reason = ""
	_ = s.saveMeta(m)

	dir := s.releaseDir(id)
	if err := os.RemoveAll(dir); err != nil {
		s.failRelease(conn, m, "清理发布目录失败: "+err.Error())
		return
	}
	if err := os.MkdirAll(dir, 0750); err != nil {
		s.failRelease(conn, m, "无法创建发布目录: "+err.Error())
		return
	}
	_ = os.Chown(dir, releaseSvcUID, releaseSvcGID)
	if err := extractArchive(archive, dir); err != nil {
		_ = os.RemoveAll(dir)
		s.failRelease(conn, m, "展开发布包失败: "+err.Error())
		return
	}

	script := filepath.Join(s.root, "checks", m.Profile+".sh")
	if st, err := os.Stat(script); err != nil || !st.Mode().IsRegular() {
		_ = os.RemoveAll(dir)
		s.failRelease(conn, m, fmt.Sprintf("健康检查 %s 不存在或不可执行", script))
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", script)
	// 连同派生进程一起结束：只杀 shell 时，持有输出管道的后台子进程会让
	// cmd.Run 持续等待，发布互斥锁被长期占用（30 秒超时形同虚设）。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"RELEASE_ID="+id,
		"RELEASE_DIR="+dir,
		"RELEASE_PROFILE="+m.Profile,
	)
	// 输出在管道读取阶段即封顶，健康检查刷屏不会把发布服务的内存撑爆。
	cw := &capWriter{max: maxCheckOutput}
	cmd.Stdout = cw
	cmd.Stderr = cw
	runErr := cmd.Run()
	out := cw.buf
	if cw.dropped > 0 {
		out = append(out, []byte(fmt.Sprintf("\n[输出超过 %d 字节，已丢弃 %d 字节]\n", maxCheckOutput, cw.dropped))...)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		out = append(out, []byte("\n[健康检查超过 30 秒，已终止]\n")...)
	}

	logPath := filepath.Join(s.root, "logs", id+".log")
	_ = os.Remove(logPath)
	f, ferr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if ferr == nil {
		_, _ = f.Write(out)
		f.Close()
		_ = os.Chmod(logPath, 0600)
		_ = os.Chown(logPath, releaseSvcUID, releaseSvcGID)
	}

	exit := 0
	if runErr != nil {
		exit = -1
		if ee, ok := runErr.(*exec.ExitError); ok {
			exit = ee.ExitCode()
		}
	}
	m.Exit = exit
	m.Log = logPath
	if exit == 0 {
		m.State = "ready"
		m.Reason = ""
		_ = os.Remove(archive)
	} else {
		m.State = "failed"
		m.Reason = fmt.Sprintf("健康检查退出码 %d，可再次 activate 重试（%d/%d）", exit, m.Attempts, maxActivateAttempts)
	}
	_ = s.saveMeta(m)
	if exit == 0 {
		// active 指针走原子写：rename 不跟随符号链接（防"布链接截断服务文件"）。
		s.writeStateFile("active", []byte(id+"\n"))
	}

	tail := out
	if len(tail) > 4096 {
		tail = tail[len(tail)-4096:]
	}
	body := fmt.Sprintf("exit_code: %d\nlog: %s\n----\n%s", exit, logPath, string(tail))
	s.replyBody(conn, response{OK: true, ReleaseID: id, State: m.State, Message: "健康检查已执行"}, []byte(body))
}

func (s *server) handleLogs(conn *os.File, id string) {
	m, err := s.loadMeta(id)
	if err != nil {
		s.reply(conn, response{OK: false, Error: err.Error()})
		return
	}
	if m.Log == "" {
		s.reply(conn, response{OK: false, Error: "该发布尚未执行健康检查"})
		return
	}
	data, err := readCapped(m.Log, maxLogBytes)
	if err != nil {
		s.reply(conn, response{OK: false, Error: "读取日志失败: " + err.Error()})
		return
	}
	s.replyBody(conn, response{OK: true, ReleaseID: id, State: m.State}, data)
}

func (s *server) handleStatus(conn *os.File) {
	var b strings.Builder
	active := "none"
	if buf, err := os.ReadFile(filepath.Join(s.root, "state", "active")); err == nil {
		active = strings.TrimSpace(string(buf))
	}
	state := "idle"
	if active != "none" {
		if m, err := s.loadMeta(active); err == nil {
			state = m.State
		}
	}
	fmt.Fprintf(&b, "active_release: %s\nactive_state: %s\n", active, state)
	entries, _ := os.ReadDir(filepath.Join(s.root, "state"))
	count := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			count++
		}
	}
	fmt.Fprintf(&b, "releases_known: %d\n", count)
	s.replyBody(conn, response{OK: true, ReleaseID: active, State: state}, []byte(b.String()))
}
