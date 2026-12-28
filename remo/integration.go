package remo

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syudead/home-assistant/device"
)

// Integration は Nature Remo の家電と本体のセンサーを共通 I/F につなぎます。
type Integration struct {
	client *Client
	// 共通 I/F にない項目も操作に使うので、API から受け取った形のまま覚えておく。
	appliances map[string]Appliance
}

var _ device.Integration = (*Integration)(nil)

func NewIntegration(c *Client) *Integration { return &Integration{client: c} }

func (in *Integration) Devices(ctx context.Context) ([]device.Device, error) {
	appliances, err := in.client.Appliances(ctx)
	if err != nil {
		return nil, err
	}
	bodies, err := in.client.Devices(ctx)
	if err != nil {
		return nil, err
	}
	in.appliances = map[string]Appliance{}
	var out []device.Device
	for _, a := range appliances {
		in.appliances[a.ID] = a
		out = append(out, fromAppliance(a))
	}
	for _, b := range bodies {
		out = append(out, fromBody(b))
	}
	return out, nil
}

func (in *Integration) Send(ctx context.Context, d device.Device, cmd device.Command) (device.Device, error) {
	a, ok := in.appliances[d.ID]
	if !ok {
		return d, device.ErrNotFound
	}
	var err error
	switch kind, button, _ := strings.Cut(cmd.Button, ":"); {
	case kind == "light":
		err = in.pressLight(ctx, &a, button)
	case kind == "tv":
		err = in.pressTV(ctx, &a, button)
	case kind == "aircon":
		err = in.pressAircon(ctx, &a, d, button)
	case kind == "signal":
		err = in.client.SendSignal(ctx, button)
	case d.Climate != nil:
		err = in.setAircon(ctx, &a, d, cmd)
	case cmd.Power != nil:
		err = in.pressLight(ctx, &a, map[bool]string{true: "on", false: "off"}[*cmd.Power])
	default:
		err = fmt.Errorf("%s はこの操作に対応していません", d.Name)
	}
	if err != nil {
		return d, err
	}
	in.appliances[a.ID] = a
	return fromAppliance(a), nil
}

func (in *Integration) pressLight(ctx context.Context, a *Appliance, button string) error {
	state, err := in.client.PressLight(ctx, a.ID, button)
	if err != nil {
		return err
	}
	light := *a.Light
	light.State = &state
	a.Light = &light
	return nil
}

func (in *Integration) pressTV(ctx context.Context, a *Appliance, button string) error {
	state, err := in.client.PressTV(ctx, a.ID, button)
	if err != nil {
		return err
	}
	tv := *a.TV
	tv.State = &state
	a.TV = &tv
	return nil
}

func (in *Integration) pressAircon(ctx context.Context, a *Appliance, d device.Device, button string) error {
	// この API はボタンだけを送れず、今の設定も送るので、電源が入る。
	if !d.Power.On {
		return &device.InvalidError{Reason: d.Name + " は停止中です。先に運転を開始してください"}
	}
	settings, err := in.client.SetAircon(ctx, *a, AirconChange{Button: button})
	if err != nil {
		return err
	}
	a.Settings = &settings
	return nil
}

func (in *Integration) setAircon(ctx context.Context, a *Appliance, d device.Device, cmd device.Command) error {
	// この API は設定を送ると電源も入る。頼まれていないのに動かさない。
	if cmd.Power == nil && !d.Power.On {
		return &device.InvalidError{Reason: d.Name + " は停止中です。設定を変えるには運転を開始してください"}
	}
	change := AirconChange{PowerOff: cmd.Power != nil && !*cmd.Power}
	if ch := cmd.Climate; ch != nil {
		change.Vol, change.Dir, change.DirH = ch.Fan, ch.DirV, ch.DirH
		if ch.Mode != "" {
			change.Mode = apiMode(ch.Mode)
		}
		if ch.Temp != nil {
			mode := cmp.Or(change.Mode, a.Settings.Mode)
			for _, raw := range a.Aircon.Range.Modes[mode].Temp {
				if t := parseTemp(raw); t != nil && *t == *ch.Temp {
					change.Temp = raw
				}
			}
		}
	}
	settings, err := in.client.SetAircon(ctx, *a, change)
	if err != nil {
		return err
	}
	a.Settings = &settings
	return nil
}

func fromAppliance(a Appliance) device.Device {
	d := device.Device{ID: a.ID, Name: a.Nickname, Certainty: device.Unknown}
	if a.Settings != nil && a.Aircon != nil {
		// 付属のリモコンでの操作は届かないことがあるので、確認済みとは言えない。
		d.Certainty = device.Estimated
		d.Power = &device.Power{On: a.Settings.Button != PowerOff}
		d.Climate = fromAircon(*a.Settings, *a.Aircon)
		for _, b := range a.Aircon.Range.FixedButtons {
			if b != PowerOff {
				d.Buttons = append(d.Buttons, device.Button{ID: "aircon:" + b, Name: cmp.Or(airconButtons[b], b)})
			}
		}
	}
	if a.Light != nil {
		buttons := a.Light.Buttons
		on, off := Button{Name: "on"}, Button{Name: "off"}
		if d.Power == nil && slices.Contains(buttons, on) && slices.Contains(buttons, off) {
			d.Power = &device.Power{}
			if s := a.Light.State; s != nil && (s.Power == "on" || s.Power == "off") {
				d.Power.On = s.Power == "on"
				d.Certainty = device.Estimated
			}
			buttons = slices.DeleteFunc(slices.Clone(buttons), func(b Button) bool { return b == on || b == off })
		}
		if s := a.Light.State; s != nil {
			d.LastButton = s.LastButton
		}
		d.Buttons = append(d.Buttons, fromButtons("light", buttons, lightButtons, "")...)
	}
	if a.TV != nil {
		if s := a.TV.State; s != nil && s.Input != "" {
			d.Input = &device.Option{ID: s.Input, Name: cmp.Or(tvInputs[s.Input], s.Input)}
		}
		d.Buttons = append(d.Buttons, fromButtons("tv", a.TV.Buttons, tvButtons, "その他")...)
	}
	for _, s := range a.Signals {
		d.Buttons = append(d.Buttons, device.Button{ID: "signal:" + s.ID, Name: s.Name})
	}
	return d
}

func fromAircon(s AirconSettings, a Aircon) *device.Climate {
	c := &device.Climate{
		Mode: commonMode(s.Mode), Temp: parseTemp(s.Temp), Fan: s.Vol, DirV: s.Dir, DirH: s.DirH, TempUnit: "℃",
	}
	if cmp.Or(s.TempUnit, a.TempUnit) == "f" {
		c.TempUnit = "℉"
	}
	for raw, r := range a.Range.Modes {
		m := device.ClimateMode{
			Option: device.Option{ID: commonMode(raw), Name: modeName(raw)},
			Fans:   options(r.Vol), DirsV: options(r.Dir), DirsH: options(r.DirH),
		}
		for _, t := range r.Temp {
			if v := parseTemp(t); v != nil {
				m.Temps = append(m.Temps, *v)
			}
		}
		slices.Sort(m.Temps)
		// 自動運転では、温度ではなく -2〜+2 のような補正値を返す機種がある。
		m.TempRelative = raw == "auto" && len(m.Temps) > 0 && m.Temps[0] < 0
		c.Modes = append(c.Modes, m)
	}
	rank := func(m device.ClimateMode) int {
		if i := slices.IndexFunc(modes, func(x mode) bool { return x.common == m.ID }); i >= 0 {
			return i
		}
		return len(modes)
	}
	slices.SortFunc(c.Modes, func(x, y device.ClimateMode) int {
		return cmp.Or(rank(x)-rank(y), strings.Compare(x.ID, y.ID))
	})
	return c
}

func fromBody(b Device) device.Device {
	d := device.Device{ID: b.ID, Name: b.Name, Certainty: device.Unknown}
	for _, s := range []struct{ key, name, unit string }{
		{"te", "温度", "℃"}, {"hu", "湿度", "%"}, {"il", "照度", ""}, {"mo", "人感", ""},
	} {
		v, ok := b.NewestEvents[s.key]
		if !ok {
			continue
		}
		m := device.Measurement{Name: s.name, Unit: s.unit, At: v.CreatedAt}
		if s.key != "mo" {
			m.Value = &v.Value
		}
		d.Measurements = append(d.Measurements, m)
	}
	return d
}

// RetryAt は、レート制限の解除予定です。device.Hub がそれまで取得を控えます。
func (e *APIError) RetryAt() time.Time { return e.ResetAt }

func parseTemp(s string) *float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

func options(values []string) []device.Option {
	names := map[string]string{"auto": "自動", "swing": "スイング", "still": "停止"}
	var out []device.Option
	for _, v := range values {
		if v != "" {
			out = append(out, device.Option{ID: v, Name: cmp.Or(names[v], v)})
		}
	}
	return out
}
