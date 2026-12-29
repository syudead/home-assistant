// Package device は、メーカーや接続方式によらず家の機器を操作するための共通 I/F です。
//
// 機器は「エアコン」「照明」といった種類ではなく、できること(Power, Climate,
// Brightness, Buttons, Measurements)の組み合わせで表します。画面や CLI はこの
// パッケージだけを使い、機器ごとの違いは Integration の実装に閉じ込めます。
package device

import (
	"context"
	"time"
)

// Integration は、あるメーカーや接続方式の機器を共通 I/F につなぐ連携部です。
// Hub は1つの連携部を同時に呼びません。応答しない相手を待ち続けないよう、
// 時間の上限は連携部が設けてください。
type Integration interface {
	// Devices は機器の一覧を、今の状態を付けて返します。
	// 待つべき時刻が分かっているエラーには RetryAt() time.Time を付けると、
	// Hub はそれまで取得を控えます。
	Devices(ctx context.Context) ([]Device, error)
	// Send は操作を1回だけ送り、送ったあとの状態を返します。
	// d は Devices か Send が最後に返した内容で、cmd は d.Check を通っています。
	// 押すたびに切り替わるボタンが二重に押されるので、自動で再送してはいけません。
	Send(ctx context.Context, d Device, cmd Command) (Device, error)
}

// Certainty は、Power, Climate, Brightness の値がどれだけ確かかを表します。
type Certainty string

const (
	Confirmed Certainty = "confirmed" // 機器から読み取った
	Estimated Certainty = "estimated" // 最後に送った操作からの推定
	Unknown   Certainty = "unknown"   // 分からない。値は使わないこと
)

// Device は1台の機器です。できないことの項目は nil か空にします。
// 受け取った側は、ポインタやスライスの先を書き換えないでください。
type Device struct {
	ID        string    `json:"id"` // 連携部の中で一意な値。Hub が連携部の名前を前に付ける
	Name      string    `json:"name"`
	Certainty Certainty `json:"certainty"`

	Power      *Power      `json:"power,omitempty"`
	Climate    *Climate    `json:"climate,omitempty"`
	Brightness *Brightness `json:"brightness,omitempty"`
	Volume     *Volume     `json:"volume,omitempty"`
	Channels   []Option    `json:"channels,omitempty"` // 選べる放送のチャンネル
	// CurrentChannel は今映している放送、LastChannel は別のアプリに移る前に映していた放送です。
	// ID は Command.Channel に渡せます。
	CurrentChannel *Channel `json:"currentChannel,omitempty"`
	LastChannel    *Channel `json:"lastChannel,omitempty"`
	OpensURL       bool     `json:"opensURL,omitempty"`    // 動画などの URL を開いて再生できる
	App            *Option  `json:"app,omitempty"`         // 今映しているアプリ。ID はパッケージ名など
	Apps           []Option `json:"apps,omitempty"`        // 起動と終了ができるアプリ
	TypesText      bool     `json:"typesText,omitempty"`   // 画面の入力欄に文字を打てる
	HasScreen      bool     `json:"hasScreen,omitempty"`   // 画面の写しを Hub.Screen で見られる
	HasPlayback    bool     `json:"hasPlayback,omitempty"` // 再生中の内容を Hub.Playback で見られる
	// Input と LastButton は、連携先が最後に送った操作として覚えているものです。実際の状態とは限りません。
	Input        *Option       `json:"input,omitempty"` // 地デジや BS などの入力
	LastButton   string        `json:"lastButton,omitempty"`
	HasLibrary   bool          `json:"hasLibrary,omitempty"`  // 録画の一覧を Hub.Browse で見て、再生できる
	HasSchedule  bool          `json:"hasSchedule,omitempty"` // 録画予約の一覧を Hub.Reservations で見られる
	Buttons      []Button      `json:"buttons,omitempty"`
	Measurements []Measurement `json:"measurements,omitempty"`
}

// Controllable は、操作できることが1つでもあれば true を返します。
func (d Device) Controllable() bool {
	return d.Power != nil || d.Climate != nil || d.Brightness != nil ||
		d.Volume != nil || len(d.Channels) > 0 || d.OpensURL || len(d.Buttons) > 0
}

// Power は電源です。オンとオフを区別して送れる機器だけが持ちます。
// 押すたびに切り替わる電源ボタンは Buttons に入れます。
type Power struct {
	On bool `json:"on"`
}

// Brightness は明るさ(0〜100%)です。
type Brightness struct {
	Percent int `json:"percent"`
}

// Volume は音量です。今の値を機器から読み取れるときだけ持ちます。
type Volume struct {
	Level int  `json:"level"`
	Max   int  `json:"max"`
	Muted bool `json:"muted"`
}

// Channel は、機器から読み取った放送のチャンネルです。
type Channel struct {
	ID      string `json:"id"`
	Number  string `json:"number"`
	Name    string `json:"name"`
	Program string `json:"program,omitempty"`
}

// Climate は温度調整です。今の値と、運転モードごとに選べる値を持ちます。
type Climate struct {
	Mode     string        `json:"mode"`
	Temp     *float64      `json:"temp"` // 温度のないモードや、分からないときは nil
	Fan      string        `json:"fan"`
	DirV     string        `json:"dirV"`
	DirH     string        `json:"dirH"`
	TempUnit string        `json:"tempUnit"` // "℃" など
	Modes    []ClimateMode `json:"modes"`
}

// 運転モードの共通の ID です。当てはまらないモードは連携部が独自の ID を付けます。
const (
	ModeHeat = "heat"
	ModeCool = "cool"
	ModeDry  = "dry"
	ModeFan  = "fan"
	ModeAuto = "auto"
)

// ClimateMode は1つの運転モードと、そのとき選べる値です。選べない項目は空です。
type ClimateMode struct {
	Option
	Temps []float64 `json:"temps"` // 小さい順
	// TempRelative が true なら、Temps は温度ではなく標準からの補正値。
	TempRelative bool     `json:"tempRelative"`
	Fans         []Option `json:"fans"`
	DirsV        []Option `json:"dirsV"`
	DirsH        []Option `json:"dirsH"`
}

// Option は選択肢です。操作には ID を使い、画面には Name を出します。
type Option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Button は機器が持つボタンです。
type Button struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Role は、どの機器でも同じ意味を持つボタンに付けます。画面の配置に使います。
	Role Role `json:"role,omitempty"`
	// Group は、数の多いボタンをまとめる見出しです。空なら常に見える場所に出します。
	Group string `json:"group,omitempty"`
}

type Role string

const (
	RolePower       Role = "power" // 押すたびに入と切が切り替わる
	RoleInput       Role = "input"
	RoleMute        Role = "mute"
	RoleVolumeUp    Role = "volume-up"
	RoleVolumeDown  Role = "volume-down"
	RoleChannelUp   Role = "channel-up"
	RoleChannelDown Role = "channel-down"
	RoleUp          Role = "up"
	RoleDown        Role = "down"
	RoleLeft        Role = "left"
	RoleRight       Role = "right"
	RoleOK          Role = "ok"
)

// Measurement は測定値です。
type Measurement struct {
	Name string `json:"name"`
	// Value が nil なら人感センサーのような検知で、At が最後に検知した時刻。
	Value *float64  `json:"value"`
	Unit  string    `json:"unit"`
	At    time.Time `json:"at"`
}
