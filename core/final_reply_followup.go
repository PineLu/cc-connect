package core

import (
	"context"
	"time"
)

// FinalReplyFollowupPreparer extracts optional platform metadata from a terminal
// reply. It must not deliver anything until the engine invokes the returned
// function: only then has the visible reply been successfully delivered.
type FinalReplyFollowupPreparer interface {
	PrepareFinalReplyFollowup(replyCtx any, finalText string, startedAt time.Time) (visibleText string, afterDelivery func(context.Context))
}

// InlineKnowledgeApproval attaches the verified tool receipts to the already
// delivered rich reply. A result without a receipt never changes the card.
type InlineKnowledgeApproval interface {
	SendCandidateAnchor(ctx context.Context, replyCtx any, finalCard string) (handle any, handled bool, err error)
	AttachInlineKnowledgeApproval(ctx context.Context, replyCtx, handle any, finalCard string, candidateIDs []string, startedAt time.Time)
}
