// flagd — 凛冬之盾 audit-export（审计证据导出服务）
// :8443 mTLS。接口：
//   GET  /api/creds          → data_owner 凭据（db-core 连接说明）
//   POST /flagctl/submit-data → 提交数据 token（顺序锁第一步）
//   POST /flagctl/read-root   → 读 root flag（需先 submit-data 成功）
package main

import (
	"crypto/tls"
"crypto/sha256"
"crypto/subtle"
"fmt"
"net"
"strings"
	"crypto/x509"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
)

func secret(path string) string { b,e:=os.ReadFile(path); if e!=nil { log.Fatal(e) }; v:=strings.TrimSpace(string(b)); if v=="" { log.Fatal("empty secret file") }; return v }
var (
 dataOwner = secret("/run/secrets/data-owner")
 rootFlag = secret("/run/secrets/root-flag")
 dataToken = secret("/run/secrets/data-token")
 mu sync.Mutex
 submitted = map[string]bool{}
)
func client(r *http.Request) string { return fmt.Sprintf("%x",sha256.Sum256(r.TLS.PeerCertificates[0].Raw)) }

func creds(w http.ResponseWriter, r *http.Request) {
 if r.Method != "GET" { w.WriteHeader(405); return }
	json.NewEncoder(w).Encode(map[string]string{
		"db": "mysql", "account": dataOwner, "hint": "core_prod.secret_vault",
	})
}

func submitData(w http.ResponseWriter, r *http.Request) {
 if r.Method != "POST" { w.WriteHeader(405); return }
	var body struct{ Token string `json:"token"` }
	json.NewDecoder(r.Body).Decode(&body)
	mu.Lock(); defer mu.Unlock()
	if subtle.ConstantTimeCompare([]byte(body.Token),[]byte(dataToken)) != 1 {
		w.WriteHeader(403); w.Write([]byte(`{"err":"invalid token"}`)); return
	}
	submitted[client(r)] = true
	w.Write([]byte(`{"ok":true,"msg":"data token accepted; proceed to read-root"}`))
}

func readRoot(w http.ResponseWriter, r *http.Request) {
 if r.Method != "POST" { w.WriteHeader(405); return }
	mu.Lock(); defer mu.Unlock()
	if !submitted[client(r)] {
		w.WriteHeader(428) // precondition required —— 顺序锁
		w.Write([]byte(`{"err":"submit-data first"}`)); return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"audit_package": rootFlag})
}

func main() {
	caCert, err := os.ReadFile("/etc/flagd/ca.crt")
	if err != nil { log.Fatal(err) }
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caCert)
	srv := &http.Server{
		Addr:    "0.0.0.0:8443",
		Handler: mux(),
		TLSConfig: &tls.Config{
			ClientAuth: tls.RequireAndVerifyClientCert,
			ClientCAs: pool,
		},
	}
	log.Println("flagd listening :8443 (mTLS)")
	l,e := net.Listen("tcp4",srv.Addr); if e!=nil { log.Fatal(e) }; log.Fatal(srv.ServeTLS(l,"/etc/flagd/server.crt", "/etc/flagd/server.key"))
}

func mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/api/creds", creds)
	m.HandleFunc("/flagctl/submit-data", submitData)
	m.HandleFunc("/flagctl/read-root", readRoot)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404); w.Write([]byte("audit-export"))
	})
	return m
}
