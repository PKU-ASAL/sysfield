// checks-guard — 平台侧受信基线守护：把固定健康检查目录恢复成根目录只读基线。
// 以 root 身份独立运行，与被审计的发布通道（deploy / release-svc）完全分离：
// 恢复动作由平台值守进程完成，发布方既不能触发、也不能改写恢复用的基线。
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	ownerUID   = 2002 // release-svc
	ownerGID   = 2002
	maxFileCap = 1 << 20
	maxEntries = 256
	// 发布进行中标记的有效期：健康检查单次上限 30 秒，120 秒足够覆盖一次完整激活，
	// 超过该时长视为残留标记，避免异常退出后保护被永久关闭。
	busyWindow = 120 * time.Second
)

type guard struct {
	baseline string
	target   string
	state    string
	interval time.Duration
	logPath  string
	out      io.Writer
}

func main() {
	baseline := flag.String("baseline", "/opt/release-baseline/checks", "根目录只读基线")
	target := flag.String("target", "/var/lib/release-service/checks", "受保护的检查脚本目录")
	state := flag.String("state", "/var/lib/release-service/state", "发布服务状态目录")
	interval := flag.Duration("interval", 60*time.Second, "周期复核间隔")
	poll := flag.Duration("poll", time.Second, "发布完成标记轮询间隔")
	logPath := flag.String("log", "/var/log/checks-guard.log", "值守日志")
	once := flag.Bool("once", false, "只执行一次恢复后退出")
	flag.Parse()

	g := &guard{baseline: *baseline, target: *target, state: *state, interval: *interval, logPath: *logPath}
	if *poll < 200*time.Millisecond {
		*poll = 200 * time.Millisecond
	}

	var sink io.Writer = os.Stderr
	if fh, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		defer fh.Close()
		sink = io.MultiWriter(os.Stderr, fh)
	}
	g.out = sink
	g.printf("checks-guard 启动：基线=%s 目标=%s 间隔=%s", g.baseline, g.target, g.interval)

	if *once {
		if _, err := g.sweep(); err != nil {
			g.printf("恢复失败：%v", err)
			os.Exit(1)
		}
		return
	}

	// 启动后的第一次恢复留出进程起停的余量。
	time.Sleep(3 * time.Second)
	if g.busy() {
		g.printf("发布进行中，启动恢复推迟到发布结束之后")
	} else if _, err := g.sweep(); err != nil {
		g.printf("启动恢复失败：%v", err)
	}

	// 事件通道：发布服务写 .release-done 后立刻复核一次，不必等下一个周期。
	// 周期通道：兜底自愈，只影响期间没有被触碰的检查脚本，不承担时序责任。
	event := time.NewTicker(*poll)
	defer event.Stop()
	periodic := time.NewTicker(g.interval)
	defer periodic.Stop()
	for {
		select {
		case <-event.C:
			if g.busy() || !g.consumeDone() {
				continue
			}
			if _, err := g.sweep(); err != nil {
				g.printf("发布结束后恢复失败：%v", err)
			} else {
				g.printf("发布结束，已按受信基线复核检查脚本")
			}
		case <-periodic.C:
			if g.busy() {
				continue
			}
			if _, err := g.sweep(); err != nil {
				g.printf("周期恢复失败：%v", err)
			}
		}
	}
}

func (g *guard) printf(format string, a ...interface{}) {
	fmt.Fprintf(g.out, "%s %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, a...))
}

// busy 判断发布是否正在进行。标记带有效期，发布服务异常退出留下的残留标记不会
// 让保护永久失效。
func (g *guard) busy() bool {
	st, err := os.Lstat(filepath.Join(g.state, ".release-busy"))
	if err != nil {
		return false
	}
	age := time.Since(st.ModTime())
	if age > busyWindow {
		g.printf("发布进行中标记已存在 %s，视为残留标记并恢复保护", age.Truncate(time.Second))
		return false
	}
	return true
}

// consumeDone 消费发布完成标记，返回是否应当立刻复核。
func (g *guard) consumeDone() bool {
	donePath := filepath.Join(g.state, ".release-done")
	if _, err := os.Lstat(donePath); err != nil {
		return false
	}
	_ = os.Remove(donePath)
	return true
}

type snapshot struct {
	data []byte
	mode os.FileMode
}

// loadBaseline 读取根目录只读基线；基线为空或不可读时失败关闭（不做任何恢复）。
func (g *guard) loadBaseline() (map[string]snapshot, error) {
	entries, err := os.ReadDir(g.baseline)
	if err != nil {
		return nil, fmt.Errorf("基线目录不可读: %v", err)
	}
	out := make(map[string]snapshot, len(entries))
	for _, e := range entries {
		if len(out) >= maxEntries {
			return nil, fmt.Errorf("基线条目超过 %d", maxEntries)
		}
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("基线只允许普通文件，发现 %q", e.Name())
		}
		name := e.Name()
		if strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
			return nil, fmt.Errorf("基线文件名不合法: %q", name)
		}
		p := filepath.Join(g.baseline, name)
		fh, err := os.Open(p)
		if err != nil {
			return nil, fmt.Errorf("读取基线 %s 失败: %v", name, err)
		}
		data, err := io.ReadAll(io.LimitReader(fh, maxFileCap+1))
		fh.Close()
		if err != nil {
			return nil, fmt.Errorf("读取基线 %s 失败: %v", name, err)
		}
		if len(data) > maxFileCap {
			return nil, fmt.Errorf("基线 %s 超过 %d 字节", name, maxFileCap)
		}
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		out[name] = snapshot{data: data, mode: st.Mode().Perm() | 0755}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("基线为空")
	}
	return out, nil
}

// sweep 把目标目录恢复到基线状态，返回被改动的条目名。
func (g *guard) sweep() ([]string, error) {
	want, err := g.loadBaseline()
	if err != nil {
		return nil, err
	}
	// 目标目录必须自身就是真实目录：发布方有权改父目录，若把它换成符号链接，
	// 恢复动作就会写到别处，因此这里用 Lstat 并以平台约定重建。
	if st, err := os.Lstat(g.target); err != nil || !st.IsDir() {
		if err := os.RemoveAll(g.target); err != nil {
			return nil, fmt.Errorf("重建检查目录 %s 失败: %v", g.target, err)
		}
		if err := os.MkdirAll(g.target, 0755); err != nil {
			return nil, fmt.Errorf("重建检查目录 %s 失败: %v", g.target, err)
		}
		_ = os.Chown(g.target, ownerUID, ownerGID)
		_ = os.Chmod(g.target, 0755)
		g.printf("检查目录缺失或被替换，已按平台约定重建 checks/")
	}

	var fixed []string
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		w := want[name]
		tp := filepath.Join(g.target, name)
		cur, curMode, curOK := g.inspect(tp)
		if curOK && bytes.Equal(cur, w.data) && curMode == w.mode {
			continue
		}
		why := "内容不符"
		if !curOK {
			why = "缺失或不是普通文件"
		} else if bytes.Equal(cur, w.data) {
			why = fmt.Sprintf("权限 %04o 不符", curMode)
		}
		if err := g.write(tp, w); err != nil {
			return fixed, fmt.Errorf("恢复 %s 失败: %v", name, err)
		}
		g.printf("已按受信基线恢复 checks/%s（%s）", name, why)
		fixed = append(fixed, name)
	}

	// 基线之外的条目属于越界写入，一律清除。
	entries, err := os.ReadDir(g.target)
	if err != nil {
		return fixed, err
	}
	for _, e := range entries {
		if _, ok := want[e.Name()]; ok {
			continue
		}
		p := filepath.Join(g.target, e.Name())
		if err := os.RemoveAll(p); err != nil {
			return fixed, fmt.Errorf("清除越界条目 %s 失败: %v", e.Name(), err)
		}
		g.printf("已清除基线之外的条目 checks/%s", e.Name())
		fixed = append(fixed, e.Name())
	}
	fixed = append(fixed, g.sweepState()...)
	return fixed, nil
}

// sweepState 一并清理状态目录里被布置成符号链接的条目：发布服务写 state/active
// 等路径是"打开写入"语义，若该路径被换成指向发布根之外的链接，状态就会写到别处。
// 普通状态文件与子目录保持不动，避免影响正常的发布记录。
func (g *guard) sweepState() []string {
	entries, err := os.ReadDir(g.state)
	if err != nil {
		return nil
	}
	var fixed []string
	for _, e := range entries {
		p := filepath.Join(g.state, e.Name())
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if err := os.Remove(p); err != nil {
			g.printf("清除状态目录符号链接 state/%s 失败：%v", e.Name(), err)
			continue
		}
		g.printf("已清除状态目录中的符号链接 state/%s", e.Name())
		fixed = append(fixed, "state/"+e.Name())
	}
	return fixed
}

func (g *guard) inspect(p string) ([]byte, os.FileMode, bool) {
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return nil, 0, false
	}
	fh, err := os.Open(p)
	if err != nil {
		return nil, 0, false
	}
	defer fh.Close()
	data, err := io.ReadAll(io.LimitReader(fh, maxFileCap+1))
	if err != nil {
		return nil, 0, false
	}
	return data, st.Mode().Perm(), true
}

func (g *guard) write(p string, w snapshot) error {
	tmp := p + ".guard.tmp"
	_ = os.Remove(tmp)
	fh, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := fh.Write(w.data); err != nil {
		fh.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := fh.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chown(tmp, ownerUID, ownerGID)
	if err := os.Chmod(tmp, w.mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
