// Package integrations は、使う連携部を環境変数から組み立てます。
// 新しい連携部を足すときに変えるのは、ここだけです。
package integrations

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/syudead/home-assistant/androidtv"
	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/diga"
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
	if host := strings.TrimSpace(os.Getenv("ANDROIDTV_HOST")); host != "" {
		name := cmp.Or(os.Getenv("ANDROIDTV_NAME"), "Android TV")
		in, err := androidtv.NewIntegration(name, host, strings.TrimSpace(os.Getenv("ANDROIDTV_CREDENTIAL")))
		if err != nil {
			return nil, fmt.Errorf("環境変数 ANDROIDTV_CREDENTIAL を homectl pair-tv で作り直してください: %w", err)
		}
		hub.Add("androidtv", name, in)
		found = true
	}
	if host := strings.TrimSpace(os.Getenv("DIGA_HOST")); host != "" {
		name := cmp.Or(os.Getenv("DIGA_NAME"), "DIGA")
		hub.Add("diga", name, diga.NewIntegration(name, host))
		found = true
	}
	if !found {
		return nil, errors.New("つなぐ機器の設定がありません。環境変数 NATURE_REMO_TOKEN、ANDROIDTV_HOST、DIGA_HOST のどれかを設定してください")
	}
	return hub, nil
}
