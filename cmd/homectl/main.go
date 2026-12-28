// homectl は家の機器をコマンドラインから操作します。
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"

	"github.com/syudead/home-assistant/androidtv"
	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/integrations"
)

const usage = `使い方:
  homectl list                          機器と、状態・できること・測定値を表示
  homectl power      <機器> on|off      電源を入れる、切る
  homectl climate    <機器> [設定]      温度調整 (停止中なら電源が入る)
      -mode heat  -temp 22  -fan auto  -dir auto  -dirh auto
  homectl brightness <機器> <0-100>     明るさを変える
  homectl press      <機器> <ボタン>    ボタンを押す
  homectl pair-tv    <IPアドレス>       Android TV に登録し、ANDROIDTV_CREDENTIAL の値を表示

<機器>、<ボタン>、設定の値は、list に出る名前か ID で指定します。
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return
	}
	if args[0] == "pair-tv" {
		if err := pairTV(ctx, args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "エラー:", err)
			os.Exit(1)
		}
		return
	}
	hub, err := integrations.FromEnv()
	if err == nil {
		err = run(ctx, hub, args, os.Stdout)
		hub.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, hub *device.Hub, args []string, w io.Writer) error {
	name, args := args[0], args[1:]
	if name == "list" {
		return list(ctx, hub, w)
	}
	build, ok := map[string]func(device.Device, []string) (device.Command, error){
		"power": power, "climate": climate, "brightness": brightness, "press": press,
	}[name]
	if !ok {
		return fmt.Errorf("不明なコマンド %q\n\n%s", name, usage)
	}
	if len(args) < 2 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("機器と操作の内容を指定してください\n\n%s", usage)
	}

	state := hub.State(ctx, false)
	// 測定だけの機器は除く。部屋のセンサーと家電が同じ名前のことがあるため。
	devices := slices.DeleteFunc(state.Devices, func(d device.Device) bool { return !d.Controllable() })
	d, err := pick("機器", devices, args[0], func(d device.Device) device.Option { return device.Option{ID: d.ID, Name: d.Name} })
	if err != nil {
		return errors.Join(err, joinErrors(state))
	}
	cmd, err := build(d, args[1:])
	if err != nil {
		return err
	}
	if d, err = hub.Send(ctx, d.ID, cmd); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: 送信しました", d.Name)
	if s := describe(d); s != "" && cmd.Button == "" {
		fmt.Fprintf(w, "。%s", s)
	}
	fmt.Fprintln(w)
	return nil
}

// pairTV は認証情報だけを w に出すので、そのままファイルや変数に受け取れます。
func pairTV(ctx context.Context, args []string, r io.Reader, w, prompt io.Writer) error {
	if len(args) != 1 {
		return errors.New("テレビの IP アドレスを指定してください")
	}
	credential, err := androidtv.Pair(ctx, args[0], func() (string, error) {
		fmt.Fprint(prompt, "テレビの画面に出た6桁のコード: ")
		code, err := bufio.NewReader(r).ReadString('\n')
		if err == io.EOF && code != "" {
			err = nil
		}
		return code, err
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(prompt, "登録しました")
	fmt.Fprintln(w, credential)
	return nil
}

func power(_ device.Device, args []string) (device.Command, error) {
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		return device.Command{}, errors.New("on か off を指定してください")
	}
	on := args[0] == "on"
	return device.Command{Power: &on}, nil
}

func brightness(_ device.Device, args []string) (device.Command, error) {
	if len(args) != 1 {
		return device.Command{}, errors.New("明るさを1つ指定してください")
	}
	v, err := strconv.Atoi(strings.TrimSuffix(args[0], "%"))
	if err != nil {
		return device.Command{}, fmt.Errorf("明るさ %q を解釈できません", args[0])
	}
	return device.Command{Brightness: &v}, nil
}

func press(d device.Device, args []string) (device.Command, error) {
	if len(args) != 1 {
		return device.Command{}, errors.New("ボタンを1つ指定してください")
	}
	b, err := pick("ボタン", d.Buttons, args[0], func(b device.Button) device.Option { return device.Option{ID: b.ID, Name: b.Name} })
	return device.Command{Button: b.ID}, err
}

func climate(d device.Device, args []string) (device.Command, error) {
	var ch device.ClimateChange
	fs := flag.NewFlagSet("climate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&ch.Mode, "mode", "", "")
	fs.StringVar(&ch.Fan, "fan", "", "")
	fs.StringVar(&ch.DirV, "dir", "", "")
	fs.StringVar(&ch.DirH, "dirh", "", "")
	fs.Func("temp", "", func(s string) error {
		v, err := strconv.ParseFloat(s, 64)
		ch.Temp = &v
		return err
	})
	if err := fs.Parse(args); err != nil {
		return device.Command{}, err
	}
	if fs.NArg() > 0 {
		return device.Command{}, fmt.Errorf("余分な引数があります: %s", strings.Join(fs.Args(), " "))
	}
	cmd := device.Command{Climate: &ch}
	if d.Power != nil {
		on := true
		cmd.Power = &on
	}
	if d.Climate == nil {
		return cmd, d.Check(cmd)
	}

	// 名前で指定された値を ID に直す。正しい値かは送るときに調べる。
	for _, m := range d.Climate.Modes {
		if m.Name == ch.Mode {
			ch.Mode = m.ID
		}
	}
	if m, ok := d.Climate.FindMode(ch.Mode); ok {
		ch.Fan, ch.DirV, ch.DirH = optionID(m.Fans, ch.Fan), optionID(m.DirsV, ch.DirV), optionID(m.DirsH, ch.DirH)
	}
	return cmd, nil
}

func optionID(options []device.Option, key string) string {
	for _, o := range options {
		if o.Name == key {
			return o.ID
		}
	}
	return key
}

func list(ctx context.Context, hub *device.Hub, w io.Writer) error {
	state := hub.State(ctx, false)
	for _, d := range state.Devices {
		fmt.Fprintf(w, "%s  (%s)\n", d.Name, d.ID)
		if s := describe(d); s != "" {
			fmt.Fprintf(w, "  状態: %s\n", s)
		}
		if d.Climate != nil {
			for _, m := range d.Climate.Modes {
				fmt.Fprintf(w, "  モード %s:", device.FormatOptions([]device.Option{m.Option}))
				if len(m.Temps) > 0 {
					fmt.Fprintf(w, " 温度%v", m.Temps)
				}
				for _, f := range []struct {
					label   string
					options []device.Option
				}{{"風量", m.Fans}, {"風向(上下)", m.DirsV}, {"風向(左右)", m.DirsH}} {
					if len(f.options) > 0 {
						fmt.Fprintf(w, " %s[%s]", f.label, device.FormatOptions(f.options))
					}
				}
				fmt.Fprintln(w)
			}
		}
		for _, b := range d.Buttons {
			fmt.Fprintf(w, "  ボタン: %s  (%s)\n", b.Name, b.ID)
		}
		for _, m := range d.Measurements {
			at := m.At.Local().Format("01/02 15:04")
			if m.Value == nil {
				fmt.Fprintf(w, "  %s: 最終検知 %s\n", m.Name, at)
			} else {
				fmt.Fprintf(w, "  %s: %g%s  (%s)\n", m.Name, *m.Value, m.Unit, at)
			}
		}
	}
	return joinErrors(state)
}

func joinErrors(state device.State) error {
	var errs []error
	for _, e := range state.Errors {
		errs = append(errs, e)
	}
	return errors.Join(errs...)
}

func describe(d device.Device) string {
	if d.Certainty == device.Unknown {
		return ""
	}
	var out []string
	if d.Power != nil {
		out = append(out, map[bool]string{true: "オン", false: "オフ"}[d.Power.On])
	}
	if d.Brightness != nil {
		out = append(out, fmt.Sprintf("明るさ=%d%%", d.Brightness.Percent))
	}
	if c := d.Climate; c != nil {
		m, ok := c.FindMode("")
		if !ok {
			m.Name = c.Mode
		}
		out = append(out, "モード="+m.Name)
		if c.Temp != nil {
			unit := c.TempUnit
			if m.TempRelative {
				unit = "(補正)"
			}
			out = append(out, fmt.Sprintf("温度=%g%s", *c.Temp, unit))
		}
		if c.Fan != "" {
			out = append(out, "風量="+c.Fan)
		}
	}
	if len(out) > 0 && d.Certainty == device.Estimated {
		out = append(out, "(推定)")
	}
	return strings.Join(out, " ")
}

// pick は ID か名前が一致する要素を返します。同名が複数あれば、
// 違う機器を動かさないようエラーにします。
func pick[T any](label string, items []T, key string, option func(T) device.Option) (T, error) {
	var zero T
	var found []T
	var options []device.Option
	for _, it := range items {
		o := option(it)
		if o.ID == key {
			return it, nil
		}
		if o.Name == key {
			found = append(found, it)
		}
		options = append(options, o)
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return zero, fmt.Errorf("%s %q が見つかりません。候補: %s", label, key, device.FormatOptions(options))
	}
	return zero, fmt.Errorf("%s %q が複数あります。ID で指定してください。候補: %s", label, key, device.FormatOptions(options))
}
