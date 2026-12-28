// Package telegrambot implements the standalone Avari Keys Telegram bot.
//
// The bot only uses outbound HTTPS to the Telegram Bot API. It can configure
// its public profile, register its command list and Menu Button, answer user
// commands with links to the Control Plane Web LK/Mini App, and show native
// chat actions plus a branded loading sticker while a reply is being prepared.
// The Bot Token is read from a private 0600 file and is never logged.
package telegrambot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultAPIBase                 = "https://api.telegram.org"
	defaultMenuButtonText          = "Открыть Avari Keys"
	defaultPollTimeoutSeconds      = 25
	defaultMaxUpdateAgeSeconds     = 600
	defaultLoaderDelayMS           = 700
	defaultRecoveryPollSeconds     = 30
	defaultStepUpPollSeconds       = 1
	defaultAvailabilityPollSeconds = 5
	maxConfigBytes                 = 64 << 10
	maxTokenBytes                  = 4096
	maxAvatarBytes                 = 5 << 20
)

var tokenPattern = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,}$`)

// Config is the JSON configuration for avari-bot. It never contains the Bot
// Token itself; TokenFile points to a separate 0600 file.
type Config struct {
	TokenFile               string         `json:"token_file"`
	StartURL                string         `json:"start_url"`
	FallbackStartURL        string         `json:"fallback_start_url,omitempty"`
	WebLKURL                string         `json:"web_lk_url,omitempty"`
	MenuButtonText          string         `json:"menu_button_text,omitempty"`
	APIBase                 string         `json:"api_base,omitempty"`
	ControlPlaneURL         string         `json:"control_plane_url,omitempty"`
	Admin                   *AdminConfig   `json:"admin,omitempty"`
	PollTimeoutSeconds      int            `json:"poll_timeout_seconds,omitempty"`
	MaxUpdateAgeSeconds     int            `json:"max_update_age_seconds,omitempty"`
	LoaderDelayMS           int            `json:"loader_delay_ms,omitempty"`
	RecoveryPollSeconds     int            `json:"recovery_poll_interval_seconds,omitempty"`
	StepUpPollSeconds       int            `json:"step_up_poll_interval_seconds,omitempty"`
	AvailabilityPollSeconds int            `json:"availability_poll_interval_seconds,omitempty"`
	Profile                 *ProfileConfig `json:"profile,omitempty"`

	pollTimeout      time.Duration
	maxUpdateAge     time.Duration
	loaderDelay      time.Duration
	recoveryPoll     time.Duration
	stepUpPoll       time.Duration
	availabilityPoll time.Duration
}

// AdminConfig enables administrator-only commands in the bot. The same
// Telegram IDs must also be listed in Control Plane telegram_bot.allowed_user_ids;
// CP is the security boundary and rejects other IDs even if the bot is
// misconfigured.
type AdminConfig struct {
	AllowedUserIDs []int64 `json:"allowed_user_ids"`
}

// ProfileConfig describes public bot profile fields applied by the
// setup-profile command. Description pictures and the Main Mini App URL are
// managed in @BotFather because the Bot API does not expose them.
type ProfileConfig struct {
	Name             string `json:"name,omitempty"`
	ShortDescription string `json:"short_description,omitempty"`
	Description      string `json:"description,omitempty"`
	AvatarFile       string `json:"avatar_file,omitempty"`
}

// LoadConfig reads and validates one JSON configuration object.
func LoadConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read bot config: %w", err)
	}
	if len(raw) == 0 || len(raw) > maxConfigBytes {
		return Config{}, errors.New("bot config is empty or too large")
	}
	var cfg Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse bot config: %w", err)
	}
	if dec.Decode(new(any)) == nil {
		return Config{}, errors.New("bot config must contain a single JSON object")
	}
	if err := cfg.normalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) normalize() error {
	if c.TokenFile == "" || !filepath.IsAbs(c.TokenFile) {
		return errors.New("token_file must be an absolute path")
	}
	if err := validateHTTPSURL("start_url", c.StartURL); err != nil {
		return err
	}
	for _, item := range []struct {
		name  string
		value string
	}{
		{"fallback_start_url", c.FallbackStartURL},
		{"web_lk_url", c.WebLKURL},
	} {
		if item.value == "" {
			continue
		}
		if err := validateHTTPSURL(item.name, item.value); err != nil {
			return err
		}
	}
	if c.MenuButtonText == "" {
		c.MenuButtonText = defaultMenuButtonText
	}
	if n := utf8.RuneCountInString(c.MenuButtonText); n == 0 || n > 64 {
		return errors.New("menu_button_text must contain 1..64 characters")
	}
	if c.APIBase == "" {
		c.APIBase = defaultAPIBase
	}
	u, err := url.Parse(c.APIBase)
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname()))) {
		return errors.New("api_base must be an https URL or an http loopback URL")
	}
	c.APIBase = strings.TrimRight(c.APIBase, "/")
	if c.ControlPlaneURL != "" {
		if err := validateServiceURL("control_plane_url", c.ControlPlaneURL); err != nil {
			return err
		}
		c.ControlPlaneURL = strings.TrimRight(c.ControlPlaneURL, "/")
	}
	if c.Admin != nil {
		seen := map[int64]bool{}
		for _, id := range c.Admin.AllowedUserIDs {
			if id <= 0 {
				return errors.New("admin.allowed_user_ids must contain positive Telegram user IDs")
			}
			if seen[id] {
				return errors.New("admin.allowed_user_ids contains duplicate ID")
			}
			seen[id] = true
		}
		if len(c.Admin.AllowedUserIDs) > 0 && c.ControlPlaneURL == "" {
			return errors.New("control_plane_url is required when admin.allowed_user_ids is configured")
		}
	}
	if c.PollTimeoutSeconds == 0 {
		c.PollTimeoutSeconds = defaultPollTimeoutSeconds
	}
	if c.PollTimeoutSeconds < 1 || c.PollTimeoutSeconds > 60 {
		return errors.New("poll_timeout_seconds must be between 1 and 60")
	}
	c.pollTimeout = time.Duration(c.PollTimeoutSeconds) * time.Second
	if c.MaxUpdateAgeSeconds == 0 {
		c.MaxUpdateAgeSeconds = defaultMaxUpdateAgeSeconds
	}
	if c.MaxUpdateAgeSeconds < 1 || c.MaxUpdateAgeSeconds > 86400 {
		return errors.New("max_update_age_seconds must be between 1 and 86400")
	}
	c.maxUpdateAge = time.Duration(c.MaxUpdateAgeSeconds) * time.Second
	if c.LoaderDelayMS == 0 {
		c.LoaderDelayMS = defaultLoaderDelayMS
	}
	if c.LoaderDelayMS < 1 || c.LoaderDelayMS > 10000 {
		return errors.New("loader_delay_ms must be between 1 and 10000")
	}
	c.loaderDelay = time.Duration(c.LoaderDelayMS) * time.Millisecond
	if c.RecoveryPollSeconds == 0 {
		c.RecoveryPollSeconds = defaultRecoveryPollSeconds
	}
	if c.RecoveryPollSeconds < 5 || c.RecoveryPollSeconds > 300 {
		return errors.New("recovery_poll_interval_seconds must be between 5 and 300")
	}
	c.recoveryPoll = time.Duration(c.RecoveryPollSeconds) * time.Second
	if c.StepUpPollSeconds == 0 {
		c.StepUpPollSeconds = defaultStepUpPollSeconds
	}
	if c.StepUpPollSeconds < 1 || c.StepUpPollSeconds > 60 {
		return errors.New("step_up_poll_interval_seconds must be between 1 and 60")
	}
	c.stepUpPoll = time.Duration(c.StepUpPollSeconds) * time.Second
	if c.AvailabilityPollSeconds == 0 {
		c.AvailabilityPollSeconds = defaultAvailabilityPollSeconds
	}
	if c.AvailabilityPollSeconds < 1 || c.AvailabilityPollSeconds > 60 {
		return errors.New("availability_poll_interval_seconds must be between 1 and 60")
	}
	c.availabilityPoll = time.Duration(c.AvailabilityPollSeconds) * time.Second
	if c.Profile != nil {
		if err := c.Profile.normalize(); err != nil {
			return err
		}
	}
	return nil
}

func (p *ProfileConfig) normalize() error {
	if utf8.RuneCountInString(p.Name) > 64 {
		return errors.New("profile.name must contain at most 64 characters")
	}
	if utf8.RuneCountInString(p.ShortDescription) > 120 {
		return errors.New("profile.short_description must contain at most 120 characters")
	}
	if utf8.RuneCountInString(p.Description) > 512 {
		return errors.New("profile.description must contain at most 512 characters")
	}
	if p.AvatarFile != "" {
		if !filepath.IsAbs(p.AvatarFile) {
			return errors.New("profile.avatar_file must be an absolute path")
		}
		if strings.ToLower(filepath.Ext(p.AvatarFile)) != ".jpg" && strings.ToLower(filepath.Ext(p.AvatarFile)) != ".jpeg" {
			return errors.New("profile.avatar_file must be a .jpg file")
		}
	}
	return nil
}

func validateHTTPSURL(name, value string) error {
	if strings.ContainsAny(value, " \t\r\n") {
		return fmt.Errorf("%s contains whitespace", name)
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("%s must be an absolute https URL", name)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func validateServiceURL(name, value string) error {
	if strings.ContainsAny(value, " \t\r\n") {
		return fmt.Errorf("%s contains whitespace", name)
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname()))) {
		return fmt.Errorf("%s must be an https URL (http is allowed only for loopback)", name)
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("%s must not contain a path", name)
	}
	return nil
}

func (c *Config) adminAllowed(tgID int64) bool {
	if c.Admin == nil || tgID <= 0 {
		return false
	}
	for _, id := range c.Admin.AllowedUserIDs {
		if id == tgID {
			return true
		}
	}
	return false
}

// LoadToken reads the Bot Token from a private regular file. The file must not
// be accessible to group or other users, and symlinks are rejected.
func LoadToken(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("read bot token file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("bot token must be a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", errors.New("bot token file must not be accessible to group or other users")
	}
	if info.Size() == 0 || info.Size() > maxTokenBytes {
		return "", errors.New("invalid bot token file size")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read bot token file: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if !tokenPattern.MatchString(token) {
		return "", errors.New("invalid bot token format")
	}
	return token, nil
}

// LoadAvatar reads a static JPG profile photo for setup-profile.
func LoadAvatar(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("read avatar file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("avatar must be a regular file")
	}
	if info.Size() == 0 || info.Size() > maxAvatarBytes {
		return nil, errors.New("avatar file is empty or too large")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read avatar file: %w", err)
	}
	if len(raw) < 3 || raw[0] != 0xFF || raw[1] != 0xD8 || raw[2] != 0xFF {
		return nil, errors.New("avatar must be a JPEG image")
	}
	return raw, nil
}
