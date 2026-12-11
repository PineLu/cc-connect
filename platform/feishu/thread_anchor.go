package feishu

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

func threadAnchorStateDir(dataDir, domain, platform, project, appID string) string {
	if dataDir == "" {
		return ""
	}
	// Separate bots and projects that share a daemon data directory.
	scope := sha256.Sum256([]byte(strings.Join([]string{domain, platform, project, appID}, "\x00")))
	return filepath.Join(dataDir, "feishu-thread-anchors", fmt.Sprintf("%x", scope))
}

func isThreadReplyMessageID(id string) bool {
	return len(id) > len("om_") && strings.HasPrefix(id, "om_")
}

func (p *Platform) threadAnchorPath(chatID, threadID string) string {
	key := sha256.Sum256([]byte(chatID + "\x00" + threadID))
	return filepath.Join(p.threadAnchorDir, fmt.Sprintf("%x", key))
}

func (p *Platform) readThreadAnchor(chatID, threadID string) (string, error) {
	if p.threadAnchorDir == "" {
		return "", fmt.Errorf("thread reply anchor storage is not configured")
	}
	raw, err := os.ReadFile(p.threadAnchorPath(chatID, threadID))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no saved message ID; mention the bot again in that thread")
	}
	if err != nil {
		return "", fmt.Errorf("read saved thread reply anchor: %w", err)
	}
	if id := string(raw); isThreadReplyMessageID(id) {
		return id, nil
	}
	return "", fmt.Errorf("invalid saved message ID; mention the bot again in that thread")
}

func (p *Platform) rememberThreadAnchor(chatID, threadID, messageID string) {
	if p.threadAnchorDir == "" || chatID == "" || !strings.HasPrefix(threadID, "omt_") || !isThreadReplyMessageID(messageID) {
		return
	}
	if saved, _ := p.readThreadAnchor(chatID, threadID); saved == messageID {
		return
	}
	if err := core.AtomicWriteFile(p.threadAnchorPath(chatID, threadID), []byte(messageID), 0o600); err != nil {
		slog.Warn(p.tag()+": failed to persist thread reply anchor", "thread_id", threadID, "error", err)
	}
}
