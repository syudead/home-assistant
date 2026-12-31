// home-assistant は家電を操作する Web UI を起動します。
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"net/url"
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
	var voice *url.URL
	if v := os.Getenv("VOICE_RELAY"); v != "" { // 声の中継。例: http://voice:8765
		if voice, err = url.Parse(v); err != nil || voice.Host == "" {
			log.Fatalf("VOICE_RELAY %q が正しくありません", v)
		}
	}
	var site *url.URL
	if v := os.Getenv("SITE"); v != "" { // リバースプロキシ越しに開くときのアドレス。例: https://home.example.com
		if site, err = url.Parse(v); err != nil || site.Host == "" {
			log.Fatalf("SITE %q が正しくありません", v)
		}
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("http://%s で起動しました", ln.Addr())
	srv := &http.Server{
		Handler:           web.New(hub, connections, hostname, voice, site).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.Serve(ln))
}
