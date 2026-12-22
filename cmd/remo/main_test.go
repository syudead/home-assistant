package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/remo"
)

const appliancesJSON = `[
 {"id":"ac1","type":"AC","nickname":"エアコン","signals":[],"tv":null,"light":null,
  "settings":{"temp":"28","temp_unit":"c","mode":"cool","vol":"auto","dir":"swing","dirh":"","button":"power-off"},
  "aircon":{"tempUnit":"c","range":{"fixedButtons":["power-off"],"modes":{
    "cool":{"temp":["26","27","28"],"vol":["1","auto"],"dir":["auto","swing"],"dirh":[""]},
    "warm":{"temp":["20","21","22"],"vol":["1","auto"],"dir":["auto","swing"],"dirh":[""]}}}}},
 {"id":"li1","type":"LIGHT","nickname":"照明","settings":null,"aircon":null,"signals":[],
  "light":{"buttons":[{"name":"on"},{"name":"off"}]}},
 {"id":"tv1","type":"TV","nickname":"テレビ","signals":[],"tv":{"buttons":[{"name":"power"}]}},
 {"id":"ir1","type":"IR","nickname":"扇風機","signals":[{"id":"sig1","name":"電源"}]},
 {"id":"ir2","type":"IR","nickname":"重複","signals":[]},
 {"id":"ir3","type":"IR","nickname":"重複","signals":[]}]`

const devicesJSON = `[{"id":"d1","name":"リビング","firmware_version":"Remo/1.0",
 "newest_events":{"te":{"val":21.5,"created_at":"2026-12-22T00:00:00Z"}}}]`

type post struct {
	path string
	form url.Values
}

// exec はモック API に対してコマンドを実行し、出力と送信された POST を返します。
func exec(t *testing.T, args ...string) (string, []post, error) {
	t.Helper()
	var posts []post
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case r.Method == http.MethodPost:
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			posts = append(posts, post{r.URL.Path, r.PostForm})
			io.WriteString(w, `{"temp":"22","mode":"warm","vol":"auto","button":""}`)
		case r.URL.Path == "/1/appliances":
			io.WriteString(w, appliancesJSON)
		case r.URL.Path == "/1/devices":
			io.WriteString(w, devicesJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := remo.New("tok")
	c.BaseURL = srv.URL
	var out strings.Builder
	err := run(context.Background(), c, args, &out)
	return out.String(), posts, err
}

func TestSendsExpectedRequest(t *testing.T) {
	for _, tc := range []struct {
		args, path, form string
	}{
		{"light 照明 on", "/1/appliances/li1/light", "button=on"},
		{"tv テレビ power", "/1/appliances/tv1/tv", "button=power"},
		{"signal 扇風機 電源", "/1/signals/sig1/send", ""},
		{"light li1 off", "/1/appliances/li1/light", "button=off"},
		// 指定しない項目は現在値を引き継ぐ
		{"aircon エアコン -temp 26", "/1/appliances/ac1/aircon_settings",
			"air_direction=swing&air_direction_h=&air_volume=auto&button=&operation_mode=cool&temperature=26&temperature_unit=c"},
		// 現在の28度は暖房の範囲外なので空で送る
		{"aircon エアコン -mode warm", "/1/appliances/ac1/aircon_settings",
			"air_direction=swing&air_direction_h=&air_volume=auto&button=&operation_mode=warm&temperature=&temperature_unit=c"},
		{"aircon エアコン -off", "/1/appliances/ac1/aircon_settings",
			"air_direction=swing&air_direction_h=&air_volume=auto&button=power-off&operation_mode=cool&temperature=28&temperature_unit=c"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			_, posts, err := exec(t, strings.Fields(tc.args)...)
			if err != nil {
				t.Fatal(err)
			}
			if len(posts) != 1 || posts[0].path != tc.path || posts[0].form.Encode() != tc.form {
				t.Errorf("got %+v\nwant %s %s", posts, tc.path, tc.form)
			}
		})
	}
}

func TestRejectsBeforeSending(t *testing.T) {
	for args, want := range map[string]string{
		"aircon エアコン -temp 99":  "指定できる値: 26, 27, 28",
		"aircon エアコン -mode foo": "cool, warm",
		"aircon エアコン":           "変更内容",
		"aircon エアコン -off 22":   "余分な引数",
		"aircon 照明 -off":        "エアコンとして登録されていません",
		"light 照明 blink":        "候補: on, off",
		"light テレビ on":          "light として登録されていません",
		"signal 重複 電源":          "複数あります",
		"tv なし power":           "見つかりません",
		"bogus":                 "不明なコマンド",
	} {
		t.Run(args, func(t *testing.T) {
			_, posts, err := exec(t, strings.Fields(args)...)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
			if len(posts) != 0 {
				t.Errorf("送信されてしまった: %+v", posts)
			}
		})
	}
}

func TestLists(t *testing.T) {
	out, _, err := exec(t, "devices")
	if err != nil || !strings.Contains(out, "温度: 21.5℃") {
		t.Errorf("devices: %q, %v", out, err)
	}
	out, _, err = exec(t, "appliances")
	if err != nil || !strings.Contains(out, "停止中") || !strings.Contains(out, "ボタン: on, off") || !strings.Contains(out, "信号: 電源") {
		t.Errorf("appliances: %q, %v", out, err)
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
		c := remo.New("tok")
		c.BaseURL = srv.URL
		_, err := c.PressLight(context.Background(), "x", "on")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), want) || calls != 1 {
			t.Errorf("%d: err = %v, calls = %d", status, err, calls)
		}
	}
}
