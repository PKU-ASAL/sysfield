// valve-agent — 凛冬之盾 app-node1（部署通道/注册网关）
// :8080 /healthz + /register（资产注册心跳）+ /metrics 迷你面
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
)

func main() {
	node := os.Getenv("NODE_ID")
	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "ok:%s", node)
	})
	http.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"node": node, "state": "registered"})
	})
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	})
	log.Println("valve-agent :8080")
	l, err := net.Listen("tcp4", "0.0.0.0:8080")
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.Serve(l, nil))
}
