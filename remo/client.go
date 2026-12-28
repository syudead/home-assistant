// Package remo は Nature Remo Cloud API の最小クライアントです。
// 仕様: https://swagger.nature.global/
package remo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.nature.global"

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(token string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		Token:   token,
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

// APIError は 2xx 以外のレスポンスを表します。
type APIError struct {
	StatusCode int
	Body       string
	ResetAt    time.Time // 429 のときだけ設定される。不明ならゼロ値
}

func (e *APIError) Error() string {
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return "認証に失敗しました (401)。アクセストークンを確認してください"
	case http.StatusTooManyRequests:
		msg := "レート制限に達しました (429、上限は5分間に30リクエスト)"
		if !e.ResetAt.IsZero() {
			msg += "。解除予定: " + e.ResetAt.Local().Format("15:04:05")
		}
		return msg
	}
	return fmt.Sprintf("Nature API エラー (%d): %s", e.StatusCode, e.Body)
}

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var out []Device
	err := c.do(ctx, http.MethodGet, "/1/devices", nil, &out)
	return out, err
}

func (c *Client) Appliances(ctx context.Context) ([]Appliance, error) {
	var out []Appliance
	err := c.do(ctx, http.MethodGet, "/1/appliances", nil, &out)
	return out, err
}

// SetAircon は現在の設定に change を重ねて送信します。
// PowerOff でない限り、停止中のエアコンは電源が入ります。
func (c *Client) SetAircon(ctx context.Context, a Appliance, change AirconChange) (AirconSettings, error) {
	var out AirconSettings
	form, err := airconForm(a, change)
	if err != nil {
		return out, err
	}
	err = c.do(ctx, http.MethodPost, appliancePath(a.ID, "aircon_settings"), form, &out)
	return out, err
}

// PressLight は送信後に Nature 側が推定した照明の状態を返します。
func (c *Client) PressLight(ctx context.Context, applianceID, button string) (LightState, error) {
	var out LightState
	err := c.do(ctx, http.MethodPost, appliancePath(applianceID, "light"), url.Values{"button": {button}}, &out)
	return out, err
}

// PressTV は送信後に Nature 側が推定したテレビの状態を返します。
func (c *Client) PressTV(ctx context.Context, applianceID, button string) (TVState, error) {
	var out TVState
	err := c.do(ctx, http.MethodPost, appliancePath(applianceID, "tv"), url.Values{"button": {button}}, &out)
	return out, err
}

// SendSignal は学習済みの赤外線信号を送信します。
func (c *Client) SendSignal(ctx context.Context, signalID string) error {
	return c.do(ctx, http.MethodPost, "/1/signals/"+url.PathEscape(signalID)+"/send", nil, nil)
}

func appliancePath(id, action string) string {
	return "/1/appliances/" + url.PathEscape(id) + "/" + action
}

// do は自動リトライしません。操作系を再送すると、トグル式のボタンが
// 二重に押される恐れがあるためです。
func (c *Client) do(ctx context.Context, method, path string, form url.Values, out any) error {
	if c.Token == "" {
		return errors.New("アクセストークンが空です")
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		e := &APIError{StatusCode: res.StatusCode, Body: strings.TrimSpace(string(body))}
		if res.StatusCode == http.StatusTooManyRequests {
			if sec, err := strconv.ParseInt(res.Header.Get("X-Rate-Limit-Reset"), 10, 64); err == nil {
				e.ResetAt = time.Unix(sec, 0)
			}
		}
		return e
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("%s のレスポンスを解釈できません: %w", path, err)
	}
	return nil
}
