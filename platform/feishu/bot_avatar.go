package feishu

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const (
	botAvatarRefreshInterval = 24 * time.Hour
	botAvatarRetryInterval   = time.Hour
	botAvatarRequestTimeout  = 30 * time.Second
)

type botAvatarRecord struct {
	BotOpenID     string    `json:"bot_open_id"`
	ContentSHA256 string    `json:"content_sha256"`
	ImageKey      string    `json:"image_key"`
	CheckedAt     time.Time `json:"checked_at"`
}
type botAvatarFile struct {
	Version int                        `json:"version"`
	Avatars map[string]botAvatarRecord `json:"avatars"`
}

type botAvatarState struct {
	record           atomic.Pointer[botAvatarRecord]
	refreshMu        sync.Mutex
	mu               sync.Mutex // invalidation and retry timestamps
	invalidKey       string
	nextAttempt      time.Time
	lastInvalidation time.Time
	wake             chan struct{}
}

type botAvatarLifecycle struct {
	mu      sync.Mutex
	dataDir string
	started bool
	info    feishuBotInfo
	cancel  context.CancelFunc
	current atomic.Pointer[botAvatarState]
}

var sharedBotAvatars sync.Map

func botAvatarIdentity(domain, appID, openID string) string {
	return strings.TrimRight(domain, "/") + ":" + appID + ":" + openID
}

func sharedBotAvatar(path, identity string) *botAvatarState {
	key := path + "\x00" + identity
	if v, ok := sharedBotAvatars.Load(key); ok {
		return v.(*botAvatarState)
	}
	value, _ := sharedBotAvatars.LoadOrStore(key, &botAvatarState{wake: make(chan struct{}, 1)})
	return value.(*botAvatarState)
}

func readBotAvatarFile(path string) (botAvatarFile, error) {
	doc := botAvatarFile{Version: 1, Avatars: map[string]botAvatarRecord{}}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		return botAvatarFile{}, fmt.Errorf("invalid avatar cache JSON: %w", err)
	}
	if doc.Version != 1 || doc.Avatars == nil {
		return botAvatarFile{}, errors.New("unsupported avatar cache format")
	}
	return doc, nil
}

func writeBotAvatarFile(path string, doc botAvatarFile) error {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".bot-avatars-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (s *botAvatarState) key() string {
	if r := s.record.Load(); r != nil {
		return r.ImageKey
	}
	return ""
}

func (s *botAvatarState) invalidate(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.record.Load(); r != nil && r.ImageKey == key {
		s.invalidKey = key
		s.record.Store(nil)
		now := time.Now()
		if s.lastInvalidation.IsZero() || now.Sub(s.lastInvalidation) >= botAvatarRetryInterval {
			s.nextAttempt = time.Time{}
			s.lastInvalidation = now
		} else {
			s.nextAttempt = s.lastInvalidation.Add(botAvatarRetryInterval)
		}
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// Publish a disk record only if it is for the current bot and has not been
// explicitly invalidated in this process.
func (s *botAvatarState) accept(record botAvatarRecord, openID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if record.BotOpenID != openID || record.ImageKey == "" || record.ImageKey == s.invalidKey {
		return false
	}
	s.record.Store(&record)
	return true
}

// One refresh transaction; the lock spans read, compare, upload and write so
// even independent processes cannot intentionally upload the same avatar twice.
func (s *botAvatarState) refresh(ctx context.Context, path, identity string, info feishuBotInfo,
	download func(context.Context, string) ([]byte, string, error),
	upload func(context.Context, []byte) (string, error)) error {
	if !s.refreshMu.TryLock() {
		return errors.New("avatar refresh in progress")
	}
	defer s.refreshMu.Unlock()
	now := time.Now()
	s.mu.Lock()
	deferred := now.Before(s.nextAttempt)
	invalid := s.invalidKey
	s.mu.Unlock()
	if deferred && invalid == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// A different bot/process may currently hold the shared file lock.
	// Wait only within the bounded background request, never on the render path.
	var unlock func()
	var err error
	for {
		unlock, err = lockBotAvatarFile(path + ".lock")
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("avatar cache lock: %w", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	defer unlock()
	now = time.Now()
	if err := ctx.Err(); err != nil {
		return err
	}
	doc, err := readBotAvatarFile(path)
	if err != nil {
		return err
	} // corrupt/unreadable cache: fail closed on upload
	r, ok := doc.Avatars[identity]
	s.mu.Lock()
	invalid = s.invalidKey
	deferred = now.Before(s.nextAttempt)
	if !deferred {
		s.nextAttempt = now.Add(botAvatarRetryInterval)
	}
	s.mu.Unlock()
	if ok && r.ImageKey == invalid && invalid != "" {
		delete(doc.Avatars, identity)
		if err := writeBotAvatarFile(path, doc); err != nil {
			return err
		}
		ok = false
	}
	if ok && r.BotOpenID == info.OpenID && r.ImageKey != "" {
		mem := s.record.Load()
		if mem == nil || !mem.CheckedAt.After(r.CheckedAt) {
			s.accept(r, info.OpenID)
		}
		if r.ImageKey != invalid && !r.CheckedAt.After(now) && now.Sub(r.CheckedAt) < botAvatarRefreshInterval {
			return nil
		}
	}
	if deferred {
		return nil
	}
	if info.AvatarURL == "" {
		return errors.New("bot avatar_url missing")
	}
	data, _, err := download(ctx, info.AvatarURL)
	if err != nil {
		return err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	if !ok || r.BotOpenID != info.OpenID || r.ImageKey == "" || r.ContentSHA256 != hash {
		// A successful upload whose persistence failed is still reusable in
		// this process. Try persisting that exact key before uploading again.
		mem := s.record.Load()
		if mem != nil && mem.BotOpenID == info.OpenID && mem.ContentSHA256 == hash && mem.ImageKey != "" && mem.ImageKey != invalid {
			r = *mem
		} else {
			key, err := upload(ctx, data)
			if err != nil {
				return err
			}
			if key == "" {
				return errors.New("empty avatar image key")
			}
			r = botAvatarRecord{BotOpenID: info.OpenID, ContentSHA256: hash, ImageKey: key}
		}
	}
	r.CheckedAt = now
	if !s.accept(r, info.OpenID) {
		return errors.New("avatar key invalidated during refresh")
	}
	doc.Avatars[identity] = r
	if err := writeBotAvatarFile(path, doc); err != nil {
		return err
	}
	s.mu.Lock()
	if current := s.record.Load(); current != nil && current.ImageKey == r.ImageKey && s.invalidKey == invalid {
		s.invalidKey = ""
	}
	s.mu.Unlock()
	return nil
}

func (p *Platform) rememberBotAvatarInfo(info feishuBotInfo) {
	p.avatar.mu.Lock()
	defer p.avatar.mu.Unlock()
	p.rememberBotInfoLocked(info)
}

// Reuse the bot-info cache independently of avatar rendering. Missing optional
// metadata must not discard a known name for the same bot.
func (p *Platform) rememberBotInfoLocked(info feishuBotInfo) {
	if info.OpenID == "" {
		return
	}
	if info.OpenID == p.avatar.info.OpenID && strings.TrimSpace(info.AppName) == "" {
		info.AppName = p.avatar.info.AppName
	}
	p.avatar.info = info
}

func (p *Platform) botName() string {
	p.avatar.mu.Lock()
	defer p.avatar.mu.Unlock()
	return p.avatar.info.AppName
}

func (p *Platform) startBotAvatar() {
	p.avatar.mu.Lock()
	p.avatar.started = true
	p.avatar.mu.Unlock()
	p.reconcileBotAvatar()
}

func (p *Platform) stopBotAvatar() {
	p.avatar.mu.Lock()
	defer p.avatar.mu.Unlock()
	p.avatar.started = false
	if p.avatar.cancel != nil {
		p.avatar.cancel()
		p.avatar.cancel = nil
	}
	p.avatar.current.Store(nil)
}

func (p *Platform) reconcileBotAvatar() {
	p.avatar.mu.Lock()
	defer p.avatar.mu.Unlock()
	cfg := p.cardTemplates.Load()
	if cfg == nil || !cfg.avatar || !p.avatar.started || !p.useInteractiveCard || p.avatar.dataDir == "" {
		if p.avatar.cancel != nil {
			p.avatar.cancel()
			p.avatar.cancel = nil
		}
		p.avatar.current.Store(nil)
		return
	}
	if p.avatar.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.avatar.cancel = cancel
	go p.runBotAvatar(ctx, filepath.Join(p.avatar.dataDir, "cache", "feishu", "bot-avatars.json"), p.avatar.info)
}

func (p *Platform) botAvatarKey() string {
	cfg := p.cardTemplates.Load()
	if cfg == nil || !cfg.avatar {
		return ""
	}
	if state := p.avatar.current.Load(); state != nil {
		return state.key()
	}
	return ""
}

func (p *Platform) runBotAvatar(ctx context.Context, path string, info feishuBotInfo) {
	for {
		if ctx.Err() != nil {
			return
		}
		requestCtx, cancel := context.WithTimeout(ctx, botAvatarRequestTimeout)
		var err error
		if info.OpenID == "" || info.AvatarURL == "" {
			var fetched feishuBotInfo
			fetched, err = p.fetchBotInfo(requestCtx)
			if err == nil {
				info = fetched
				p.avatar.mu.Lock()
				if ctx.Err() == nil {
					p.rememberBotInfoLocked(fetched)
				}
				p.avatar.mu.Unlock()
			}
		}
		state := p.avatar.current.Load()
		if err == nil && info.OpenID != "" {
			identity := botAvatarIdentity(p.domain, p.appID, info.OpenID)
			state = sharedBotAvatar(path, identity)
			if state.record.Load() == nil {
				if doc, readErr := readBotAvatarFile(path); readErr == nil {
					state.accept(doc.Avatars[identity], info.OpenID)
				}
			}
			p.avatar.mu.Lock()
			if ctx.Err() == nil {
				p.avatar.current.Store(state)
			}
			p.avatar.mu.Unlock()
			err = state.refresh(requestCtx, path, identity, info, fetchRichCardRemoteImage, p.uploadBotAvatarOnce)
		}
		cancel()
		if ctx.Err() != nil {
			return
		}
		// Cached avatars are checked at most daily. Failures back off;
		// an explicit key invalidation wakes the worker without blocking cards.
		if err != nil {
			slog.Warn("feishu: bot avatar refresh failed; keeping available card", "error_type", fmt.Sprintf("%T", err))
		}
		var wake <-chan struct{}
		if state != nil {
			wake = state.wake
		}
		delay := botAvatarRetryInterval
		if err == nil && state != nil {
			if r := state.record.Load(); r != nil {
				until := time.Until(r.CheckedAt.Add(botAvatarRefreshInterval))
				if until > 0 {
					delay = until
				}
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
		// Re-fetch avatar metadata after the cache's check interval or an
		// invalidation; the image URL may be signed or have changed.
		info.AvatarURL = ""
	}
}

// Images have no idempotency key. Unlike normal attachment delivery, do not
// retry an ambiguous upload transport failure inside the same refresh.
func (p *Platform) uploadBotAvatarOnce(ctx context.Context, data []byte) (string, error) {
	req := larkim.NewCreateImageReqBuilder().Body(larkim.NewCreateImageReqBodyBuilder().
		ImageType("message").Image(bytes.NewReader(data)).Build()).Build()
	resp, err := p.client.Im.Image.Create(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("avatar upload code=%d", resp.Code)
	}
	if resp.Data == nil || resp.Data.ImageKey == nil || *resp.Data.ImageKey == "" {
		return "", errors.New("avatar upload returned no key")
	}
	return *resp.Data.ImageKey, nil
}
