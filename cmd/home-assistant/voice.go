package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// startVoice は、iPad の声の中継(voice/relay/relay.py)を動かし続け、つなぎ方を返します。
// 中継には認証がないので、ポートは開かず、dir に置くソケットで話します。
func startVoice(program, dir string) (func(context.Context) (net.Conn, error), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "relay.sock")
	env := []string{"VOICE_SOCKET=" + socket, "VOICE_DATA=" + dir, "MUSEGADGET_STATE_DIR=" + filepath.Join(dir, "muse"),
		"PYTHONUNBUFFERED=1", "PYTHONDONTWRITEBYTECODE=1"}
	for _, e := range os.Environ() { // 家電のトークンは渡さない
		if name, _, _ := strings.Cut(e, "="); name == "PATH" || name == "HOME" || strings.HasPrefix(name, "LANG") {
			env = append(env, e)
		}
	}
	go func() {
		for wait := time.Second; ; wait = min(wait*2, 5*time.Minute) {
			began := time.Now()
			cmd := exec.Command(program)
			cmd.Env, cmd.Stdout, cmd.Stderr = env, os.Stderr, os.Stderr
			err := cmd.Run()
			if time.Since(began) > time.Minute || err == nil { // 登録したあとは、中継が自分で終わる
				wait = time.Second
			}
			log.Printf("声の中継が終わりました(%v)。%v 後に動かし直します", err, wait)
			time.Sleep(wait)
		}
	}()
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}, nil
}
