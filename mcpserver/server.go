// Package mcpserver は、AI エージェントが家電を操作するための MCP サーバーです。
package mcpserver

import (
	"context"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syudead/home-assistant/device"
)

// 応答しない連携部があっても、他の機器をこの時間で返す。
const stateWait = 5 * time.Second

const instructions = `自宅の家電を実際に動かすサーバーです。OSS の Home Assistant ではなく、その統合やトークンの設定は要りません。
- 操作は、利用者が頼んだときだけ行ってください。接続の確認や調査では list_devices だけを使ってください。
- 先に list_devices で機器の ID と、できること・選べる値を確かめてください。どの機器か、何をするかがはっきりしなければ、利用者に聞いてください。
- 失敗やタイムアウトのとき、自動で再送しないでください。押すたびに切り替わるボタンが二重に押される恐れがあります。
- 赤外線の機器は一方通行です。成功は送信できたという意味なので、「動きました」ではなく「送信しました」と伝えてください。`

// Handler は MCP の Streamable HTTP の口を返します。
// 認証も Host の検査もしないので、呼ぶ側で接続元を絞ってください。
func Handler(hub *device.Hub) http.Handler {
	s := mcp.NewServer(&mcp.Implementation{Name: "home-assistant", Title: "家電の操作", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: &mcp.ServerCapabilities{}})
	t := tools{hub}
	mcp.AddTool(s, &mcp.Tool{
		Name:  "list_devices",
		Title: "機器の一覧と状態",
		Description: "家の機器と、今の状態、できること(power, climate, brightness, buttons)、選べる値、室温などの測定値を返します。家電は動きません。" +
			"certainty が estimated なら最後に送った操作からの推定、unknown なら状態は不明です。errors があるとき、その機器の内容は前回取得したものです。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, t.list)
	mcp.AddTool(s, &mcp.Tool{
		Name:  "control_device",
		Title: "機器の操作",
		Description: "機器に操作を1回送ります。実際の家電が動きます。変える項目だけを指定してください。" +
			"button は他の項目と同時に指定できません。停止中のエアコンを動かすには power に true を指定します(climate と同時に指定できます)。",
	}, t.control)

	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// Tailscale は tailnet からの接続を 127.0.0.1 に渡すので、標準の検査では
		// http://home-assistant:8123 が拒否される。Host は web パッケージが検査する。
		DisableLocalhostProtection: true,
	})
	return http.NewCrossOriginProtection().Handler(h)
}

type tools struct{ hub *device.Hub }

type listInput struct {
	Refresh bool `json:"refresh,omitempty" jsonschema:"true なら新しい状態を優先する。普段は不要(最大1分前の状態を返す)"`
}

type listOutput struct {
	Devices   []device.Device `json:"devices"`
	FetchedAt *time.Time      `json:"fetchedAt"` // まだ取得できていなければ null
	Errors    []string        `json:"errors,omitempty"`
}

func (t tools) list(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, any, error) {
	ctx, cancel := context.WithTimeout(ctx, stateWait)
	defer cancel()
	state := t.hub.State(ctx, in.Refresh)
	out := listOutput{Devices: state.Devices}
	if out.Devices == nil {
		out.Devices = []device.Device{}
	}
	if !state.FetchedAt.IsZero() {
		out.FetchedAt = &state.FetchedAt
	}
	for _, e := range state.Errors {
		out.Errors = append(out.Errors, e.Error())
	}
	return nil, out, nil
}

type controlInput struct {
	ID         string        `json:"id" jsonschema:"list_devices が返す機器の id"`
	Power      *bool         `json:"power,omitempty" jsonschema:"true でオン、false でオフ"`
	Climate    *climateInput `json:"climate,omitempty" jsonschema:"温度調整で変える項目"`
	Brightness *int          `json:"brightness,omitempty" jsonschema:"明るさ(0〜100)"`
	Button     string        `json:"button,omitempty" jsonschema:"押すボタンの id(buttons[].id)"`
}

type climateInput struct {
	Mode string   `json:"mode,omitempty" jsonschema:"運転モードの id(climate.modes[].id)"`
	Temp *float64 `json:"temp,omitempty" jsonschema:"そのモードの temps にある値"`
	Fan  string   `json:"fan,omitempty" jsonschema:"風量。そのモードの fans[].id"`
	DirV string   `json:"dirV,omitempty" jsonschema:"上下の風向。そのモードの dirsV[].id"`
	DirH string   `json:"dirH,omitempty" jsonschema:"左右の風向。そのモードの dirsH[].id"`
}

func (t tools) control(ctx context.Context, _ *mcp.CallToolRequest, in controlInput) (*mcp.CallToolResult, any, error) {
	cmd := device.Command{Power: in.Power, Brightness: in.Brightness, Button: in.Button}
	if in.Climate != nil {
		ch := device.ClimateChange(*in.Climate)
		cmd.Climate = &ch
	}
	// 途中で接続が切れても、送信は最後まで行う。
	d, err := t.hub.Send(context.WithoutCancel(ctx), in.ID, cmd)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"result": "送信しました", "device": d}, nil
}
