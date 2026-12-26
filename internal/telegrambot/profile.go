package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	BotName             = "Avari Keys"
	BotShortDescription = "Официальный бот Avari Keys: VPN-ключи, личный кабинет и Mini App в Telegram."
	BotDescription      = "Avari Keys — официальный бот для доступа к личному кабинету и VPN-ключам Avari.\n\n" +
		"Откройте Mini App, чтобы создать ключ, посмотреть подключения и управлять доступом. " +
		"Привязать Telegram к аккаунту можно в Web ЛК в разделе «Профиль».\n\n" +
		"Нажмите «Запустить», чтобы открыть приложение."
)

var defaultCommands = []botCommand{
	{Command: "start", Description: "Открыть Avari Keys"},
	{Command: "help", Description: "Помощь и команды"},
	{Command: "url", Description: "Ссылка на Mini App"},
}

var adminCommands = []botCommand{
	{Command: "start", Description: "Открыть Avari Keys"},
	{Command: "help", Description: "Помощь и команды"},
	{Command: "url", Description: "Ссылка на Mini App"},
	{Command: "status", Description: "Состояние Control Plane"},
	{Command: "requests", Description: "Заявки на регистрацию"},
	{Command: "approve", Description: "Одобрить заявку по ID"},
	{Command: "reject", Description: "Отклонить заявку с причиной"},
}

func (b *Bot) setMyCommands(ctx context.Context) error {
	return b.callJSON(ctx, "setMyCommands", map[string]any{
		"commands": defaultCommands,
	}, nil, defaultRequestTime)
}

func (b *Bot) setAdminCommands(ctx context.Context) {
	if b.cfg.Admin == nil {
		return
	}
	for _, userID := range b.cfg.Admin.AllowedUserIDs {
		payload := map[string]any{
			"scope":    map[string]any{"type": "chat", "chat_id": userID},
			"commands": adminCommands,
		}
		if err := b.callJSON(ctx, "setMyCommands", payload, nil, defaultRequestTime); err != nil {
			b.logger.Printf("telegram setMyCommands admin scope failed: %v", err)
		}
	}
}

func (b *Bot) setMenuButton(ctx context.Context) error {
	return b.callJSON(ctx, "setChatMenuButton", map[string]any{
		"menu_button": map[string]any{
			"type":    "web_app",
			"text":    b.cfg.MenuButtonText,
			"web_app": map[string]string{"url": b.cfg.StartURL},
		},
	}, nil, defaultRequestTime)
}

func (b *Bot) applyRuntimeConfig(ctx context.Context) error {
	if err := b.setMyCommands(ctx); err != nil {
		return fmt.Errorf("telegram setMyCommands failed: %w", err)
	}
	b.setAdminCommands(ctx)
	if err := b.setMenuButton(ctx); err != nil {
		return fmt.Errorf("telegram setChatMenuButton failed: %w", err)
	}
	return nil
}

// SetupProfile applies the public bot profile (name, descriptions, commands,
// Menu Button, avatar and conservative privacy settings) through the Bot API.
// BotFather-only settings, such as the description picture and the Main Mini
// App URL, are intentionally out of scope.
func (b *Bot) SetupProfile(ctx context.Context, profile ProfileConfig, avatar []byte) error {
	name := strings.TrimSpace(profile.Name)
	if name == "" {
		name = BotName
	}
	short := strings.TrimSpace(profile.ShortDescription)
	if short == "" {
		short = BotShortDescription
	}
	description := strings.TrimSpace(profile.Description)
	if description == "" {
		description = BotDescription
	}
	if utf8.RuneCountInString(name) > 64 {
		return errors.New("profile name must contain at most 64 characters")
	}
	if utf8.RuneCountInString(short) > 120 {
		return errors.New("short description must contain at most 120 characters")
	}
	if utf8.RuneCountInString(description) > 512 {
		return errors.New("description must contain at most 512 characters")
	}
	if len(avatar) > 0 {
		if len(avatar) < 3 || avatar[0] != 0xFF || avatar[1] != 0xD8 || avatar[2] != 0xFF {
			return errors.New("avatar must be a JPEG image")
		}
		if len(avatar) > maxAvatarBytes {
			return errors.New("avatar is too large")
		}
	}
	steps := []struct {
		label   string
		method  string
		payload map[string]any
	}{
		{"setMyName", "setMyName", map[string]any{"name": name}},
		{"setMyShortDescription", "setMyShortDescription", map[string]any{"short_description": short}},
		{"setMyDescription", "setMyDescription", map[string]any{"description": description}},
		{"setMySettings", "setMySettings", map[string]any{
			"can_join_groups":               false,
			"can_read_all_group_messages":   false,
			"supports_inline_queries":       false,
			"can_connect_to_business":       false,
			"can_manage_bots":               false,
			"supports_guest_queries":        false,
			"supports_join_request_queries": false,
			"has_topics_enabled":            false,
			"allows_users_to_create_topics": false,
			"has_topic_sidebar":             false,
		}},
	}
	for _, step := range steps {
		if err := b.callJSON(ctx, step.method, step.payload, nil, defaultRequestTime); err != nil {
			return fmt.Errorf("%s failed: %w", step.label, err)
		}
	}
	if err := b.applyRuntimeConfig(ctx); err != nil {
		return err
	}
	if len(avatar) > 0 {
		if err := b.setProfilePhotoStatic(ctx, avatar); err != nil {
			return fmt.Errorf("setMyProfilePhoto failed: %w", err)
		}
	}
	return nil
}

func (b *Bot) setProfilePhotoStatic(ctx context.Context, avatar []byte) error {
	return b.callMultipart(ctx, "setMyProfilePhoto", map[string]string{
		"photo": `{"type":"static","photo":"attach://avatar"}`,
	}, uploadFile{
		Field:       "avatar",
		Filename:    "avatar.jpg",
		ContentType: "image/jpeg",
		Data:        avatar,
	}, nil, defaultRequestTime)
}
