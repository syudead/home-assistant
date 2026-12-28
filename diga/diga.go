// Package diga は Panasonic のレコーダー DIGA を、LAN のリモコン機能で操作します。
// 仕様は公開されていないので、同じ方式のプレーヤーを扱う
// https://pypi.org/project/panacotta/ と実機の応答による。
package diga

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/syudead/home-assistant/device"
)

const timeout = 5 * time.Second

// Integration は1台の DIGA を共通 I/F につなぎます。
type Integration struct {
	name string
	host string
	http *http.Client
	// 予約のチャンネルの ID と名前。変わらないので、一度調べたら覚えておく。
	channels map[string]string

	mu       sync.Mutex // 以下の、録画の一覧を守る
	listings map[string]listing
	loads    map[string]*loading
}

var _ device.Integration = (*Integration)(nil)

func NewIntegration(name, host string) *Integration {
	return &Integration{
		name:     name,
		host:     host,
		channels: map[string]string{},
		listings: map[string]listing{},
		loads:    map[string]*loading{},
		// DIGA は応答のたびに接続を切る。LAN の機器なので、プロキシは通さない。
		http: &http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}},
	}
}

// Devices は DIGA に問い合わせません。状態の問い合わせ(cCMD_PST)はありますが、
// 応答から電源の状態を読み取れず、待機中の DIGA を起動させるおそれがあるためです。
func (in *Integration) Devices(context.Context) ([]device.Device, error) {
	return []device.Device{in.device()}, nil
}

func (in *Integration) Send(ctx context.Context, d device.Device, cmd device.Command) (device.Device, error) {
	var err error
	switch {
	case cmd.Recording != "":
		err = in.play(ctx, cmd.Recording, cmd.Position)
	case cmd.Position != nil:
		err = in.seek(ctx, *cmd.Position)
	default:
		err = in.call(ctx, "cCMD_RC_"+cmd.Button)
	}
	if err != nil {
		return d, err
	}
	return in.device(), nil
}

// Check は、状態を問い合わせて DIGA につながることを確かめます。待機中の DIGA は起動することがあります。
func (in *Integration) Check(ctx context.Context) error {
	err := in.call(ctx, "cCMD_PST")
	var refused refusedError
	if errors.As(err, &refused) { // 起動中などで断られても、DIGA であることは分かる
		return nil
	}
	return err
}

func (in *Integration) device() device.Device {
	return device.Device{ID: "recorder", Name: in.name, Certainty: device.Unknown, HasLibrary: true, HasSchedule: true, HasPlayback: true, Buttons: buttons}
}

// call は要求を1回だけ送ります。
func (in *Integration) call(ctx context.Context, command string) error {
	form := url.Values{command + ".x": {"100"}, command + ".y": {"100"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+in.host+"/WAN/dvdr/dvdr_ctrl.cgi", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "MEI-LAN-REMOTE-CALL") // これがないと無視される
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := in.http.Do(req)
	if err != nil {
		return fmt.Errorf("DIGA につながりません。電源と LAN を確かめてください: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("DIGA が要求を断りました (%s)", res.Status)
	}
	return parseResult(string(body))
}

// refusedError は、DIGA が操作を断ったときのメッセージです。
type refusedError string

func (e refusedError) Error() string { return "DIGA の応答: " + string(e) }

// parseResult は、応答の1行目の「コード,"メッセージ",…」を調べます。コード 00 が成功です。
func parseResult(body string) error {
	line, _, _ := strings.Cut(body, "\r\n")
	code, rest, _ := strings.Cut(line, ",")
	if code == "00" {
		return nil
	}
	if parts := strings.Split(rest, `"`); len(parts) > 2 && parts[1] != "" {
		return refusedError(parts[1])
	}
	return fmt.Errorf("DIGA が操作を受け付けませんでした (%.20q)", line)
}

// ID は、要求の cCMD_RC_ に続く名前です。
var buttons = []device.Button{
	{ID: "POWER", Name: "電源", Role: device.RolePower},
	{ID: "UP", Name: "上", Role: device.RoleUp},
	{ID: "DOWN", Name: "下", Role: device.RoleDown},
	{ID: "LEFT", Name: "左", Role: device.RoleLeft},
	{ID: "RIGHT", Name: "右", Role: device.RoleRight},
	{ID: "SELECT", Name: "決定", Role: device.RoleOK},
	{ID: "MLTNAVI", Name: "ホーム"},
	{ID: "RETURN", Name: "戻る"},
	{ID: "PLAYBACK", Name: "再生"},
	{ID: "PAUSE", Name: "一時停止"},
	{ID: "STOP", Name: "停止"},
	{ID: "SKIPREV", Name: "前へ"},
	{ID: "SKIPFWD", Name: "次へ"},
	{ID: "REV", Name: "早戻し"},
	{ID: "CUE", Name: "早送り"},
	{ID: "MNBACK", Name: "10秒戻し"},
	{ID: "MNSKIP", Name: "30秒送り"},
	{ID: "DSPSEL", Name: "画面表示", Group: "その他"},
	{ID: "PUPMENU", Name: "サブメニュー", Group: "その他"},
	{ID: "BLUE", Name: "青", Group: "その他"},
	{ID: "RED", Name: "赤", Group: "その他"},
	{ID: "GREEN", Name: "緑", Group: "その他"},
	{ID: "YELLOW", Name: "黄", Group: "その他"},
	{ID: "OP_CL", Name: "トレイ開閉", Group: "その他"},
}
