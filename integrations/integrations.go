// Package integrations は、使う連携部を環境変数から組み立てます。
// 新しい連携部を足すときに変えるのは、ここだけです。
package integrations

import (
	"errors"
	"os"
	"strings"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/remo"
)

// FromEnv は、設定のある連携部をすべてつないだ Hub を返します。
func FromEnv() (*device.Hub, error) {
	hub := device.NewHub()
	found := false
	if token := strings.TrimSpace(os.Getenv("NATURE_REMO_TOKEN")); token != "" {
		hub.Add("remo", "Nature Remo", remo.NewIntegration(remo.New(token)))
		found = true
	}
	if !found {
		return nil, errors.New("つなぐ機器の設定がありません。Nature Remo を使うなら環境変数 NATURE_REMO_TOKEN を設定してください")
	}
	return hub, nil
}
