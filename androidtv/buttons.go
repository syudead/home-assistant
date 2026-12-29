package androidtv

import (
	"strconv"

	"github.com/syudead/home-assistant/device"
)

// キーの番号は Android の KeyEvent と同じです。
// https://developer.android.com/reference/android/view/KeyEvent
const (
	keyPower      = 26
	keyVolumeUp   = 24
	keyVolumeDown = 25
)

var apps = map[string]string{
	"youtube":     "https://www.youtube.com",
	"netflix":     "https://www.netflix.com/title",
	"prime-video": "https://app.primevideo.com",
}

// channel は地デジのチャンネルです。リモコンの「地デジ」と番号のキーで選びます。
// BS は、AQUOS(4T-C48CQ1)が BS のキー(237 と 238)に反応しなかったので、選べるようにしていません。
type channel struct {
	device.Option
	number int
}

const keyTerrestrial = 236

// 押すとチャンネルが変わりうるキー。
var tuneKeys = append([]int{keyTerrestrial, 166, 167, 239}, numberKeys...)

var numberKeys = []int{8, 9, 10, 11, 12, 13, 14, 15, 16, 7, 227, 228} // リモコンの 1〜12

var channels = func() []channel {
	var out []channel
	for i, key := range numberKeys {
		n := strconv.Itoa(i + 1)
		out = append(out, channel{device.Option{ID: "gr-" + n, Name: "地デジ " + n}, key})
	}
	return out
}()

var buttons = func() []device.Button {
	key := func(code int, name string, role device.Role, group string) device.Button {
		return device.Button{ID: "key:" + strconv.Itoa(code), Name: name, Role: role, Group: group}
	}
	out := []device.Button{
		key(178, "入力切換", device.RoleInput, ""),
		key(164, "消音", device.RoleMute, ""),
		key(keyVolumeDown, "音量を下げる", device.RoleVolumeDown, ""),
		key(keyVolumeUp, "音量を上げる", device.RoleVolumeUp, ""),
		key(167, "前のチャンネル", device.RoleChannelDown, ""),
		key(166, "次のチャンネル", device.RoleChannelUp, ""),
		key(19, "上", device.RoleUp, ""),
		key(20, "下", device.RoleDown, ""),
		key(21, "左", device.RoleLeft, ""),
		key(22, "右", device.RoleRight, ""),
		key(23, "決定", device.RoleOK, ""),
		key(4, "戻る", "", ""),
		key(3, "ホーム", "", ""),
	}
	const tv = "放送"
	out = append(out, key(keyTerrestrial, "地デジ", "", tv), key(239, "CS", "", tv))
	for i, code := range numberKeys {
		out = append(out, key(code, strconv.Itoa(i+1), "", tv))
	}
	out = append(out,
		key(172, "番組表", "", tv), key(230, "dデータ", "", tv), key(165, "画面表示", "", tv),
		key(186, "青", "", tv), key(183, "赤", "", tv), key(184, "緑", "", tv), key(185, "黄", "", tv),
	)
	const input = "入力"
	for i := range 4 {
		out = append(out, key(243+i, "HDMI "+strconv.Itoa(i+1), "", input))
	}
	const play = "再生"
	out = append(out,
		key(89, "早戻し", "", play), key(85, "再生/一時停止", "", play), key(90, "早送り", "", play),
		key(88, "前へ", "", play), key(86, "停止", "", play), key(87, "次へ", "", play),
	)
	const app = "アプリ"
	return append(out,
		device.Button{ID: "app:youtube", Name: "YouTube", Group: app},
		device.Button{ID: "app:netflix", Name: "Netflix", Group: app},
		device.Button{ID: "app:prime-video", Name: "Prime Video", Group: app},
	)
}()
