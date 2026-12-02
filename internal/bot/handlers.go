package bot

import (
	"fmt"
	"strings"
	"tgbot/internal/downloader"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

var safeTitleReplacer = strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")

// download audio and send it to user chat by request message
func (bot *Bot) handleRequest(chatID int64, messageID int, messageText string) {

	logBot(fmt.Sprintf("get: %s", messageText), chatID)

	// preparing (delete and send messages)

	if _, err := bot.API.Request(tgbotapi.NewDeleteMessage(chatID, messageID)); err != nil {
		logErr("Cant delete user request message", err, chatID)
	}

	statusMsg, err := bot.API.Send(tgbotapi.NewMessage(chatID, "Скачиваю аудио..."))
	if err != nil {
		logErr("Cant send status message", err, chatID)
	}

	audioData, err := downloader.Download(messageText)
	if err != nil {
		logErr("Cant download audio", err, chatID)
		return
	}

	// create tg audio

	safeTitle := safeTitleReplacer.Replace(audioData.Title)
	audio := tgbotapi.NewAudio(chatID, tgbotapi.FileBytes{
		Name:  safeTitle + ".m4a",
		Bytes: audioData.Data,
	})

	audio.Title = audioData.Title
	audio.Performer = audioData.Performer

	audio.Thumb = tgbotapi.FileBytes{
		Name:  safeTitle + "_thumb.jpg",
		Bytes: audioData.Thumbnail,
	}

	// sending audio

	if _, err := bot.API.Send(tgbotapi.NewEditMessageText(chatID, statusMsg.MessageID, "Отправляю: "+safeTitle)); err != nil {
		logErr("Cant update status message to 'sending' step", err, chatID)
		return
	}

	if _, err := bot.API.Send(audio); err != nil {

		logErr("Cant send audio", err, chatID)

		msg := tgbotapi.NewEditMessageText(chatID, statusMsg.MessageID, fmt.Sprintf("Не удалось отправить аудио, ошибка: %v", err))
		if _, err := bot.API.Send(msg); err != nil {
			logErr("Cant update status message to 'audio send error'", err, chatID)
		}
		return
	}

	if _, err := bot.API.Request(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID)); err != nil {
		logErr("Cant delete status message", err, chatID)
	}

	// success end

	logBot(fmt.Sprintf("sent success: %s", messageText), chatID)

}
