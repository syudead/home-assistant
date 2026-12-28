package remo

import "time"

type Device struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	FirmwareVersion string `json:"firmware_version"`
	// キーは te=温度, hu=湿度, il=照度, mo=人感。機種により一部しか返らない。
	NewestEvents map[string]SensorValue `json:"newest_events"`
}

type SensorValue struct {
	Value     float64   `json:"val"`
	CreatedAt time.Time `json:"created_at"`
}

type Appliance struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"` // AC, TV, LIGHT, IR など
	Nickname string          `json:"nickname"`
	Settings *AirconSettings `json:"settings"`
	Aircon   *Aircon         `json:"aircon"`
	TV       *TV             `json:"tv"`
	Light    *ButtonSet      `json:"light"`
	Signals  []Signal        `json:"signals"`
}

type ButtonSet struct {
	Buttons []Button    `json:"buttons"`
	State   *LightState `json:"state,omitempty"`
}

type TV struct {
	Buttons []Button `json:"buttons"`
	State   *TVState `json:"state"`
}

// TVState は最後に送った操作から Nature 側が推定した状態です。
type TVState struct {
	Input string `json:"input"` // t=地デジ, bs, cs
}

// LightState は最後に送った操作から Nature 側が推定した状態です。
// 赤外線は一方通行なので、実際の照明の状態とは限りません。
type LightState struct {
	Power      string `json:"power"` // "on" か "off"
	Brightness string `json:"brightness"`
	LastButton string `json:"last_button"`
}

type Button struct {
	Name string `json:"name"`
}

type Signal struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AirconSettings struct {
	Temp     string `json:"temp"`
	TempUnit string `json:"temp_unit"`
	Mode     string `json:"mode"`
	Vol      string `json:"vol"`
	Dir      string `json:"dir"`
	DirH     string `json:"dirh"`
	Button   string `json:"button"` // "power-off" なら停止中、空なら運転中
}

type Aircon struct {
	TempUnit string `json:"tempUnit"`
	Range    struct {
		FixedButtons []string              `json:"fixedButtons"` // 値では指定できない操作
		Modes        map[string]AirconMode `json:"modes"`
	} `json:"range"`
}

// AirconMode は運転モードごとに指定できる値の一覧です。
type AirconMode struct {
	Temp []string `json:"temp"`
	Vol  []string `json:"vol"`
	Dir  []string `json:"dir"`
	DirH []string `json:"dirh"`
}
