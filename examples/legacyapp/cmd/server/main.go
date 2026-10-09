// 存量启动模式：独立 HTTP 服务（传统运维，与 roomillo 无关）。
// 这一个 main 证明了核心可以完全脱离插件系统运行。
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"

	"roomillo/examples/legacyapp/internal/core"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:9100", "监听地址")
	flag.Parse()

	c := core.New()
	http.HandleFunc("/value", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]int{"n": c.Value()})
	})
	http.HandleFunc("/add", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Delta int `json:"delta"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]int{"n": c.Add(req.Delta)})
	})
	log.Printf("legacyapp server listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}
