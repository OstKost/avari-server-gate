package telegrambot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponseBytes   = 2 << 20
	defaultRequestTime = 15 * time.Second
)

// APIError is a sanitized Telegram Bot API error. It never contains the Bot
// Token or the request URL.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string {
	description := sanitizeAPIText(e.Description, 200)
	if description == "" {
		description = "request failed"
	}
	return "telegram api error " + strconv.Itoa(e.Code) + ": " + description
}

type apiEnvelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

type botUser struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot"`
	Username string `json:"username"`
}

type update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *message       `json:"message"`
	CallbackQuery *callbackQuery `json:"callback_query"`
}

type telegramUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username,omitempty"`
}

type callbackQuery struct {
	ID      string        `json:"id"`
	From    *telegramUser `json:"from"`
	Message *message      `json:"message"`
	Data    string        `json:"data"`
}

type message struct {
	MessageID int64  `json:"message_id"`
	Date      int64  `json:"date"`
	Text      string `json:"text"`
	Chat      struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From *telegramUser `json:"from"`
}

type sentMessage struct {
	MessageID int64 `json:"message_id"`
	Sticker   *struct {
		FileID string `json:"file_id"`
	} `json:"sticker"`
}

type inlineKeyboard struct {
	InlineKeyboard [][]inlineButton `json:"inline_keyboard"`
}

type inlineButton struct {
	Text         string          `json:"text"`
	WebApp       *webAppInfo     `json:"web_app,omitempty"`
	URL          string          `json:"url,omitempty"`
	CallbackData string          `json:"callback_data,omitempty"`
	CopyText     *copyTextButton `json:"copy_text,omitempty"`
}

type copyTextButton struct {
	Text string `json:"text"`
}

type webAppInfo struct {
	URL string `json:"url"`
}

type botCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

type uploadFile struct {
	Field       string
	Filename    string
	ContentType string
	Data        []byte
}

func sanitizeAPIText(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	var out strings.Builder
	count := 0
	for _, r := range value {
		if count >= maxRunes {
			break
		}
		if r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		out.WriteRune(r)
		count++
	}
	return strings.TrimSpace(out.String())
}

func (b *Bot) callJSON(ctx context.Context, method string, payload any, out any, timeout time.Duration) error {
	if payload == nil {
		payload = map[string]any{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("encode request")
	}
	return b.callHTTP(ctx, method, "application/json", body, out, timeout)
}

// callMultipart sends one file part together with textual fields. Request
// bytes and files are never logged.
func (b *Bot) callMultipart(ctx context.Context, method string, fields map[string]string, file uploadFile, out any, timeout time.Duration) error {
	if file.Field == "" || file.Filename == "" || file.ContentType == "" || len(file.Data) == 0 || len(file.Data) > maxAvatarBytes {
		return errors.New("invalid upload")
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := writer.WriteField(key, fields[key]); err != nil {
			return errors.New("encode request")
		}
	}
	header := make(textproto.MIMEHeader)
	safeFilename := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(file.Filename)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, file.Field, safeFilename))
	header.Set("Content-Type", file.ContentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return errors.New("encode request")
	}
	if _, err := part.Write(file.Data); err != nil {
		return errors.New("encode request")
	}
	if err := writer.Close(); err != nil {
		return errors.New("encode request")
	}
	return b.callHTTP(ctx, method, writer.FormDataContentType(), buf.Bytes(), out, timeout)
}

func (b *Bot) callHTTP(ctx context.Context, method, contentType string, body []byte, out any, timeout time.Duration) error {
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, b.cfg.APIBase+"/bot"+b.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("build request")
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Accept", "application/json")
	response, err := b.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if requestCtx.Err() != nil {
			return errors.New("request timeout")
		}
		return errors.New("network request failed")
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return errors.New("read response failed")
	}
	if len(raw) > maxResponseBytes {
		return errors.New("response too large")
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("decode response: HTTP %d", response.StatusCode)
	}
	if !envelope.OK {
		apiErr := &APIError{Code: envelope.ErrorCode, Description: sanitizeAPIText(envelope.Description, 200)}
		if apiErr.Code == 0 {
			apiErr.Code = response.StatusCode
		}
		if envelope.Parameters != nil {
			apiErr.RetryAfter = envelope.Parameters.RetryAfter
		}
		return apiErr
	}
	if out != nil && len(envelope.Result) > 0 && string(envelope.Result) != "null" {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return errors.New("decode result failed")
		}
	}
	return nil
}
