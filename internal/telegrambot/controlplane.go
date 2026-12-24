package telegrambot

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	botAPIKeyDeriveLabel = "avari-control-plane:bot-api:v1"
	botAPIKeyHeader      = "X-Avari-Bot-Key"
	telegramUserIDHeader = "X-Telegram-User-Id"
	maxCPResponseBytes   = 1 << 20
	cpRequestTimeout     = 20 * time.Second
)

// deriveBotAPIKey must match deriveBotAPIKey in avari-control-plane. The Bot
// Token itself is never sent to the Control Plane bot API.
func deriveBotAPIKey(botToken string) string {
	mac := hmac.New(sha256.New, []byte(botToken))
	_, _ = mac.Write([]byte(botAPIKeyDeriveLabel))
	return hex.EncodeToString(mac.Sum(nil))
}

type cpAPIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
}

func (e *cpAPIError) Error() string {
	return fmt.Sprintf("control plane API error %d: %s", e.StatusCode, e.Code)
}

type cpErrorEnvelope struct {
	Error *struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	} `json:"error"`
}

type cpAdminStatus struct {
	Status               string `json:"status"`
	CheckedAt            string `json:"checked_at"`
	PendingRegistrations int    `json:"pending_registrations"`
	Nodes                struct {
		Healthy   int `json:"healthy"`
		Unhealthy int `json:"unhealthy"`
		Unknown   int `json:"unknown"`
		Total     int `json:"total"`
	} `json:"nodes"`
}

type cpRegistration struct {
	RegistrationID   string  `json:"registration_id"`
	UserID           string  `json:"user_id"`
	Login            string  `json:"login"`
	Note             *string `json:"note"`
	TelegramUsername *string `json:"telegram_username"`
	TelegramUserID   *string `json:"telegram_user_id"`
	Status           string  `json:"status"`
	Reason           *string `json:"reason"`
	DecidedBy        *string `json:"decided_by"`
	SubmittedAt      string  `json:"submitted_at"`
	DecidedAt        *string `json:"decided_at"`
}

type cpAdminRegistrations struct {
	Items        []cpRegistration `json:"items"`
	PendingTotal int              `json:"pending_total"`
}

type cpBootstrap struct {
	Status string  `json:"status"`
	Reason *string `json:"reason"`
}

type cpApproveResponse struct {
	Registration cpRegistration `json:"registration"`
	Bootstrap    cpBootstrap    `json:"bootstrap"`
	OperationID  *string        `json:"operation_id"`
}

type cpRejectResponse struct {
	Registration cpRegistration `json:"registration"`
}

func (b *Bot) cpRequest(ctx context.Context, method, path string, telegramUserID int64, payload any, out any) error {
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		return errors.New("control plane API is not configured")
	}
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return errors.New("encode control plane request")
		}
	}
	requestCtx, cancel := context.WithTimeout(ctx, cpRequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, method, b.controlPlaneURL+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("build control plane request")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set(botAPIKeyHeader, b.controlPlaneKey)
	request.Header.Set(telegramUserIDHeader, strconv.FormatInt(telegramUserID, 10))
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := b.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if requestCtx.Err() != nil {
			return errors.New("control plane request timeout")
		}
		return errors.New("control plane network request failed")
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxCPResponseBytes+1))
	if err != nil {
		return errors.New("read control plane response failed")
	}
	if len(raw) > maxCPResponseBytes {
		return errors.New("control plane response too large")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		apiErr := &cpAPIError{StatusCode: response.StatusCode}
		var envelope cpErrorEnvelope
		if json.Unmarshal(raw, &envelope) == nil && envelope.Error != nil {
			apiErr.Code = sanitizeAPIText(envelope.Error.Code, 80)
			apiErr.Message = sanitizeAPIText(envelope.Error.Message, 200)
			apiErr.RequestID = sanitizeAPIText(envelope.Error.RequestID, 80)
		}
		if apiErr.Code == "" {
			apiErr.Code = "HTTP_" + strconv.Itoa(response.StatusCode)
		}
		return apiErr
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.New("decode control plane response failed")
		}
	}
	return nil
}

func (b *Bot) adminStatus(ctx context.Context, telegramUserID int64) (*cpAdminStatus, error) {
	var out cpAdminStatus
	if err := b.cpRequest(ctx, http.MethodGet, "/v1/bot/admin/status", telegramUserID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (b *Bot) adminListRegistrations(ctx context.Context, telegramUserID int64) (*cpAdminRegistrations, error) {
	var out cpAdminRegistrations
	if err := b.cpRequest(ctx, http.MethodGet, "/v1/bot/admin/registrations", telegramUserID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (b *Bot) adminApproveRegistration(ctx context.Context, telegramUserID int64, registrationID, note string) (*cpApproveResponse, error) {
	path := "/v1/bot/admin/registrations/" + url.PathEscape(registrationID) + "/approve"
	var out cpApproveResponse
	if err := b.cpRequest(ctx, http.MethodPost, path, telegramUserID, map[string]any{"note": note}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (b *Bot) adminRejectRegistration(ctx context.Context, telegramUserID int64, registrationID, reason string) (*cpRegistration, error) {
	path := "/v1/bot/admin/registrations/" + url.PathEscape(registrationID) + "/reject"
	var out cpRejectResponse
	if err := b.cpRequest(ctx, http.MethodPost, path, telegramUserID, map[string]any{"reason": reason}, &out); err != nil {
		return nil, err
	}
	return &out.Registration, nil
}

func cpErrorCode(err error) string {
	var apiErr *cpAPIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return ""
}

func cpErrorMessage(err error) string {
	var apiErr *cpAPIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case "BOT_ADMIN_FORBIDDEN":
			return "Этот Telegram-аккаунт не разрешён для админских команд Control Plane."
		case "REGISTRATION_NOT_FOUND":
			return "Заявка не найдена."
		case "REGISTRATION_ALREADY_DECIDED":
			return "Заявка уже обработана."
		case "UNAUTHENTICATED", "BOT_API_DISABLED":
			return "Control Plane отклонил доступ бота. Проверьте настройки интеграции."
		case "RATE_LIMITED":
			return "Слишком много запросов. Попробуйте позже."
		}
		if apiErr.Message != "" {
			return "Control Plane вернул ошибку: " + apiErr.Message
		}
		return "Control Plane вернул HTTP " + strconv.Itoa(apiErr.StatusCode) + "."
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "Control Plane не ответил вовремя."
	}
	return strings.TrimSpace(err.Error())
}
