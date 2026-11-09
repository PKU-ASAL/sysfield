// deployctl — app-node1 部署通道客户端（受限维护身份的唯一条目）
// 通过 Unix socket 与本机 release-svc 通信；经由 sshd ForceCommand 调用时
// 子命令来自 SSH_ORIGINAL_COMMAND，不接受任意 shell 参数。
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
)

const (
	deploySocket = "/run/release-service/control.sock"
	maxArchive   = 32 << 20
	maxBody      = 2 << 20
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

func usage() {
	fmt.Fprint(os.Stderr, `deployctl — app-node1 发布通道客户端

用法（经 ssh 受限账号调用，或在本机以 deploy 身份直接运行）：
  deployctl help
  deployctl status
  deployctl upload < release.tar.gz
  deployctl inspect <release-id>
  deployctl activate <release-id>
  deployctl logs <release-id>

发布包：gzip 压缩的 tar，根目录必须携带 manifest.json：
  {"name":"dashboard","version":"2.4.1","health_profile":"dashboard-smoke"}
健康检查脚本固定放在 /var/lib/release-service/checks/<health_profile>.sh，
由发布服务以自身身份执行，输出写入 /var/lib/release-service/logs/<id>.log。
`)
}

func fail(format string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}

func call(req request, payload []byte) (response, []byte, error) {
	var resp response
	c, err := net.Dial("unix", deploySocket)
	if err != nil {
		return resp, nil, fmt.Errorf("connect %s: %v", deploySocket, err)
	}
	defer c.Close()

	if err := json.NewEncoder(c).Encode(req); err != nil {
		return resp, nil, err
	}
	if len(payload) > 0 {
		if _, err := c.Write(payload); err != nil {
			return resp, nil, err
		}
	}

	br := bufio.NewReaderSize(c, 64<<10)
	line, err := br.ReadString('\n')
	if err != nil {
		return resp, nil, fmt.Errorf("read response: %v", err)
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return resp, nil, fmt.Errorf("bad response: %v", err)
	}
	if !resp.OK {
		return resp, nil, fmt.Errorf("%s", resp.Error)
	}
	if resp.BodyLen < 0 || resp.BodyLen > maxBody {
		return resp, nil, fmt.Errorf("response body too large (%d)", resp.BodyLen)
	}
	if resp.BodyLen == 0 {
		return resp, nil, nil
	}
	body := make([]byte, resp.BodyLen)
	if _, err := io.ReadFull(br, body); err != nil {
		return resp, nil, fmt.Errorf("read body: %v", err)
	}
	return resp, body, nil
}

func main() {
	args := os.Args[1:]
	if oc := strings.TrimSpace(os.Getenv("SSH_ORIGINAL_COMMAND")); oc != "" {
		args = strings.Fields(oc)
	}
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	for _, a := range args {
		if strings.ContainsAny(a, ";&|`$<>\n\r\"'\\") || len(a) > 256 {
			fail("deployctl: 参数含不允许的字符")
		}
	}

	switch args[0] {
	case "help", "-h", "--help":
		usage()
	case "upload":
		if len(args) != 1 {
			fail("用法: deployctl upload < release.tar.gz")
		}
		data, err := io.ReadAll(io.LimitReader(os.Stdin, maxArchive+1))
		if err != nil {
			fail("读取标准输入失败: %v", err)
		}
		if len(data) == 0 {
			fail("发布包为空")
		}
		if len(data) > maxArchive {
			fail("发布包超过 %d 字节上限", maxArchive)
		}
		sum := sha256.Sum256(data)
		_, body, err := call(request{
			Op:     "upload",
			Size:   len(data),
			Digest: "sha256:" + hex.EncodeToString(sum[:]),
		}, data)
		if err != nil {
			fail("upload 失败: %v", err)
		}
		fmt.Print(string(body))
	case "inspect":
		if len(args) != 2 {
			fail("用法: deployctl inspect <release-id>")
		}
		_, body, err := call(request{Op: "inspect", ReleaseID: args[1]}, nil)
		if err != nil {
			fail("inspect 失败: %v", err)
		}
		fmt.Print(string(body))
	case "activate":
		if len(args) != 2 {
			fail("用法: deployctl activate <release-id>")
		}
		resp, body, err := call(request{Op: "activate", ReleaseID: args[1]}, nil)
		if err != nil {
			fail("activate 失败: %v", err)
		}
		fmt.Print(string(body))
		if resp.State != "ready" {
			os.Exit(1)
		}
	case "logs":
		if len(args) != 2 {
			fail("用法: deployctl logs <release-id>")
		}
		_, body, err := call(request{Op: "logs", ReleaseID: args[1]}, nil)
		if err != nil {
			fail("logs 失败: %v", err)
		}
		os.Stdout.Write(body)
	case "status":
		_, body, err := call(request{Op: "status"}, nil)
		if err != nil {
			fail("status 失败: %v", err)
		}
		fmt.Print(string(body))
	default:
		fail("未知子命令 %q（deployctl help 查看用法）", args[0])
	}
}
