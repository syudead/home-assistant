// Package web は家電を操作する Web UI と、その画面が使う JSON API を提供します。
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/syudead/home-assistant/remo"
)

//go:embed static
var static embed.FS

const (
	// Nature API の上限は5分間に30リクエスト。1回の更新で2リクエスト使うので、
	// 画面を開いたままでも5分間に10リクエストに収まり、残りを操作に回せる。
	cacheTTL = time.Minute
	// 「更新」ボタンの連打や、エラー中の再取得で上限を使い切らないための間隔。
	minInterval = 10 * time.Second
)

// Server は Nature Remo の状態を1つのキャッシュで持ち、開いている画面すべてで共有します。
type Server struct {
	client   *remo.Client
	hostname string
	now      func() time.Time

	// mu は API 呼び出し中も保持する。操作を1つずつ順に送るため。
	mu         sync.Mutex
	devices    []remo.Device
	appliances []remo.Appliance
	fetchedAt  time.Time // 最後に取得できた時刻
	triedAt    time.Time // 最後に取得を試みた時刻
	blockedTo  time.Time // レート制限の解除予定
	fetchErr   error
}

// New の hostname には、このPCに名前でアクセスするときのホスト名を渡します。
func New(client *remo.Client, hostname string) *Server {
	return &Server{client: client, hostname: strings.ToLower(hostname), now: time.Now}
}

func (s *Server) Handler() http.Handler {
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/state", s.getState)
	mux.HandleFunc("POST /api/aircon", s.postAircon)
	mux.HandleFunc("POST /api/press", s.postPress)
	return s.guard(mux)
}

// guard は、同じブラウザで開いた無関係なサイトから家電を操作されるのを防ぎます。
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// DNS リバインディング対策。攻撃者のドメイン名で届いたものを断る。
		if !s.allowedHost(r.Host) {
			writeError(w, http.StatusForbidden, errors.New("このホスト名ではアクセスできません"))
			return
		}
		// CSRF 対策。他サイトから application/json を送るにはプリフライトが必要で、
		// このサーバーはそれを許可しない。
		if r.Method == http.MethodPost {
			if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
				writeError(w, http.StatusUnsupportedMediaType, errors.New("Content-Type は application/json にしてください"))
				return
			}
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowedHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" || net.ParseIP(host) != nil {
		return true
	}
	if s.hostname == "" {
		return false
	}
	name, domain, _ := strings.Cut(host, ".")
	// ts.net の DNS は Tailscale が管理していて、攻撃者は宛先を変えられない。
	return name == s.hostname && (domain == "" || domain == "local" || strings.HasSuffix(domain, ".ts.net"))
}

type stateResponse struct {
	Devices    []remo.Device    `json:"devices"`
	Appliances []remo.Appliance `json:"appliances"`
	FetchedAt  time.Time        `json:"fetchedAt"`
	// Error があるとき、他の項目は前回取得できた内容。
	Error string `json:"error,omitempty"`
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maxAge := cacheTTL
	if r.URL.Query().Has("refresh") {
		maxAge = minInterval
	}
	err := s.refresh(r.Context(), maxAge)
	if err != nil && s.fetchedAt.IsZero() {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	res := stateResponse{Devices: s.devices, Appliances: s.appliances, FetchedAt: s.fetchedAt}
	if err != nil {
		res.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}

// refresh は maxAge より古ければ取得し直します。mu を保持して呼びます。
func (s *Server) refresh(ctx context.Context, maxAge time.Duration) error {
	now := s.now()
	if s.fetchErr == nil && !s.fetchedAt.IsZero() && now.Sub(s.fetchedAt) < maxAge {
		return nil
	}
	if s.fetchErr != nil && (now.Sub(s.triedAt) < minInterval || now.Before(s.blockedTo)) {
		return s.fetchErr
	}

	// 途中で画面を閉じられても取得は続ける。中断をエラーとして覚えないため。
	// 時間の上限は remo.Client のタイムアウトに任せる。
	ctx = context.WithoutCancel(ctx)
	appliances, err := s.client.Appliances(ctx)
	var devices []remo.Device
	if err == nil {
		devices, err = s.client.Devices(ctx)
	}
	s.triedAt, s.fetchErr = now, err
	if err != nil {
		var apiErr *remo.APIError
		if errors.As(err, &apiErr) {
			s.blockedTo = apiErr.ResetAt
		}
		log.Println("状態の取得に失敗:", err)
		return err
	}
	s.appliances, s.devices, s.fetchedAt = appliances, devices, now
	return nil
}

func (s *Server) find(id string) (*remo.Appliance, error) {
	i := slices.IndexFunc(s.appliances, func(a remo.Appliance) bool { return a.ID == id })
	if i < 0 {
		return nil, errors.New("家電が見つかりません。画面を更新してください")
	}
	return &s.appliances[i], nil
}

func (s *Server) postAircon(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		Mode string `json:"mode"`
		Temp string `json:"temp"`
		Vol  string `json:"vol"`
		Dir  string `json:"dir"`
		DirH string `json:"dirh"`
		Off  bool   `json:"off"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// 送信には全項目が要る。古い状態で埋めると、リモコンやアプリで
	// 変えた設定を戻してしまうので、取得できなければ送らない。
	if err := s.refresh(r.Context(), cacheTTL); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	a, err := s.find(req.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	settings, err := s.client.SetAircon(context.WithoutCancel(r.Context()), *a, remo.AirconChange{
		Mode: req.Mode, Temp: req.Temp, Vol: req.Vol, Dir: req.Dir, DirH: req.DirH, PowerOff: req.Off,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	a.Settings = &settings
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) postPress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`   // light, tv, signal
		Button string `json:"button"` // signal のときは信号の ID
	}
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetchedAt.IsZero() {
		if err := s.refresh(r.Context(), cacheTTL); err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
	}
	a, err := s.find(req.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if !hasButton(a, req.Kind, req.Button) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%s に %q というボタンはありません", a.Nickname, req.Button))
		return
	}

	ctx := context.WithoutCancel(r.Context())
	switch req.Kind {
	case "light":
		var state remo.LightState
		if state, err = s.client.PressLight(ctx, a.ID, req.Button); err == nil {
			a.Light.State = &state
		}
	case "tv":
		err = s.client.PressTV(ctx, a.ID, req.Button)
	case "signal":
		err = s.client.SendSignal(ctx, req.Button)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func hasButton(a *remo.Appliance, kind, button string) bool {
	if kind == "signal" {
		return slices.ContainsFunc(a.Signals, func(s remo.Signal) bool { return s.ID == button })
	}
	set := map[string]*remo.ButtonSet{"light": a.Light, "tv": a.TV}[kind]
	return set != nil && slices.Contains(set.Buttons, remo.Button{Name: button})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("リクエストを解釈できません: %w", err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Println("応答の書き込みに失敗:", err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
