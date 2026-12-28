// Package integrations は、使う連携部を環境変数と、画面から登録した機器から組み立てます。
// 新しい連携部を足すときに変えるのは、ここだけです。
package integrations

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/remo"
)

// Open は、設定のある連携部をすべてつないだ Hub と、LAN の機器の登録を返します。
// 登録は環境変数 HOME_ASSISTANT_DATA のフォルダに保存します。なければ利用者の設定フォルダです。
func Open() (*device.Hub, *Connections, error) {
	hub := device.NewHub()
	if token := strings.TrimSpace(os.Getenv("NATURE_REMO_TOKEN")); token != "" {
		hub.Add("remo", "Nature Remo", remo.NewIntegration(remo.New(token)))
	}
	dir := os.Getenv("HOME_ASSISTANT_DATA")
	if dir == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return nil, nil, err
		}
		dir = filepath.Join(config, "home-assistant")
	}
	connections := openConnections(hub, filepath.Join(dir, "connections.json"), kinds)
	// 登録を読めなくても、Nature Remo の家電は使えるようにする。
	if err := connections.Err(); err != nil {
		log.Println(err)
	}
	return hub, connections, nil
}
