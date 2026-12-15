package sender

import (
	"context"
	"fmt"
	"strings"
	"tgbot/internal/model"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

var safeTitleReplacer = strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")

func (s *Sender) Audio(ctx context.Context, chatID int64, audio model.DownloadedAudio) error {

	if err := ctx.Err(); err != nil {
		return err
	}

	safeTitle := safeTitleReplacer.Replace(audio.Title)

	msg := tgbotapi.NewAudio(chatID, tgbotapi.FileBytes{
		Name:  safeTitle + ".m4a",
		Bytes: audio.Data,
	})

	msg.Title = audio.Title
	msg.Performer = audio.Performer

	if len(audio.Thumbnail) > 0 {
		msg.Thumb = tgbotapi.FileBytes{
			Name:  safeTitle + "_thumb.jpg",
			Bytes: audio.Thumbnail,
		}
	}

	if _, err := s.api.Send(msg); err != nil {
		return fmt.Errorf("send audio: %w", err)
	}

	return nil

}
