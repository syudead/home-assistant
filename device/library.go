package device

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Library は、録画のような中身の一覧を持つ機器の連携部が実装します。
type Library interface {
	// Browse は一覧の一部を返します。機器の状態は変えません。
	Browse(ctx context.Context, d Device, q Query) (Page, error)
}

// Query は一覧のどこを見るかです。
type Query struct {
	Folder string // 空なら、機器が既定とするフォルダ
	Text   string // 空でなければ、題名に含むものだけ。フォルダの中も探す
	Offset int
	Limit  int
}

// Page は一覧の一部です。
type Page struct {
	Entries []Entry `json:"entries"`
	Total   int     `json:"total"` // Offset と Limit で絞る前の件数
}

// Entry は、フォルダか録画1件です。
type Entry struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Folder bool   `json:"folder,omitempty"` // true なら、ID を Query.Folder に渡すと中を見られる

	Channel string `json:"channel,omitempty"`
	Start   string `json:"start,omitempty"` // 放送の日時。日本時間の 2006-01-02T15:04:05
	Seconds int    `json:"seconds,omitempty"`
	// ResumeSeconds は、続きから再生するときの位置です。
	ResumeSeconds int      `json:"resumeSeconds,omitempty"`
	Genres        []string `json:"genres,omitempty"`
}

// MaxEntries は1回に返す件数の上限です。
const MaxEntries = 100

const browseTimeout = 30 * time.Second

// Browse は、機器が持つ録画などの一覧を返します。
func (h *Hub) Browse(ctx context.Context, id string, q Query) (Page, error) {
	if q.Limit == 0 {
		q.Limit = 30
	}
	if q.Offset < 0 || q.Limit < 1 || q.Limit > MaxEntries {
		return Page{}, invalid("件数は 1〜%d で指定してください", MaxEntries)
	}
	return read(ctx, h, id, "録画などの一覧", func(ctx context.Context, lib Library, d Device) (Page, error) {
		return lib.Browse(ctx, d, q)
	})
}

// Scheduler は、録画予約を持つ機器の連携部が実装します。
type Scheduler interface {
	// Reservations は予約の一覧を返します。機器の状態は変えません。
	Reservations(ctx context.Context, d Device) ([]Reservation, error)
}

// Reservation は録画予約1件です。
type Reservation struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Channel string `json:"channel,omitempty"` // 機器が使うチャンネルの番号
	// Start は日本時間の 2006-01-02T15:04:05。毎週や毎日の予約では「毎週火曜 00:55」のように表す。
	Start   string `json:"start"`
	Seconds int    `json:"seconds,omitempty"`
	// Problem は、このままでは録画できないおそれがあるときの、機器が示す理由です。
	Problem string `json:"problem,omitempty"`
}

// Reservations は、機器が持つ録画予約の一覧を返します。
func (h *Hub) Reservations(ctx context.Context, id string) ([]Reservation, error) {
	return read(ctx, h, id, "録画予約", func(ctx context.Context, s Scheduler, d Device) ([]Reservation, error) {
		return s.Reservations(ctx, d)
	})
}

// Player は、再生中のものを読み取れる機器の連携部が実装します。
type Player interface {
	// Playback は今の再生の状態を返します。機器の状態は変えません。
	Playback(ctx context.Context, d Device) (Playback, error)
}

// Playback は再生の状態です。
type Playback struct {
	State    string `json:"state"` // playing, paused, stopped, loading
	App      string `json:"app,omitempty"`
	Title    string `json:"title,omitempty"`
	Position int    `json:"position,omitempty"` // 秒
	Duration int    `json:"duration,omitempty"` // 秒
}

// Playback は、機器が再生しているものを返します。
func (h *Hub) Playback(ctx context.Context, id string) (Playback, error) {
	return read(ctx, h, id, "再生の状態を読み取る機能", func(ctx context.Context, p Player, d Device) (Playback, error) {
		return p.Playback(ctx, d)
	})
}

// Screen は、画面を写せる機器の連携部が実装します。
type Screen interface {
	// Screen は今の画面の写しを JPEG で返します。機器の状態は変えません。
	Screen(ctx context.Context, d Device) ([]byte, error)
}

// Screen は、機器の今の画面の写しを JPEG で返します。
func (h *Hub) Screen(ctx context.Context, id string) ([]byte, error) {
	return read(ctx, h, id, "画面を写す機能", func(ctx context.Context, s Screen, d Device) ([]byte, error) {
		return s.Screen(ctx, d)
	})
}

// read は、連携部が C を実装していれば、操作と重ならないように f を呼びます。what はできないときに示す名前です。
func read[C, T any](ctx context.Context, h *Hub, id, what string, f func(context.Context, C, Device) (T, error)) (T, error) {
	var zero T
	key, local, _ := strings.Cut(id, ":")
	sources := h.list()
	i := slices.IndexFunc(sources, func(s *source) bool { return s.key == key })
	if i < 0 {
		return zero, ErrNotFound
	}
	s := sources[i]
	c, ok := s.in.(C)
	if !ok {
		return zero, invalid("この機器には、%sがありません", what)
	}
	ctx, cancel := context.WithTimeout(ctx, browseTimeout)
	defer cancel()
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.refresh(ctx, h.Now(), cacheTTL); err != nil {
		return zero, err
	}
	d, err := s.find(local)
	if err != nil {
		return zero, err
	}
	return f(ctx, c, d)
}
