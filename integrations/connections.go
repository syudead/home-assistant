package integrations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/syudead/home-assistant/androidtv"
	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/diga"
)

// Connection は、画面から登録した機器です。
type Connection struct {
	ID   string `json:"id"` // Hub が機器の ID の前に付ける
	Type string `json:"type"`
	Name string `json:"name"`
	Host string `json:"host"`
	ADB  *bool  `json:"adb,omitempty"` // ADB を使っているか。使えない種類の機器では nil
}

// saved はファイルに保存する内容です。Credential があれば機器を操作できるので、
// Connection には含めず、画面や API に出ないようにします。
type saved struct {
	Connection
	Credential string `json:"credential,omitempty"`
}

// opened は登録した機器の連携部です。
type opened interface {
	device.Integration
	// Check は、機器を動かさずに、つながることを確かめます。
	Check(context.Context) error
}

type kind struct {
	// pair は、機器の画面に出るコードで登録し、認証情報を返します。要らない機器では nil です。
	pair func(ctx context.Context, host string, askCode func() (string, error)) (string, error)
	open func(saved) (opened, error)
}

var kinds = map[string]kind{
	"androidtv": {
		pair: androidtv.Pair,
		open: func(s saved) (opened, error) {
			return androidtv.NewIntegration(s.Name, s.Host, s.Credential, s.ADB != nil && *s.ADB)
		},
	},
	"diga": {
		open: func(s saved) (opened, error) { return diga.NewIntegration(s.Name, s.Host), nil },
	},
}

// Connections は、LAN の機器の登録を扱います。登録はファイルに保存し、起動時に読み込みます。
type Connections struct {
	hub   *device.Hub
	path  string
	kinds map[string]kind

	mu       sync.Mutex
	list     []saved
	loadErr  error // 読めなかった登録を上書きで失わないよう、あれば変更を断る
	pairings map[string]*pairing
}

// pairing は、コードの入力を待っている登録です。
type pairing struct {
	saved
	code   chan string
	result chan error
	cancel context.CancelFunc
}

// 機器の画面に出たコードが入力されるのを待つ時間。
const codeWait = 5 * time.Minute

func openConnections(hub *device.Hub, path string, kinds map[string]kind) *Connections {
	c := &Connections{hub: hub, path: path, kinds: kinds, pairings: map[string]*pairing{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c
	}
	if err == nil {
		err = json.Unmarshal(b, &c.list)
	}
	if err != nil {
		c.loadErr = fmt.Errorf("機器の登録を読み込めません: %w", err)
		return c
	}
	for _, s := range c.list {
		in, err := c.open(s)
		if err != nil {
			c.loadErr = fmt.Errorf("%s の登録を読み込めません: %w", s.Name, err)
			continue
		}
		hub.Add(s.ID, s.Name, in)
	}
	return c
}

func (c *Connections) open(s saved) (opened, error) {
	k, ok := c.kinds[s.Type]
	if !ok {
		return nil, fmt.Errorf("種類 %q には対応していません", s.Type)
	}
	return k.open(s)
}

// Err は、起動時に登録を読み込めなかったときのエラーです。
func (c *Connections) Err() error { return c.loadErr }

// List は登録した機器を返します。認証情報は含みません。
func (c *Connections) List() []Connection {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []Connection{}
	for _, s := range c.list {
		if _, ok := c.hub.Source(s.ID).(adbUser); ok && s.ADB == nil {
			s.ADB = new(bool)
		}
		out = append(out, s.Connection)
	}
	return out
}

// Add は機器を登録します。画面に出るコードの入力が要る機器では、まだ登録せずに
// 待ち受けの ID を返すので、Finish にコードを渡します。
// credential は、登録済みの認証情報を移すときに指定します。
func (c *Connections) Add(ctx context.Context, conn Connection, credential string) (pairingID string, err error) {
	conn.Name, conn.Host = strings.TrimSpace(conn.Name), strings.TrimSpace(conn.Host)
	k, ok := c.kinds[conn.Type]
	if !ok {
		return "", &device.InvalidError{Reason: "機器の種類を選んでください"}
	}
	if conn.Name == "" || len(conn.Name) > 100 {
		return "", &device.InvalidError{Reason: "名前を入力してください"}
	}
	// ログイン機能がないので、LAN の外や自分自身に接続させる踏み台にならないようにする。
	if ip, err := netip.ParseAddr(conn.Host); err != nil || !ip.IsPrivate() || ip.Zone() != "" {
		return "", &device.InvalidError{Reason: "192.168.0.10 のような、家の LAN の IP アドレスを入力してください"}
	}
	conn.ID = conn.Type + "-" + randomID()
	s := saved{conn, credential}
	if k.pair == nil || credential != "" {
		return "", c.add(ctx, s)
	}
	return c.startPairing(ctx, k, s)
}

func (c *Connections) startPairing(ctx context.Context, k kind, s saved) (string, error) {
	pairCtx, cancel := context.WithTimeout(context.Background(), codeWait)
	p := &pairing{saved: s, code: make(chan string), result: make(chan error, 1), cancel: cancel}
	asked := make(chan struct{})
	id := randomID()

	c.mu.Lock()
	for _, old := range c.pairings { // 機器の画面に出せるコードは1つだけ
		old.cancel()
	}
	c.pairings[id] = p
	c.mu.Unlock()

	go func() {
		defer cancel()
		credential, err := k.pair(pairCtx, s.Host, func() (string, error) {
			close(asked)
			select {
			case code := <-p.code:
				return code, nil
			case <-pairCtx.Done():
				return "", errors.New("コードの入力を待つ時間が過ぎました。もう一度登録してください")
			}
		})
		c.mu.Lock()
		delete(c.pairings, id)
		c.mu.Unlock()
		if err == nil {
			p.Credential = credential
			err = c.add(pairCtx, p.saved)
		}
		p.result <- err
	}()
	select {
	case <-asked:
		return id, nil
	case err := <-p.result:
		return "", err
	case <-ctx.Done():
		cancel()
		return "", ctx.Err()
	}
}

// Finish は、機器の画面に出たコードで登録を終えます。
func (c *Connections) Finish(ctx context.Context, pairingID, code string) error {
	c.mu.Lock()
	p := c.pairings[pairingID]
	c.mu.Unlock()
	expired := &device.InvalidError{Reason: "コードの有効期限が切れました。もう一度登録してください"}
	if p == nil {
		return expired
	}
	select {
	case p.code <- code:
	case err := <-p.result:
		return errors.Join(expired, err)
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-p.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Connections) add(ctx context.Context, s saved) error {
	in, err := c.open(s)
	if err != nil {
		return err
	}
	if err := in.Check(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.save(append(slices.Clone(c.list), s)); err != nil {
		return err
	}
	c.hub.Add(s.ID, s.Name, in)
	return nil
}

// adbUser は、ADB を使える機器の連携部が実装します。
type adbUser interface {
	// SetADB は、オンにするとき、機器の画面で許可されるのを待ちます。
	SetADB(ctx context.Context, on bool) error
}

// SetADB は、登録した機器で ADB を使うかを変えます。
func (c *Connections) SetADB(ctx context.Context, id string, on bool) error {
	in, ok := c.hub.Source(id).(adbUser)
	if !ok {
		return device.ErrNotFound
	}
	if err := in.SetADB(ctx, on); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.list, func(s saved) bool { return s.ID == id })
	if i < 0 {
		return device.ErrNotFound
	}
	list := slices.Clone(c.list)
	list[i].ADB = &on
	return c.save(list)
}

// Remove は登録を消します。
func (c *Connections) Remove(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.list, func(s saved) bool { return s.ID == id })
	if i < 0 {
		return device.ErrNotFound
	}
	if err := c.save(slices.Delete(slices.Clone(c.list), i, i+1)); err != nil {
		return err
	}
	c.hub.Remove(id)
	return nil
}

// save は mu を保持して呼びます。書き込みの途中で止まっても、前の内容が残ります。
func (c *Connections) save(list []saved) error {
	if c.loadErr != nil {
		return c.loadErr
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return fmt.Errorf("機器の登録を保存できません: %w", err)
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("機器の登録を保存できません: %w", err)
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return fmt.Errorf("機器の登録を保存できません: %w", err)
	}
	c.list = list
	return nil
}

func randomID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}
