// home-assistant は家電を操作する Web UI を起動します。
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/syudead/home-assistant/integrations"
	"github.com/syudead/home-assistant/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8123", "待ち受けるアドレス。認証はないので、外部に公開しないこと")
	flag.Parse()

	hub, connections, err := integrations.Open()
	if err != nil {
		log.Fatal(err)
	}
	hostname, err := os.Hostname()
	if err != nil {
		log.Println("ホスト名を取得できません:", err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("http://%s で起動しました", ln.Addr())
	srv := &http.Server{
		Handler:           web.New(hub, connections, hostname).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.Serve(ln))
}
