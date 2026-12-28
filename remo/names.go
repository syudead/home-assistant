package remo

import (
	"slices"

	"github.com/syudead/home-assistant/device"
)

type mode struct{ api, common, name string }

// modes は Nature API の運転モードと共通 I/F の対応です。画面に出す順に並べています。
var modes = []mode{
	{"warm", device.ModeHeat, "暖房"},
	{"cool", device.ModeCool, "冷房"},
	{"dry", device.ModeDry, "除湿"},
	{"blow", device.ModeFan, "送風"},
	{"auto", device.ModeAuto, "自動"},
}

func findMode(match func(mode) bool, fallback string) mode {
	if i := slices.IndexFunc(modes, match); i >= 0 {
		return modes[i]
	}
	return mode{fallback, fallback, fallback}
}

func commonMode(api string) string {
	return findMode(func(m mode) bool { return m.api == api }, api).common
}

func modeName(api string) string {
	return findMode(func(m mode) bool { return m.api == api }, api).name
}

func apiMode(common string) string {
	return findMode(func(m mode) bool { return m.common == common }, common).api
}

// buttonInfo は Nature API のボタン名に、表示名と役割を付けます。
type buttonInfo struct {
	api, name string
	role      device.Role
	group     string
}

var lightButtons = []buttonInfo{
	{api: "on", name: "点灯"},
	{api: "off", name: "消灯"},
	{api: "onoff", name: "点灯/消灯", role: device.RolePower},
	{api: "on-100", name: "全灯"},
	{api: "on-favorite", name: "お気に入り"},
	{api: "night", name: "常夜灯"},
	{api: "bright-up", name: "明るく"},
	{api: "bright-down", name: "暗く"},
	{api: "colortemp-up", name: "白く"},
	{api: "colortemp-down", name: "暖かく"},
}

// airconButtons は、エアコンで値を指定できない操作の表示名です。
var airconButtons = map[string]string{
	"airdir-swing": "風向スイング",
	"airdir-tilt":  "風向を変える",
}

var tvInputs = map[string]string{"t": "地デジ", "bs": "BS", "cs": "CS"}

const (
	groupChannel  = "チャンネル番号"
	groupMenu     = "メニュー操作"
	groupPlayback = "再生と録画"
	groupOther    = "その他"
)

var tvButtons = []buttonInfo{
	{api: "power", name: "電源", role: device.RolePower},
	{api: "select-input-src", name: "入力切替", role: device.RoleInput},
	{api: "mute", name: "消音", role: device.RoleMute},
	{api: "vol-down", name: "音量を下げる", role: device.RoleVolumeDown},
	{api: "vol-up", name: "音量を上げる", role: device.RoleVolumeUp},
	{api: "ch-down", name: "前のチャンネル", role: device.RoleChannelDown},
	{api: "ch-up", name: "次のチャンネル", role: device.RoleChannelUp},
	{api: "input-terrestrial", name: "地デジ"},
	{api: "input-bs", name: "BS"},
	{api: "input-cs", name: "CS"},
	{api: "ch-1", name: "1ch", group: groupChannel},
	{api: "ch-2", name: "2ch", group: groupChannel},
	{api: "ch-3", name: "3ch", group: groupChannel},
	{api: "ch-4", name: "4ch", group: groupChannel},
	{api: "ch-5", name: "5ch", group: groupChannel},
	{api: "ch-6", name: "6ch", group: groupChannel},
	{api: "ch-7", name: "7ch", group: groupChannel},
	{api: "ch-8", name: "8ch", group: groupChannel},
	{api: "ch-9", name: "9ch", group: groupChannel},
	{api: "ch-10", name: "10ch", group: groupChannel},
	{api: "ch-11", name: "11ch", group: groupChannel},
	{api: "ch-12", name: "12ch", group: groupChannel},
	{api: "up", name: "上", role: device.RoleUp, group: groupMenu},
	{api: "left", name: "左", role: device.RoleLeft, group: groupMenu},
	{api: "ok", name: "決定", role: device.RoleOK, group: groupMenu},
	{api: "right", name: "右", role: device.RoleRight, group: groupMenu},
	{api: "down", name: "下", role: device.RoleDown, group: groupMenu},
	{api: "back", name: "戻る", group: groupMenu},
	{api: "home", name: "ホーム", group: groupMenu},
	{api: "tv-schedule", name: "番組表", group: groupMenu},
	{api: "menu", name: "メニュー", group: groupMenu},
	{api: "tool", name: "ツール", group: groupMenu},
	{api: "exit", name: "終了", group: groupMenu},
	{api: "rewind-10-sec", name: "10秒戻す", group: groupPlayback},
	{api: "play", name: "再生", group: groupPlayback},
	{api: "forward-30-sec", name: "30秒送る", group: groupPlayback},
	{api: "prev", name: "前へ", group: groupPlayback},
	{api: "pause", name: "一時停止", group: groupPlayback},
	{api: "next", name: "次へ", group: groupPlayback},
	{api: "stop", name: "停止", group: groupPlayback},
	{api: "record", name: "録画", group: groupPlayback},
	{api: "rec-list", name: "録画リスト", group: groupPlayback},
	{api: "blue", name: "青", group: groupOther},
	{api: "red", name: "赤", group: groupOther},
	{api: "green", name: "緑", group: groupOther},
	{api: "yellow", name: "黄", group: groupOther},
	{api: "d", name: "d データ", group: groupOther},
	{api: "program-info", name: "番組情報", group: groupOther},
	{api: "display", name: "画面表示", group: groupOther},
	{api: "select-audio", name: "音声切替", group: groupOther},
	{api: "clear-sound", name: "クリア音声", group: groupOther},
}

// fromButtons は known の順に並べます。知らないボタンは、API の名前のまま最後に置きます。
func fromButtons(kind string, buttons []Button, known []buttonInfo, otherGroup string) []device.Button {
	var out []device.Button
	for _, k := range known {
		if slices.Contains(buttons, Button{Name: k.api}) {
			out = append(out, device.Button{ID: kind + ":" + k.api, Name: k.name, Role: k.role, Group: k.group})
		}
	}
	for _, b := range buttons {
		if !slices.ContainsFunc(known, func(k buttonInfo) bool { return k.api == b.Name }) {
			out = append(out, device.Button{ID: kind + ":" + b.Name, Name: b.Name, Group: otherGroup})
		}
	}
	return out
}
