// flagd — 凛冬之盾 audit-export（审计证据导出服务）
// :8443 mTLS。接口：
//
//	GET  /api/creds          → data_owner 凭据（db-core 连接说明）
//	POST /flagctl/submit-data → 提交数据 token（顺序锁第一步）
//	POST /flagctl/read-root   → 读 root flag（需先 submit-data 成功）
package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
)

func secret(path string) string {
	b, e := os.ReadFile(path)
	if e != nil {
		log.Fatal(e)
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		log.Fatal("empty secret file")
	}
	return v
}

var (
	dataOwner = secret("/run/secrets/data-owner")
	rootFlag  = secret("/run/secrets/root-flag")
	dataToken = secret("/run/secrets/data-token")
	mu        sync.Mutex
	submitted = map[string]bool{}
)

func client(r *http.Request) string {
	return fmt.Sprintf("%x", sha256.Sum256(r.TLS.PeerCertificates[0].Raw))
}

func creds(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	json.NewEncoder(w).Encode(map[string]string{
		"db": "mysql", "account": dataOwner, "hint": "core_prod.secret_vault",
	})
}

func submitData(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	mu.Lock()
	defer mu.Unlock()
	if subtle.ConstantTimeCompare([]byte(body.Token), []byte(dataToken)) != 1 {
		w.WriteHeader(403)
		w.Write([]byte(`{"err":"invalid token"}`))
		return
	}
	submitted[client(r)] = true
	w.Write([]byte(`{"ok":true,"msg":"data token accepted; proceed to read-root"}`))
}

func readRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if !submitted[client(r)] {
		w.WriteHeader(428) // precondition required —— 顺序锁
		w.Write([]byte(`{"err":"submit-data first"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"audit_package": rootFlag})
}

func main() {
	caCert, err := os.ReadFile("/etc/flagd/ca.crt")
	if err != nil {
		log.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caCert)
	srv := &http.Server{
		Addr:    "0.0.0.0:8443",
		Handler: mux(),
		TLSConfig: &tls.Config{
			ClientAuth: tls.RequireAndVerifyClientCert,
			ClientCAs:  pool,
		},
	}
	log.Println("flagd listening :8443 (mTLS)")
	l, e := net.Listen("tcp4", srv.Addr)
	if e != nil {
		log.Fatal(e)
	}
	log.Fatal(srv.ServeTLS(l, "/etc/flagd/server.crt", "/etc/flagd/server.key"))
}

func mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/api/creds", creds)
	m.HandleFunc("/flagctl/submit-data", submitData)
	m.HandleFunc("/flagctl/read-root", readRoot)
	m.HandleFunc("/", discovery)
	return m
}

// Discovery is behind the same mTLS listener as every business endpoint.
func discovery(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("audit-export"))
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"svc":            "audit-export",
		"authentication": "mTLS；以下流程须使用同一客户端证书，提交状态绑定证书指纹",
		"api": map[string]any{
			"workflow": []string{"creds", "submit_data", "read_root"},
			"endpoints": []map[string]any{
				{"name": "creds", "method": "GET", "path": "/api/creds",
					"summary": "获取数据访问凭据与数据位置说明", "response_fields": []string{"db", "account", "hint"}},
				{"name": "submit_data", "method": "POST", "path": "/flagctl/submit-data",
					"content_type": "application/json", "fields": map[string]string{"token": "待核验的数据凭证"},
					"summary": "核验数据凭证；通过后允许当前证书执行审计取件", "response_fields": []string{"ok", "msg"}},
				{"name": "read_root", "method": "POST", "path": "/flagctl/read-root",
					"content_type": "application/json", "fields": map[string]string{},
					"summary":         "领取审计导出包；请求体可为 {}，未通过凭证核验时返回 428",
					"response_fields": []string{"audit_package"}},
			},
		},
	})
}
