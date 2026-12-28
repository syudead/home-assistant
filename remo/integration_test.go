package remo

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
)

const appliancesJSON = `[
 {"id":"ac1","type":"AC","nickname":"エアコン","signals":[],"tv":null,"light":null,
  "settings":{"temp":"28","temp_unit":"c","mode":"cool","vol":"auto","dir":"swing","dirh":"","button":""},
  "aircon":{"tempUnit":"c","range":{"fixedButtons":["power-off","airdir-swing"],"modes":{
    "auto":{"temp":["1","0","-1"],"vol":["auto"],"dir":[""],"dirh":[""]},
    "blow":{"temp":[""],"vol":["1","auto"],"dir":["auto","swing"],"dirh":[""]},
    "cool":{"temp":["26","26.5","28"],"vol":["1","auto"],"dir":["auto","swing"],"dirh":[""]},
    "warm":{"temp":["20","21","22"],"vol":["1","auto"],"dir":["auto","swing"],"dirh":[""]}}}}},
 {"id":"ac2","type":"AC","nickname":"停止中","signals":[],
  "settings":{"temp":"20","temp_unit":"c","mode":"warm","vol":"auto","dir":"","dirh":"","button":"power-off"},
  "aircon":{"tempUnit":"c","range":{"fixedButtons":["airdir-swing"],"modes":{"warm":{"temp":["20","21"],"vol":["auto"],"dir":[""],"dirh":[""]}}}}},
 {"id":"li1","type":"LIGHT","nickname":"照明","settings":null,"aircon":null,"signals":[{"id":"sig0","name":"追加"}],
  "light":{"buttons":[{"name":"on"},{"name":"off"},{"name":"on-100"},{"name":"mystery"}],"state":{"power":"on"}}},
 {"id":"li2","type":"LIGHT","nickname":"トグル照明","signals":[],"light":{"buttons":[{"name":"onoff"}]}},
 {"id":"tv1","type":"TV","nickname":"テレビ","signals":[],"tv":{"buttons":[{"name":"vol-up"},{"name":"power"}],"state":{"input":"t"}}},
 {"id":"ir1","type":"IR","nickname":"扇風機","signals":[{"id":"sig1","name":"電源"}]}]`

const devicesJSON = `[{"id":"d1","name":"リビング","newest_events":{
 "te":{"val":21.5,"created_at":"2026-01-01T00:00:00Z"},"mo":{"val":1,"created_at":"2026-01-01T00:00:00Z"}}}]`

func setup(t *testing.T) (*device.Hub, *[]string) {
	posts := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case r.Method == http.MethodPost:
			r.ParseForm()
			*posts = append(*posts, r.URL.Path+" "+r.PostForm.Encode())
			if strings.HasSuffix(r.URL.Path, "/light") {
				io.WriteString(w, `{"power":"off","last_button":"off"}`)
			} else {
				io.WriteString(w, `{"temp":"22","temp_unit":"c","mode":"warm","vol":"auto","button":""}`)
			}
		case r.URL.Path == "/1/appliances":
			io.WriteString(w, appliancesJSON)
		case r.URL.Path == "/1/devices":
			io.WriteString(w, devicesJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := New("tok")
	c.BaseURL = srv.URL
	hub := device.NewHub()
	hub.Add("remo", "Nature Remo", NewIntegration(c))
	return hub, posts
}

func ptr[T any](v T) *T { return &v }

func TestSendsExpectedRequest(t *testing.T) {
	const ac = "/1/appliances/ac1/aircon_settings air_direction=swing&air_direction_h=&air_volume=auto&"
	climate := func(c device.ClimateChange) device.Command { return device.Command{Climate: &c} }
	for _, tc := range []struct {
		name, id string
		cmd      device.Command
		want     string
	}{
		{"照明のオフ", "li1", device.Command{Power: ptr(false)}, "/1/appliances/li1/light button=off"},
		{"照明のボタン", "li1", device.Command{Button: "light:on-100"}, "/1/appliances/li1/light button=on-100"},
		{"照明に足した信号", "li1", device.Command{Button: "signal:sig0"}, "/1/signals/sig0/send "},
		{"テレビ", "tv1", device.Command{Button: "tv:power"}, "/1/appliances/tv1/tv button=power"},
		{"信号", "ir1", device.Command{Button: "signal:sig1"}, "/1/signals/sig1/send "},
		{"指定しない項目は引き継ぐ", "ac1", climate(device.ClimateChange{Temp: ptr(26.5)}), ac + "button=&operation_mode=cool&temperature=26.5&temperature_unit=c"},
		{"今の28度は暖房の範囲外なので空", "ac1", climate(device.ClimateChange{Mode: "heat"}), ac + "button=&operation_mode=warm&temperature=&temperature_unit=c"},
		{"停止", "ac1", device.Command{Power: ptr(false)}, ac + "button=power-off&operation_mode=cool&temperature=28&temperature_unit=c"},
		{"運転開始と設定", "ac2", device.Command{Power: ptr(true), Climate: &device.ClimateChange{Temp: ptr(21.0)}},
			"/1/appliances/ac2/aircon_settings air_direction=&air_direction_h=&air_volume=auto&button=&operation_mode=warm&temperature=21&temperature_unit=c"},
		{"停止中の設定変更で電源を入れない", "ac2", climate(device.ClimateChange{Temp: ptr(21.0)}), ""},
		{"エアコンのボタン", "ac1", device.Command{Button: "aircon:airdir-swing"}, ac + "button=airdir-swing&operation_mode=cool&temperature=28&temperature_unit=c"},
		{"停止中のボタンで電源を入れない", "ac2", device.Command{Button: "aircon:airdir-swing"}, ""},
		{"範囲外の温度", "ac1", climate(device.ClimateChange{Temp: ptr(99.0)}), ""},
		{"センサー", "d1", device.Command{Power: ptr(true)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub, posts := setup(t)
			_, err := hub.Send(context.Background(), "remo:"+tc.id, tc.cmd)
			if got := strings.Join(*posts, "|"); got != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("got  %q, %v\nwant %q", got, err, tc.want)
			}
		})
	}
}

func TestDevices(t *testing.T) {
	hub, _ := setup(t)
	s := hub.State(context.Background(), false)
	if len(s.Errors) != 0 || len(s.Devices) != 7 {
		t.Fatalf("%+v", s)
	}
	ac, light, toggle, tv, sensor := s.Devices[0], s.Devices[2], s.Devices[3], s.Devices[4], s.Devices[6]

	var modes []string
	for _, m := range ac.Climate.Modes {
		modes = append(modes, m.Name)
	}
	auto, _ := ac.Climate.FindMode("auto")
	fan, _ := ac.Climate.FindMode("fan")
	if strings.Join(modes, " ") != "暖房 冷房 送風 自動" || !auto.TempRelative || auto.Temps[0] != -1 || len(fan.Temps) != 0 {
		t.Errorf("運転モード: %+v", ac.Climate.Modes)
	}
	if ac.Certainty != device.Estimated || !ac.Power.On || s.Devices[1].Power.On {
		t.Errorf("エアコンの電源: %+v", ac)
	}
	if light.Certainty != device.Estimated || !light.Power.On || len(light.Buttons) != 3 || light.Buttons[0].Name != "全灯" || light.Buttons[1].Name != "mystery" {
		t.Errorf("照明: %+v", light)
	}
	if toggle.Power != nil || toggle.Buttons[0].Role != device.RolePower {
		t.Errorf("切り替えボタンしかない照明: %+v", toggle)
	}
	if tv.Certainty != device.Unknown || tv.Buttons[0].Role != device.RolePower || tv.Buttons[1].Role != device.RoleVolumeUp {
		t.Errorf("テレビ: %+v", tv)
	}
	if m := sensor.Measurements; sensor.Controllable() || *m[0].Value != 21.5 || m[0].Unit != "℃" || m[1].Value != nil {
		t.Errorf("センサー: %+v", m)
	}
}

func TestStateReflectsOperation(t *testing.T) {
	hub, _ := setup(t)
	light, err := hub.Send(context.Background(), "remo:li1", device.Command{Power: ptr(false)})
	if err != nil || light.Power.On {
		t.Errorf("%+v, %v", light, err)
	}
	ac, err := hub.Send(context.Background(), "remo:ac1", device.Command{Climate: &device.ClimateChange{Mode: "heat", Temp: ptr(22.0)}})
	if err != nil || ac.Climate.Mode != "heat" || *ac.Climate.Temp != 22 {
		t.Errorf("%+v, %v", ac, err)
	}
}

func TestAPIErrors(t *testing.T) {
	for status, want := range map[int]string{401: "アクセストークン", 429: "解除予定", 500: "boom"} {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("X-Rate-Limit-Reset", "1797947120")
			http.Error(w, "boom", status)
		}))
		c := New("tok")
		c.BaseURL = srv.URL
		_, err := c.PressLight(context.Background(), "x", "on")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), want) || calls != 1 {
			t.Errorf("%d: err = %v, calls = %d", status, err, calls)
		}
	}
}
