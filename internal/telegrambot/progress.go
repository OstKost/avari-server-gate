package telegrambot

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"
)

type progress struct {
	b      *Bot
	chatID int64
	action string

	cancel   context.CancelFunc
	done     chan struct{}
	stopOnce sync.Once

	mu               sync.Mutex
	stickerMessageID int64
}

// startProgress sends a native chat action immediately and, if the operation
// takes longer than loader_delay_ms, shows a temporary branded sticker. Stop
// removes the sticker after the final reply has been sent.
func (b *Bot) startProgress(ctx context.Context, chatID int64, action string) *progress {
	if err := b.sendChatAction(ctx, chatID, action); err != nil && ctx.Err() == nil {
		b.logger.Printf("telegram sendChatAction failed: %v", err)
	}
	pctx, cancel := context.WithCancel(ctx)
	p := &progress{
		b:      b,
		chatID: chatID,
		action: action,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go p.run(pctx)
	return p
}

func (p *progress) run(ctx context.Context) {
	defer close(p.done)
	typingTicker := time.NewTicker(4 * time.Second)
	defer typingTicker.Stop()
	typingC := typingTicker.C
	stickerTimer := time.NewTimer(p.b.cfg.loaderDelay)
	defer stickerTimer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stickerTimer.C:
			// Let an already-started sticker request finish even if Stop cancels
			// the progress context; Stop waits for run to exit and then deletes
			// the sticker. Otherwise Telegram could keep an orphan sticker.
			stickerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			messageID, err := p.b.sendLoadingSticker(stickerCtx, p.chatID)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					p.b.logger.Printf("telegram loading sticker failed: %v", err)
				}
				continue
			}
			p.mu.Lock()
			p.stickerMessageID = messageID
			p.mu.Unlock()
			typingC = nil
		case <-typingC:
			if err := p.b.sendChatAction(ctx, p.chatID, p.action); err != nil && ctx.Err() == nil {
				p.b.logger.Printf("telegram sendChatAction failed: %v", err)
			}
		}
	}
}

func (p *progress) Stop() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() {
		p.cancel()
		<-p.done
		p.mu.Lock()
		messageID := p.stickerMessageID
		p.mu.Unlock()
		if messageID == 0 {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.b.deleteMessage(cleanupCtx, p.chatID, messageID); err != nil {
			p.b.logger.Printf("telegram deleteMessage failed: %v", err)
		}
	})
}

func (b *Bot) sendLoadingSticker(ctx context.Context, chatID int64) (int64, error) {
	b.stickerMu.Lock()
	defer b.stickerMu.Unlock()
	if b.stickerFileID != "" {
		var msg sentMessage
		err := b.callJSON(ctx, "sendSticker", map[string]any{
			"chat_id":              chatID,
			"sticker":              b.stickerFileID,
			"disable_notification": true,
		}, &msg, defaultRequestTime)
		if err == nil {
			return msg.MessageID, nil
		}
		if ctx.Err() != nil {
			return 0, err
		}
		b.logger.Printf("telegram loading sticker by file_id failed, reuploading: %v", err)
		b.stickerFileID = ""
	}
	if len(loaderSticker) == 0 {
		return 0, errors.New("loading sticker is empty")
	}
	var msg sentMessage
	err := b.callMultipart(ctx, "sendSticker", map[string]string{
		"chat_id":              strconv.FormatInt(chatID, 10),
		"disable_notification": "true",
	}, uploadFile{
		Field:       "sticker",
		Filename:    "avari-loader.webm",
		ContentType: "video/webm",
		Data:        loaderSticker,
	}, &msg, defaultRequestTime)
	if err != nil {
		return 0, err
	}
	if msg.Sticker != nil && msg.Sticker.FileID != "" {
		b.stickerFileID = msg.Sticker.FileID
	}
	return msg.MessageID, nil
}
