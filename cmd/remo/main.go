// remo は Nature Remo をコマンドラインから操作します。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/syudead/home-assistant/remo"
)

const usage = `使い方:
  remo devices                      Remo 本体とセンサー値を表示
  remo appliances                   家電と、使えるボタン・信号を表示
  remo aircon <家電> [オプション]   エアコンを操作 (停止中なら電源が入る)
      -mode warm  -temp 22  -vol auto  -dir auto  -dirh auto
      -off        停止
  remo light  <家電> <ボタン>       照明のボタンを押す
  remo tv     <家電> <ボタン>       テレビのボタンを押す
  remo signal <家電> <信号>         学習済みの赤外線信号を送る

<家電> と <信号> は名前か ID で指定します。
環境変数 NATURE_REMO_TOKEN にアクセストークンを設定してください。
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return
	}
	token := strings.TrimSpace(os.Getenv("NATURE_REMO_TOKEN"))
	if token == "" {
		fmt.Fprintln(os.Stderr, "エラー: 環境変数 NATURE_REMO_TOKEN が設定されていません")
		os.Exit(1)
	}
	if err := run(ctx, remo.New(token), args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, c *remo.Client, args []string, w io.Writer) error {
	cmd, args := args[0], args[1:]
	switch cmd {
	case "devices":
		return showDevices(ctx, c, w)
	case "appliances":
		return showAppliances(ctx, c, w)
	case "aircon":
		return aircon(ctx, c, args, w)
	case "light", "tv", "signal":
		return press(ctx, c, cmd, args, w)
	}
	return fmt.Errorf("不明なコマンド %q\n\n%s", cmd, usage)
}

func showDevices(ctx context.Context, c *remo.Client, w io.Writer) error {
	devices, err := c.Devices(ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		fmt.Fprintf(w, "%s  (%s, %s)\n", d.Name, d.FirmwareVersion, d.ID)
		for _, s := range []struct{ key, label, unit string }{
			{"te", "温度", "℃"}, {"hu", "湿度", "%"}, {"il", "照度", ""},
		} {
			if v, ok := d.NewestEvents[s.key]; ok {
				fmt.Fprintf(w, "  %s: %g%s  (%s)\n", s.label, v.Value, s.unit, v.CreatedAt.Local().Format("01/02 15:04"))
			}
		}
		if v, ok := d.NewestEvents["mo"]; ok {
			fmt.Fprintf(w, "  人感: 最終検知 %s\n", v.CreatedAt.Local().Format("01/02 15:04"))
		}
	}
	return nil
}

func showAppliances(ctx context.Context, c *remo.Client, w io.Writer) error {
	list, err := c.Appliances(ctx)
	if err != nil {
		return err
	}
	for _, a := range list {
		fmt.Fprintf(w, "[%s] %s  (%s)\n", a.Type, a.Nickname, a.ID)
		if a.Settings != nil {
			fmt.Fprintf(w, "  状態: %s\n", describe(*a.Settings))
		}
		if a.Aircon != nil {
			modes := a.Aircon.Range.Modes
			for _, name := range slices.Sorted(maps.Keys(modes)) {
				m := modes[name]
				fmt.Fprintf(w, "  モード %s: 温度[%s] 風量[%s]\n", name, strings.Join(m.Temp, " "), strings.Join(m.Vol, " "))
			}
		}
		for _, set := range []*remo.ButtonSet{a.Light, a.TV} {
			if set != nil {
				fmt.Fprintf(w, "  ボタン: %s\n", strings.Join(buttonNames(set), ", "))
			}
		}
		for _, s := range a.Signals {
			fmt.Fprintf(w, "  信号: %s  (%s)\n", s.Name, s.ID)
		}
	}
	return nil
}

func aircon(ctx context.Context, c *remo.Client, args []string, w io.Writer) error {
	if len(args) < 2 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("家電と変更内容を指定してください。例: remo aircon エアコン -temp 22")
	}
	var ch remo.AirconChange
	fs := flag.NewFlagSet("aircon", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&ch.Mode, "mode", "", "")
	fs.StringVar(&ch.Temp, "temp", "", "")
	fs.StringVar(&ch.Vol, "vol", "", "")
	fs.StringVar(&ch.Dir, "dir", "", "")
	fs.StringVar(&ch.DirH, "dirh", "", "")
	fs.BoolVar(&ch.PowerOff, "off", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("余分な引数があります: %s", strings.Join(fs.Args(), " "))
	}

	a, err := findAppliance(ctx, c, args[0])
	if err != nil {
		return err
	}
	s, err := c.SetAircon(ctx, a, ch)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: %s\n", a.Nickname, describe(s))
	return nil
}

func press(ctx context.Context, c *remo.Client, kind string, args []string, w io.Writer) error {
	if len(args) != 2 {
		return fmt.Errorf("家電とボタン(信号)を1つずつ指定してください。一覧は remo appliances で確認できます")
	}
	a, err := findAppliance(ctx, c, args[0])
	if err != nil {
		return err
	}
	name := args[1]

	if kind == "signal" {
		s, err := pick("信号", a.Signals, name, func(s remo.Signal) (string, string) { return s.ID, s.Name })
		if err != nil {
			return err
		}
		err = c.SendSignal(ctx, s.ID)
		if err == nil {
			fmt.Fprintf(w, "%s: %s を送信しました\n", a.Nickname, s.Name)
		}
		return err
	}

	set := a.Light
	send := func(ctx context.Context, id, button string) error {
		_, err := c.PressLight(ctx, id, button)
		return err
	}
	if kind == "tv" {
		set, send = a.TV, c.PressTV
	}
	if set == nil {
		return fmt.Errorf("%q は %s として登録されていません (種類: %s)", a.Nickname, kind, a.Type)
	}
	b, err := pick("ボタン", set.Buttons, name, func(b remo.Button) (string, string) { return b.Name, b.Name })
	if err != nil {
		return err
	}
	if err := send(ctx, a.ID, b.Name); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: %s を送信しました\n", a.Nickname, b.Name)
	return nil
}

func findAppliance(ctx context.Context, c *remo.Client, key string) (remo.Appliance, error) {
	list, err := c.Appliances(ctx)
	if err != nil {
		return remo.Appliance{}, err
	}
	return pick("家電", list, key, func(a remo.Appliance) (string, string) { return a.ID, a.Nickname })
}

// pick は ID か名前が一致する要素を返します。同名が複数あれば、
// 違う家電を動かさないようエラーにします。
func pick[T any](label string, items []T, key string, idName func(T) (id, name string)) (T, error) {
	var zero T
	var found []T
	var names []string
	for _, it := range items {
		id, name := idName(it)
		if id == key {
			return it, nil
		}
		if name == key {
			found = append(found, it)
		}
		names = append(names, name)
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return zero, fmt.Errorf("%s %q が見つかりません。候補: %s", label, key, strings.Join(names, ", "))
	}
	return zero, fmt.Errorf("%s %q が複数あります。ID で指定してください", label, key)
}

func buttonNames(set *remo.ButtonSet) []string {
	var names []string
	for _, b := range set.Buttons {
		names = append(names, b.Name)
	}
	return names
}

func describe(s remo.AirconSettings) string {
	if s.Button == remo.PowerOff {
		return "停止中"
	}
	out := "運転中 モード=" + s.Mode
	if s.Temp != "" {
		out += " 温度=" + s.Temp
	}
	if s.Vol != "" {
		out += " 風量=" + s.Vol
	}
	return out
}
