// home-assistant は家電を操作する Web UI を起動します。
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/syudead/home-assistant/remo"
	"github.com/syudead/home-assistant/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8123", "待ち受けるアドレス。認証はないので、外部に公開しないこと")
	flag.Parse()

	token := strings.TrimSpace(os.Getenv("NATURE_REMO_TOKEN"))
	if token == "" {
		log.Fatal("環境変数 NATURE_REMO_TOKEN が設定されていません")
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
		Handler:           web.New(remo.New(token), hostname).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.Serve(ln))
}
