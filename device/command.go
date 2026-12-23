package device

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Command は1回の操作です。指定しない項目は変えません。
// Power をオンにして Climate や Brightness を同時に指定できます。
type Command struct {
	Power      *bool          `json:"power,omitempty"`
	Climate    *ClimateChange `json:"climate,omitempty"`
	Brightness *int           `json:"brightness,omitempty"`
	Button     string         `json:"button,omitempty"` // Button.ID
}

// ClimateChange は温度調整で変えたい項目です。空の項目は今の設定を引き継ぎます。
// 今の設定が新しいモードで選べないときの値は、連携部か機器が決めます。
type ClimateChange struct {
	Mode string   `json:"mode,omitempty"`
	Temp *float64 `json:"temp,omitempty"`
	Fan  string   `json:"fan,omitempty"`
	DirV string   `json:"dirV,omitempty"`
	DirH string   `json:"dirH,omitempty"`
}

// InvalidError は、機器にできない操作を指定したことを表します。何も送っていません。
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

func invalid(format string, args ...any) error {
	return &InvalidError{fmt.Sprintf(format, args...)}
}

// Check は、cmd がこの機器にできる操作かを調べます。
func (d Device) Check(cmd Command) error {
	setting := cmd.Climate != nil || cmd.Brightness != nil
	switch {
	case cmd.Button == "" && cmd.Power == nil && !setting:
		return invalid("操作の内容がありません")
	case cmd.Button != "" && (cmd.Power != nil || setting):
		return invalid("ボタンと他の操作は同時に送れません")
	case cmd.Power != nil && !*cmd.Power && setting:
		return invalid("オフと設定の変更は同時に送れません")
	}

	if cmd.Button != "" && !slices.ContainsFunc(d.Buttons, func(b Button) bool { return b.ID == cmd.Button }) {
		return invalid("%s に %q というボタンはありません", d.Name, cmd.Button)
	}
	if cmd.Power != nil && d.Power == nil {
		return invalid("%s は電源のオンとオフに対応していません", d.Name)
	}
	if cmd.Brightness != nil {
		if d.Brightness == nil {
			return invalid("%s は明るさの調整に対応していません", d.Name)
		}
		if *cmd.Brightness < 0 || *cmd.Brightness > 100 {
			return invalid("明るさは 0〜100 で指定してください")
		}
	}
	if cmd.Climate != nil {
		if d.Climate == nil {
			return invalid("%s は温度調整に対応していません", d.Name)
		}
		return d.Climate.check(*cmd.Climate)
	}
	return nil
}

func (c Climate) check(ch ClimateChange) error {
	if ch == (ClimateChange{}) {
		return invalid("変更する設定がありません")
	}
	mode, ok := c.FindMode(ch.Mode)
	if !ok {
		var modes []Option
		for _, m := range c.Modes {
			modes = append(modes, m.Option)
		}
		return choose("運転モード", ch.Mode, modes)
	}
	if ch.Temp != nil && !slices.Contains(mode.Temps, *ch.Temp) {
		var temps []Option
		for _, t := range mode.Temps {
			temps = append(temps, Option{ID: formatNumber(t)})
		}
		return choose(mode.Name+"の温度", formatNumber(*ch.Temp), temps)
	}
	for _, f := range []struct {
		label, want string
		options     []Option
	}{
		{"風量", ch.Fan, mode.Fans},
		{"風向(上下)", ch.DirV, mode.DirsV},
		{"風向(左右)", ch.DirH, mode.DirsH},
	} {
		if f.want != "" && !slices.ContainsFunc(f.options, func(o Option) bool { return o.ID == f.want }) {
			return choose(mode.Name+"の"+f.label, f.want, f.options)
		}
	}
	return nil
}

// FindMode は ID が一致する運転モードを返します。空なら今のモードです。
func (c Climate) FindMode(id string) (ClimateMode, bool) {
	if id == "" {
		id = c.Mode
	}
	i := slices.IndexFunc(c.Modes, func(m ClimateMode) bool { return m.ID == id })
	if i < 0 {
		return ClimateMode{}, false
	}
	return c.Modes[i], true
}

func choose(label, got string, options []Option) error {
	if len(options) == 0 {
		return invalid("%sは指定できません", label)
	}
	return invalid("%sに %q は使えません。指定できる値: %s", label, got, FormatOptions(options))
}

// FormatOptions は選択肢を「heat(暖房), cool(冷房)」の形にします。
func FormatOptions(options []Option) string {
	var out []string
	for _, o := range options {
		if o.Name == "" || o.Name == o.ID {
			out = append(out, o.ID)
		} else {
			out = append(out, o.ID+"("+o.Name+")")
		}
	}
	return strings.Join(out, ", ")
}

func formatNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// ErrNotFound は、指定した ID の機器がないことを表します。
var ErrNotFound = errors.New("機器が見つかりません。一覧を更新してください")
