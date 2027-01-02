// Package web は家電を操作する Web UI と、その画面が使う JSON API、MCP の口を提供します。
package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/integrations"
	"github.com/syudead/home-assistant/mcpserver"
)

//go:embed static
var static embed.FS

// 応答しない連携部があっても、他の機器をこの時間で表示する。
const stateWait = 5 * time.Second

// Server は機器の状態を Hub に任せ、開いている画面すべてで共有します。
type Server struct {
	hub         *device.Hub
	connections *integrations.Connections
	hostname    string
	voice       func(context.Context) (net.Conn, error)
}

// New の hostname には、このPCに名前でアクセスするときのホスト名を渡します。
// voice は、声を Muse につなぐ中継(voice/relay/relay.py)へのつなぎ方です。なければ nil にします。
func New(hub *device.Hub, connections *integrations.Connections, hostname string, voice func(context.Context) (net.Conn, error)) *Server {
	return &Server{hub: hub, connections: connections, hostname: strings.ToLower(hostname), voice: voice}
}

func (s *Server) Handler() http.Handler {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/state", s.getState)
	version := contentHash(files)
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, version) })
	mux.HandleFunc("POST /api/send", s.postSend)
	mux.HandleFunc("GET /api/connections", s.getConnections)
	mux.HandleFunc("POST /api/connections", s.postConnection)
	mux.HandleFunc("POST /api/connections/pair", s.postPair)
	mux.HandleFunc("POST /api/connections/remove", s.postRemove)
	mux.HandleFunc("POST /api/connections/adb", s.postADB)
	mux.HandleFunc("GET /api/recordings", s.getRecordings)
	mux.Handle("GET /api/voice", s.voiceProxy())
	agent := mcpserver.Handler(s.hub)
	for _, method := range []string{"GET", "POST", "DELETE"} { // GET と DELETE には 405 を返す
		mux.Handle(method+" /mcp", agent)
	}
	return s.guard(mux)
}

// contentHash は、画面のファイルが変わると変わる値を返します。開いたままの画面が、古くなったことに気づくために使います。
func contentHash(files fs.FS) string {
	sum := sha256.New()
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, name)
		fmt.Fprintf(sum, "%s %d\n", name, len(content))
		sum.Write(content)
		return err
	})
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(sum.Sum(nil)[:8])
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
		policy := "default-src 'self'; frame-ancestors 'none'"
		if strings.HasPrefix(r.URL.Path, "/panel/") {
			policy += "; script-src 'self' 'wasm-unsafe-eval'" // 「Hey Muse」の検出器は WebAssembly で動く
		}
		w.Header().Set("Content-Security-Policy", policy)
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
	Devices   []device.Device `json:"devices"`
	FetchedAt *time.Time      `json:"fetchedAt"` // まだ取得できていなければ null
	// Errors があるとき、その連携部の機器は前回取得できた内容。
	Errors []string `json:"errors"`
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), stateWait)
	defer cancel()
	state := s.hub.State(ctx, r.URL.Query().Has("refresh"))
	res := stateResponse{Devices: state.Devices}
	if !state.FetchedAt.IsZero() {
		res.FetchedAt = &state.FetchedAt
	}
	for _, e := range state.Errors {
		res.Errors = append(res.Errors, e.Error())
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) postSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
		device.Command
	}
	if !readJSON(w, r, &req) {
		return
	}
	// 途中で画面を閉じられても、送信は最後まで行う。
	d, err := s.hub.Send(context.WithoutCancel(r.Context()), req.ID, req.Command)
	writeResult(w, d, err)
}

func (s *Server) getRecordings(w http.ResponseWriter, r *http.Request) {
	page, err := s.hub.Browse(r.Context(), r.URL.Query().Get("id"), device.Query{Limit: 10})
	writeResult(w, page, err)
}

// voiceProxy は、iPad の画面の WebSocket を声の中継に渡します。中継は、ほかからは届かない場所で動かします。
func (s *Server) voiceProxy() http.Handler {
	if s.voice == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, errors.New("声の中継を入れていません"))
		})
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(&url.URL{Scheme: "http", Host: "voice"}) },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return s.voice(ctx) },
			DisableKeepAlives: true},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			log.Println("声の中継につながりません:", err)
			writeError(w, http.StatusBadGateway, errors.New("声の中継につながりません"))
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// WebSocket は、ほかのサイトからもプリフライトなしでつなげる。マイクの音や返事を取られないように断る。
		// LAN のリバースプロキシは Host を書き換え、元の名前を X-Forwarded-Host に入れる。このヘッダーは、ページからは付けられない。
		origin, err := url.Parse(r.Header.Get("Origin"))
		if err != nil || origin.Host == "" ||
			!strings.EqualFold(origin.Host, r.Host) && !strings.EqualFold(origin.Host, r.Header.Get("X-Forwarded-Host")) {
			writeError(w, http.StatusForbidden, errors.New("このサイトからはつなげません"))
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

// ---- LAN の機器の登録。認証情報は受け取るだけで、応答には含めない ----

func (s *Server) getConnections(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.connections.List())
}

// postConnection の応答に pairing があれば、機器の画面に出たコードを postPair に送ると登録が終わる。
func (s *Server) postConnection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		Host       string `json:"host"`
		Credential string `json:"credential"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	pairing, err := s.connections.Add(r.Context(), integrations.Connection{Type: req.Type, Name: req.Name, Host: req.Host}, req.Credential)
	writeResult(w, map[string]string{"pairing": pairing}, err)
}

func (s *Server) postPair(w http.ResponseWriter, r *http.Request) {
	var req struct{ Pairing, Code string }
	if !readJSON(w, r, &req) {
		return
	}
	writeResult(w, struct{}{}, s.connections.Finish(r.Context(), req.Pairing, req.Code))
}

func (s *Server) postRemove(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID string }
	if !readJSON(w, r, &req) {
		return
	}
	writeResult(w, struct{}{}, s.connections.Remove(req.ID))
}

// postADB は、機器の画面で許可されるまで待つので、1分ほどかかることがある。
func (s *Server) postADB(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	writeResult(w, struct{}{}, s.connections.SetADB(r.Context(), req.ID, req.On))
}

func writeResult(w http.ResponseWriter, v any, err error) {
	var invalid *device.InvalidError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, v)
	case errors.Is(err, device.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, err)
	default:
		writeError(w, http.StatusBadGateway, err)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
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
