// paneltest は、模擬の家電で iPad の画面を開くためのものです。実際の家電は動きません。
//
//	go run ./web/paneltest [-addr 127.0.0.1:8124] [-voice 127.0.0.1:8765]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/device/devicetest"
	"github.com/syudead/home-assistant/web"
)

// recorder は、録画の一覧だけを足した模擬の機器です。
type recorder struct{ *devicetest.Fake }

func (recorder) Browse(context.Context, device.Device, device.Query) (device.Page, error) {
	return device.Page{Total: 3, Entries: []device.Entry{
		{ID: "r1", Title: "年末の料理番組", Seconds: 3240, ResumeSeconds: 1800},
		{ID: "r2", Title: "金曜のドラマ 第9話 とても長い題名がついている回の再放送", Seconds: 3240, ResumeSeconds: 780},
		{ID: "r3", Title: "山の自然紀行", Seconds: 3000},
	}}, nil
}

func options(names ...string) (out []device.Option) {
	for i := 0; i < len(names); i += 2 {
		out = append(out, device.Option{ID: names[i], Name: names[i+1]})
	}
	return out
}

func buttons(kind string, names ...string) (out []device.Button) {
	for _, n := range names {
		out = append(out, device.Button{ID: kind + ":" + n, Name: n})
	}
	return out
}

func home(dimmable bool) *devicetest.Fake {
	temp, room, humidity := 23.0, 22.4, 48.0
	var temps []float64
	for t := 16.0; t <= 30; t += 0.5 {
		temps = append(temps, t)
	}
	fans := options("auto", "自動", "1", "1", "2", "2", "3", "3")
	mode := func(id, name string, temps []float64) device.ClimateMode {
		return device.ClimateMode{Option: device.Option{ID: id, Name: name}, Temps: temps, Fans: fans, DirsV: options("auto", "自動", "swing", "スイング")}
	}
	climate := func() *device.Climate {
		return &device.Climate{Mode: "heat", Temp: &temp, Fan: "auto", DirV: "auto", TempUnit: "℃", Modes: []device.ClimateMode{
			mode("heat", "暖房", temps), mode("cool", "冷房", temps), mode("dry", "除湿", nil), mode("fan", "送風", nil)}}
	}
	light := device.Device{ID: "light", Name: "照明", Certainty: device.Estimated, Power: &device.Power{On: true},
		Buttons: buttons("light", "全灯", "お気に入り", "常夜灯", "明るく", "暗く")}
	if dimmable {
		light.Certainty, light.Brightness = device.Confirmed, &device.Brightness{Percent: 70}
	}
	remote := []device.Button{
		{ID: "in", Name: "入力切換", Role: device.RoleInput}, {ID: "mute", Name: "消音", Role: device.RoleMute},
		{ID: "vd", Name: "音量を下げる", Role: device.RoleVolumeDown}, {ID: "vu", Name: "音量を上げる", Role: device.RoleVolumeUp},
		{ID: "cd", Name: "前のチャンネル", Role: device.RoleChannelDown}, {ID: "cu", Name: "次のチャンネル", Role: device.RoleChannelUp},
		{ID: "u", Name: "上", Role: device.RoleUp}, {ID: "d", Name: "下", Role: device.RoleDown}, {ID: "l", Name: "左", Role: device.RoleLeft},
		{ID: "r", Name: "右", Role: device.RoleRight}, {ID: "ok", Name: "決定", Role: device.RoleOK}, {ID: "back", Name: "戻る"}, {ID: "home", Name: "ホーム"},
		{ID: "gr", Name: "地デジ", Group: "放送"}, {ID: "cs", Name: "CS", Group: "放送"}, {ID: "yt", Name: "YouTube", Group: "アプリ"}, {ID: "nf", Name: "Netflix", Group: "アプリ"}}
	return &devicetest.Fake{List: []device.Device{
		{ID: "ac", Name: "居間のエアコン", Certainty: device.Estimated, Power: &device.Power{On: true}, Climate: climate()},
		{ID: "ac2", Name: "寝室のエアコン", Certainty: device.Estimated, Power: &device.Power{}, Climate: climate()},
		{ID: "fan", Name: "扇風機", Certainty: device.Unknown, Buttons: buttons("signal", "電源", "風量", "首振り")},
		light,
		{ID: "irtv", Name: "テレビ(赤外線)", Certainty: device.Unknown, Buttons: remote[:6]},
		{ID: "tv", Name: "テレビ", Certainty: device.Confirmed, Power: &device.Power{On: true}, Volume: &device.Volume{Level: 18, Max: 60},
			CurrentChannel: &device.Channel{ID: "gr-1", Number: "1", Name: "総合", Program: "夜のニュース"}, OpensURL: true, Buttons: remote},
		{ID: "diga", Name: "レコーダー", Certainty: device.Unknown, HasLibrary: true, Buttons: buttons("d", "電源", "再生", "停止")},
		{ID: "remo", Name: "居間", Measurements: []device.Measurement{
			{Name: "温度", Value: &room, Unit: "℃", At: time.Now()}, {Name: "湿度", Value: &humidity, Unit: "%", At: time.Now()}}},
	}}
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8124", "待ち受けるアドレス")
	relay := flag.String("voice", "", "声の中継のアドレス")
	dimmable := flag.Bool("dimmable", true, "明るさを数字で変えられる照明にする")
	flag.Parse()
	var voice func(context.Context) (net.Conn, error)
	if *relay != "" {
		voice = func(ctx context.Context) (net.Conn, error) { return new(net.Dialer).DialContext(ctx, "tcp", *relay) }
	}
	fake := home(*dimmable)
	hub := device.NewHub()
	hub.Add("fake", "模擬", recorder{fake})
	mux := http.NewServeMux()
	mux.Handle("/", web.New(hub, nil, "", voice).Handler())
	mux.HandleFunc("GET /sent", func(w http.ResponseWriter, _ *http.Request) { // 送られた操作を試験から見る
		for _, s := range fake.Sends {
			fmt.Fprintf(w, "%s %+v\n", s.ID, s.Command)
		}
	})
	log.Fatal(http.ListenAndServe(*addr, mux))
}
