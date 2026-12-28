package device

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// 状態を使い回す時間。Nature Remo の上限(5分間に30リクエスト)でも、
	// 1回の取得が2リクエストなので、画面を開いたままで10リクエストに収まる。
	cacheTTL = time.Minute
	// 更新の連打や、エラー中の再取得で上限を使い切らないための間隔。
	minInterval = 10 * time.Second
	// 繰り返し押すときに、機器が取りこぼさないための間隔。
	repeatInterval = 300 * time.Millisecond
)

// Hub は連携部を束ね、すべての機器を1つの一覧として扱えるようにします。
// 状態は連携部ごとに持つので、1つが止まっても他の機器は操作できます。
type Hub struct {
	Now func() time.Time

	mu      sync.RWMutex
	sources []*source // 使っている途中で変わるので、中身は書き換えずに差し替える
}

func NewHub() *Hub { return &Hub{Now: time.Now} }

// Add は連携部を加えます。key は機器の ID の前に付くので、変えないでください。
// name はエラーを知らせるときの名前です。
func (h *Hub) Add(key, name string, in Integration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sources = append(slices.Clone(h.sources), &source{key: key, name: name, in: in})
}

// Remove は連携部を外し、接続を閉じます。
func (h *Hub) Remove(key string) {
	h.mu.Lock()
	i := slices.IndexFunc(h.sources, func(s *source) bool { return s.key == key })
	if i < 0 {
		h.mu.Unlock()
		return
	}
	s := h.sources[i]
	h.sources = slices.Delete(slices.Clone(h.sources), i, i+1)
	h.mu.Unlock()
	s.close()
}

// Source は、Add に渡した連携部を返します。なければ nil です。
func (h *Hub) Source(key string) Integration {
	for _, s := range h.list() {
		if s.key == key {
			return s.in
		}
	}
	return nil
}

func (h *Hub) list() []*source {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sources
}

// Close は、io.Closer を実装した連携部の接続を閉じます。すぐに終わるプログラムが、
// 送った操作を相手が処理するまで待つために、最後に呼びます。
func (h *Hub) Close() {
	for _, s := range h.list() {
		s.close()
	}
}

func (s *source) close() {
	if c, ok := s.in.(io.Closer); ok {
		s.op.Lock()
		defer s.op.Unlock()
		if err := c.Close(); err != nil {
			log.Printf("%s の接続を閉じられません: %v", s.name, err)
		}
	}
}

type source struct {
	key, name string
	in        Integration

	// op は連携部を呼ぶ間ずっと保持する。操作を1つずつ順に送るため。
	op sync.Mutex

	// mu は以下の項目だけを守る。連携部を呼ぶ間は保持しない。
	mu        sync.Mutex
	devices   []Device  // 共有するので、中身は書き換えずに差し替える
	fetchedAt time.Time // 最後に取得できた時刻
	triedAt   time.Time // 最後に取得を試みた時刻
	blockedTo time.Time // 相手が指定した、再取得してよい時刻
	err       error
}

// State はすべての機器の状態です。
type State struct {
	Devices   []Device
	FetchedAt time.Time // 最も古い連携部の取得時刻。どれも取得できていなければゼロ値
	Errors    []SourceError
}

// SourceError は連携部から最新の状態を取得できなかったことを表します。
// 前回取得できた機器は State.Devices に残っています。
type SourceError struct {
	Source string
	Err    error
}

func (e SourceError) Error() string {
	return fmt.Sprintf("%s の最新の状態を取得できません。%v", e.Source, e.Err)
}

func (e SourceError) Unwrap() error { return e.Err }

// State は、必要なら取得し直して状態を返します。refresh なら新しいものを優先します。
// ctx が終わると、待つのをやめて手元の内容を返します。取得そのものは続きます。
func (h *Hub) State(ctx context.Context, refresh bool) State {
	maxAge := cacheTTL
	if refresh {
		maxAge = minInterval
	}
	sources := h.list()
	results := make([]chan error, len(sources))
	for i, s := range sources {
		results[i] = make(chan error, 1)
		go func() {
			if s.isFresh(h.Now(), maxAge) {
				results[i] <- nil
				return
			}
			s.op.Lock()
			defer s.op.Unlock()
			results[i] <- s.refresh(context.WithoutCancel(ctx), h.Now(), maxAge)
		}()
	}

	var out State
	for i, s := range sources {
		var err error
		select {
		case err = <-results[i]:
		case <-ctx.Done():
			// 両方そろっていたら、取得できたほうを使う。
			select {
			case err = <-results[i]:
			default:
				err = errors.New("応答に時間がかかっています")
			}
		}
		devices, fetchedAt := s.snapshot()
		for _, d := range devices {
			out.Devices = append(out.Devices, s.public(d))
		}
		if !fetchedAt.IsZero() && (out.FetchedAt.IsZero() || fetchedAt.Before(out.FetchedAt)) {
			out.FetchedAt = fetchedAt
		}
		if err != nil {
			out.Errors = append(out.Errors, SourceError{s.name, err})
		}
	}
	return out
}

// Send は機器に操作を1回だけ送り、送ったあとの状態を返します。
func (h *Hub) Send(ctx context.Context, id string, cmd Command) (Device, error) {
	key, local, _ := strings.Cut(id, ":")
	sources := h.list()
	i := slices.IndexFunc(sources, func(s *source) bool { return s.key == key })
	if i < 0 {
		return Device{}, ErrNotFound
	}
	s := sources[i]
	s.op.Lock()
	defer s.op.Unlock()

	_, fetchedAt := s.snapshot()
	if fetchedAt.IsZero() {
		if err := s.refresh(ctx, h.Now(), cacheTTL); err != nil {
			return Device{}, err
		}
	}
	d, err := s.find(local)
	if err != nil {
		return Device{}, err
	}
	// 温度調整は全項目をまとめて送る機器がある。古い状態で埋めると、リモコンなどで
	// 変えた設定を戻してしまうので、新しい状態を取得できなければ送らない。
	if d.Climate != nil {
		if err := s.refresh(ctx, h.Now(), cacheTTL); err != nil {
			return Device{}, err
		}
		if d, err = s.find(local); err != nil {
			return Device{}, err
		}
	}
	if err := d.Check(cmd); err != nil {
		return Device{}, err
	}
	times := max(cmd.Repeat, 1)
	cmd.Repeat = 0
	next := d
	for i := range times {
		if i > 0 {
			time.Sleep(repeatInterval)
		}
		if next, err = s.in.Send(ctx, next, cmd); err != nil {
			if times > 1 {
				err = fmt.Errorf("%d回のうち%d回目で止まりました: %w", times, i+1, err)
			}
			return Device{}, err
		}
	}
	s.replace(next)
	return s.public(next), nil
}

func (s *source) isFresh(now time.Time, maxAge time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err == nil && !s.fetchedAt.IsZero() && now.Sub(s.fetchedAt) < maxAge
}

// refresh は maxAge より古ければ取得し直します。op を保持して呼びます。
func (s *source) refresh(ctx context.Context, now time.Time, maxAge time.Duration) error {
	if s.isFresh(now, maxAge) {
		return nil
	}
	s.mu.Lock()
	err, wait := s.err, now.Sub(s.triedAt) < minInterval || now.Before(s.blockedTo)
	s.mu.Unlock()
	if err != nil && wait {
		return err
	}

	devices, err := s.in.Devices(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.triedAt, s.err, s.blockedTo = now, err, time.Time{}
	if err != nil {
		var retry interface{ RetryAt() time.Time }
		if errors.As(err, &retry) {
			s.blockedTo = retry.RetryAt()
		}
		log.Printf("%s の状態の取得に失敗: %v", s.name, err)
		return err
	}
	s.devices, s.fetchedAt = devices, now
	return nil
}

func (s *source) snapshot() ([]Device, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.devices, s.fetchedAt
}

func (s *source) find(id string) (Device, error) {
	devices, _ := s.snapshot()
	i := slices.IndexFunc(devices, func(d Device) bool { return d.ID == id })
	if i < 0 {
		return Device{}, ErrNotFound
	}
	return devices[i], nil
}

func (s *source) replace(next Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices = slices.Clone(s.devices)
	for i, d := range s.devices {
		if d.ID == next.ID {
			s.devices[i] = next
		}
	}
}

// public は、連携部の中の ID を Hub 全体で一意な ID に変えます。
func (s *source) public(d Device) Device {
	d.ID = s.key + ":" + d.ID
	return d
}
