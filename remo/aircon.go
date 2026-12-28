package remo

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
)

const PowerOff = "power-off"

// AirconChange は変更したい項目です。空の項目は現在の設定を引き継ぎます。
type AirconChange struct {
	Mode, Temp, Vol, Dir, DirH string
	PowerOff                   bool
	Button                     string // Range.FixedButtons のどれか
}

func airconForm(a Appliance, ch AirconChange) (url.Values, error) {
	if a.Settings == nil || a.Aircon == nil {
		return nil, fmt.Errorf("%q はエアコンとして登録されていません", a.Nickname)
	}
	cur := a.Settings

	mode := ch.Mode
	if mode == "" {
		mode = cur.Mode
	}
	allowed, ok := a.Aircon.Range.Modes[mode]
	if !ok {
		var names []string
		for name := range a.Aircon.Range.Modes {
			names = append(names, name)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("運転モード %q は使えません。指定できる値: %s", mode, strings.Join(names, ", "))
	}

	unit := cur.TempUnit
	if unit == "" {
		unit = a.Aircon.TempUnit
	}
	form := url.Values{"operation_mode": {mode}, "temperature_unit": {unit}, "button": {ch.Button}}
	if ch.PowerOff {
		form.Set("button", PowerOff)
	}

	for _, f := range []struct {
		key, label, want, current string
		allowed                   []string
	}{
		{"temperature", "温度", ch.Temp, cur.Temp, allowed.Temp},
		{"air_volume", "風量", ch.Vol, cur.Vol, allowed.Vol},
		{"air_direction", "風向(上下)", ch.Dir, cur.Dir, allowed.Dir},
		{"air_direction_h", "風向(左右)", ch.DirH, cur.DirH, allowed.DirH},
	} {
		if f.want != "" && !slices.Contains(f.allowed, f.want) {
			return nil, fmt.Errorf("%s %q はモード %s では使えません。指定できる値: %s",
				f.label, f.want, mode, strings.Join(f.allowed, ", "))
		}
		value := f.want
		// モードを変えると今の値が範囲外になることがある(冷房28度→暖房など)。
		// その場合は空で送り、値の決定を API に任せる。
		if value == "" && slices.Contains(f.allowed, f.current) {
			value = f.current
		}
		form.Set(f.key, value)
	}
	return form, nil
}
