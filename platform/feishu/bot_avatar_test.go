package feishu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testAvatarState() *botAvatarState {
	return &botAvatarState{wake: make(chan struct{}, 1)}
}

func ageAvatarRecord(t *testing.T, path, identity string) {
	t.Helper()
	doc, err := readBotAvatarFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Avatars[identity]
	r.CheckedAt = time.Now().Add(-25 * time.Hour)
	doc.Avatars[identity] = r
	if err := writeBotAvatarFile(path, doc); err != nil {
		t.Fatal(err)
	}
}

func TestBotAvatarPersistentCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot-avatars.json")
	info := feishuBotInfo{OpenID: "bot-a", AvatarURL: "https://example.com/a?signature=first"}
	identity := botAvatarIdentity("https://open.feishu.cn", "cli-a", info.OpenID)
	content := "image-a"
	var uploads, downloads int
	download := func(context.Context, string) ([]byte, string, error) {
		downloads++
		return []byte(content), "image/png", nil
	}
	upload := func(context.Context, []byte) (string, error) {
		uploads++
		return fmt.Sprintf("img_%d", uploads), nil
	}
	refresh := func(state *botAvatarState) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := state.refresh(ctx, path, identity, info, download, upload); err != nil {
			t.Fatal(err)
		}
	}
	first := testAvatarState()
	refresh(first)
	if first.key() != "img_1" || uploads != 1 {
		t.Fatal("initial avatar not cached")
	}
	restarted := testAvatarState()
	refresh(restarted)
	if restarted.key() != first.key() || uploads != 1 || downloads != 1 {
		t.Fatalf("restart: key=%s uploads=%d downloads=%d", restarted.key(), uploads, downloads)
	}
	ageAvatarRecord(t, path, identity)
	info.AvatarURL = "https://example.com/a?signature=changed"
	stale := testAvatarState()
	refresh(stale)
	if stale.key() != first.key() || uploads != 1 || downloads != 2 {
		t.Fatal("same bytes reuploaded")
	}
	ageAvatarRecord(t, path, identity)
	content = "image-b"
	changed := testAvatarState()
	refresh(changed)
	if changed.key() != "img_2" || uploads != 2 {
		t.Fatal("new avatar not uploaded exactly once")
	}
	changed.invalidate("img_1")
	if changed.key() != "img_2" {
		t.Fatal("old card invalidated current avatar")
	}
	changed.invalidate("img_2")
	if changed.key() != "" {
		t.Fatal("invalid key still visible")
	}
	refresh(changed)
	if changed.key() != "img_3" || uploads != 3 {
		t.Fatal("invalid key not replaced")
	}
	changed.invalidate("img_3")
	refresh(changed)
	if changed.key() != "" || uploads != 3 {
		t.Fatal("repeated invalidation bypassed backoff")
	}
	doc, err := readBotAvatarFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Avatars[identity]; ok {
		t.Fatal("invalid key persisted")
	}
}

func TestBotAvatarConcurrentFileTransactions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot-avatars.json")
	info := feishuBotInfo{OpenID: "bot-a", AvatarURL: "https://example.com/avatar"}
	id := botAvatarIdentity("feishu", "app-a", info.OpenID)
	var uploads atomic.Int32
	download := func(context.Context, string) ([]byte, string, error) { return []byte("same"), "image/png", nil }
	upload := func(context.Context, []byte) (string, error) {
		time.Sleep(120 * time.Millisecond)
		return fmt.Sprintf("img_%d", uploads.Add(1)), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	states := []*botAvatarState{testAvatarState(), testAvatarState(), testAvatarState()}
	for _, state := range states {
		wg.Add(1)
		go func(state *botAvatarState) {
			defer wg.Done()
			if err := state.refresh(ctx, path, id, info, download, upload); err != nil {
				t.Error(err)
			}
		}(state)
	}
	wg.Wait()
	if uploads.Load() != 1 {
		t.Fatalf("uploads=%d", uploads.Load())
	}
	for _, state := range states {
		if state.key() != "img_1" {
			t.Fatal("cache not reused")
		}
	}
	info.OpenID = "bot-b"
	otherID := botAvatarIdentity("feishu", "app-b", info.OpenID)
	other := testAvatarState()
	if err := other.refresh(ctx, path, otherID, info, download, upload); err != nil {
		t.Fatal(err)
	}
	doc, err := readBotAvatarFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Avatars) != 2 || doc.Avatars[id].ImageKey != "img_1" || doc.Avatars[otherID].ImageKey != "img_2" {
		t.Fatal("identity isolation or cache write lost")
	}
	if sharedBotAvatar(path, id) != sharedBotAvatar(path, id) || sharedBotAvatar(path, id) == sharedBotAvatar(path, otherID) {
		t.Fatal("process registry not isolated")
	}
}

func TestBotAvatarFailureKeepsOldKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot-avatars.json")
	info := feishuBotInfo{OpenID: "bot", AvatarURL: "https://example.com/avatar"}
	id := "feishu:app:bot"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	download := func(context.Context, string) ([]byte, string, error) { return []byte("avatar"), "image/png", nil }
	upload := func(context.Context, []byte) (string, error) { return "img_old", nil }
	first := testAvatarState()
	if err := first.refresh(ctx, path, id, info, download, upload); err != nil {
		t.Fatal(err)
	}
	ageAvatarRecord(t, path, id)
	failDownload := func(context.Context, string) ([]byte, string, error) { return nil, "", errors.New("download failed") }
	failUpload := func(context.Context, []byte) (string, error) { return "", errors.New("upload failed") }
	for _, f := range []struct {
		d func(context.Context, string) ([]byte, string, error)
		u func(context.Context, []byte) (string, error)
	}{
		{failDownload, upload},
		{func(context.Context, string) ([]byte, string, error) { return []byte("changed"), "image/png", nil }, failUpload},
	} {
		state := testAvatarState()
		if err := state.refresh(ctx, path, id, info, f.d, f.u); err == nil || state.key() != "img_old" {
			t.Fatal("failure lost last valid avatar")
		}
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	state := testAvatarState()
	if err := state.refresh(ctx, path, id, info, download, func(context.Context, []byte) (string, error) {
		t.Fatal("corrupt cache must not upload")
		return "", nil
	}); err == nil || state.key() != "" {
		t.Fatal("corrupt cache did not fail safely")
	}
}
