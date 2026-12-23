package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/device/devicetest"
)

// exec は模擬の機器に対してコマンドを実行し、出力と送信された操作を返します。
func exec(t *testing.T, fake *devicetest.Fake, args string) (string, string, error) {
	t.Helper()
	hub := device.NewHub()
	hub.Add("fake", "模擬", fake)
	var out strings.Builder
	err := run(context.Background(), hub, strings.Fields(args), &out)
	var sent []string
	for _, s := range fake.Sends {
		cmd, _ := json.Marshal(s.Command)
		sent = append(sent, s.ID+" "+string(cmd))
	}
	return out.String(), strings.Join(sent, "|"), err
}

func fake() *devicetest.Fake {
	f := devicetest.New()
	temp := 20.0
	options := []device.Option{{ID: "auto", Name: "自動"}, {ID: "1", Name: "1"}}
	f.List = append(f.List,
		device.Device{ID: "ac", Name: "エアコン", Certainty: device.Estimated, Power: &device.Power{},
			Climate: &device.Climate{Mode: "heat", Temp: &temp, TempUnit: "℃", Modes: []device.ClimateMode{
				{Option: device.Option{ID: "heat", Name: "暖房"}, Temps: []float64{20, 21}, Fans: options},
				{Option: device.Option{ID: "cool", Name: "冷房"}, Temps: []float64{26, 27}, Fans: options},
			}}},
		device.Device{ID: "s", Name: "エアコン", Measurements: []device.Measurement{{Name: "人感"}}}, // 測定だけの同名の機器
		device.Device{ID: "x1", Name: "重複", Power: &device.Power{}},
		device.Device{ID: "x2", Name: "重複", Power: &device.Power{}},
	)
	return f
}

func TestSends(t *testing.T) {
	for args, want := range map[string]string{
		"power 調光ランプ off":               `lamp {"power":false}`,
		"power fake:x1 on":              `x1 {"power":true}`,
		"brightness 調光ランプ 70%":          `lamp {"brightness":70}`,
		"press ブラインド 開ける":               `blind {"button":"o"}`,
		"climate 床暖房 -temp 22":          `heater {"climate":{"temp":22}}`,
		"climate エアコン -mode 冷房 -fan 自動": `ac {"power":true,"climate":{"mode":"cool","fan":"auto"}}`,
		"climate エアコン -temp 21":         `ac {"power":true,"climate":{"temp":21}}`,
	} {
		t.Run(args, func(t *testing.T) {
			_, sent, err := exec(t, fake(), args)
			if err != nil || sent != want {
				t.Errorf("got %s, %v\nwant %s", sent, err, want)
			}
		})
	}
}

func TestRejectsBeforeSending(t *testing.T) {
	for args, want := range map[string]string{
		"climate エアコン -temp 99":  "指定できる値: 20, 21",
		"climate エアコン -mode foo": "heat(暖房), cool(冷房)",
		"climate エアコン":           "操作の内容",
		"climate エアコン -fan 1 22": "余分な引数",
		"climate 調光ランプ -temp 22": "対応していません",
		"power 床暖房 off":          "対応していません",
		"power エアコン toggle":      "on か off",
		"press ブラインド 閉じる":        "候補: o(開ける), c(閉める)",
		"power 重複 on":            "fake:x1(重複), fake:x2(重複)",
		"power なし on":            "見つかりません",
		"bogus":                  "不明なコマンド",
	} {
		t.Run(args, func(t *testing.T) {
			_, sent, err := exec(t, fake(), args)
			if err == nil || !strings.Contains(err.Error(), want) || sent != "" {
				t.Errorf("err = %v, sent = %s, want %q", err, sent, want)
			}
		})
	}
}

func TestList(t *testing.T) {
	out, _, err := exec(t, fake(), "list")
	for _, want := range []string{"調光ランプ  (fake:lamp)", "状態: オン 明るさ=40%", "モード floor(床): 温度[21 21.5 22]", "ボタン: 開ける  (o)", "CO2: 640ppm", "オフ モード=暖房 温度=20℃ (推定)", "人感: 最終検知"} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("%q がない: %v\n%s", want, err, out)
		}
	}
	f := fake()
	f.Err = errors.New("故障")
	if _, _, err := exec(t, f, "list"); err == nil || !strings.Contains(err.Error(), "模擬") {
		t.Errorf("どの連携部の不調か分からない: %v", err)
	}
}
