package core

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// richCountsFrame is one immutable snapshot of a turn's running card.
// The worker owns intermediate network writes, so high-volume notifications
// cannot block the agent event reader.
type richCountsFrame struct {
	handle any
	card   string
	text   string
}

const (
	richCountsCardInterval = 2 * time.Second
	richCountsTextInterval = 200 * time.Millisecond
	richCountsAPITimeout   = 5 * time.Second
)

type richCountsUpdater struct {
	cancel  context.CancelFunc
	pending chan richCountsFrame
	done    chan struct{}
}

func newRichCountsUpdater(parent context.Context, updater MessageUpdater, streamer RichCardTextStreamer, platform string) *richCountsUpdater {
	ctx, cancel := context.WithCancel(parent)
	w := &richCountsUpdater{
		cancel:  cancel,
		pending: make(chan richCountsFrame, 1),
		done:    make(chan struct{}),
	}
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(richCountsTextInterval)
		defer ticker.Stop()
		var latest richCountsFrame
		var generation, fullGeneration uint64
		var lastText string
		lastFull := time.Now()
		var lastStream time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case frame := <-w.pending:
				latest = frame
				generation++
			case <-ticker.C:
				// Prefer the freshest snapshot over queued obsolete frames.
				select {
				case frame := <-w.pending:
					latest = frame
					generation++
				default:
				}
				if generation == fullGeneration || latest.handle == nil {
					continue
				}
				if time.Since(lastFull) >= richCountsCardInterval {
					apiCtx, done := context.WithTimeout(ctx, richCountsAPITimeout)
					err := updater.UpdateMessage(apiCtx, latest.handle, latest.card)
					done()
					if err != nil && !errors.Is(err, context.Canceled) {
						slog.Warn("rich counts: periodic card update failed", "platform", platform, "error", err)
					}
					lastFull = time.Now()
					fullGeneration = generation
					if err == nil {
						lastText = latest.text
					}
					continue
				}
				// Stream text at the existing 200ms cadence, serialized with
				// whole-card updates so old frames cannot overwrite new text.
				if streamer != nil && latest.text != "" && latest.text != lastText &&
					time.Since(lastStream) >= richCountsTextInterval {
					apiCtx, done := context.WithTimeout(ctx, richCountsAPITimeout)
					err := streamer.StreamRichCardText(apiCtx, latest.handle, latest.text)
					done()
					lastStream = time.Now()
					if err == nil {
						lastText = latest.text
					} else if errors.Is(err, ErrNotSupported) {
						// An inline-card preview cannot stream text through
						// CardKit; wait for the next full-card refresh instead
						// of retrying an unsupported operation every tick.
						streamer = nil
					} else if !errors.Is(err, context.Canceled) {
						slog.Warn("rich counts: streaming card text failed", "platform", platform, "error", err)
					}
				}
			}
		}
	}()
	return w
}

// Queue replaces an obsolete snapshot rather than blocking for network IO.
// Call Close before any Done/Stopped/Error update or before a new turn.
func (w *richCountsUpdater) Queue(frame richCountsFrame) {
	select {
	case w.pending <- frame:
	default:
		select {
		case <-w.pending:
		default:
		}
		select {
		case w.pending <- frame:
		default:
		}
	}
}

func (w *richCountsUpdater) Close() {
	if w == nil {
		return
	}
	w.cancel()
	<-w.done
}
