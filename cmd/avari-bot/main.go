// avari-bot runs the standalone Avari Keys Telegram bot. It reads the Bot
// Token from a private 0600 file, configures the command list and Menu Button,
// and answers user commands with links to the Web LK and Mini App.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"avari-server-gate/internal/buildinfo"
	"avari-server-gate/internal/telegrambot"
)

var version = buildinfo.Default

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		runServe(os.Args[2:])
	case "setup-profile":
		runSetupProfile(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("avari-bot %s\n", version)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "avari-bot: unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Print(`avari-bot — Telegram bot for Avari Keys

Usage:
  avari-bot <command> [flags]

Commands:
  serve          Run long polling and configure commands/Menu Button
  setup-profile  Apply name, descriptions, avatar, privacy settings and commands
  version        Show version

Flags:
  --config <path>  Bot JSON configuration (default /etc/avari-bot/config.json)

setup-profile also accepts:
  --avatar <path>  Override profile.avatar_file from the config
`)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	configPath := fs.String("config", "/etc/avari-bot/config.json", "path to avari-bot JSON configuration")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "avari-bot serve: unexpected positional arguments")
		os.Exit(2)
	}
	cfg, err := telegrambot.LoadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	token, err := telegrambot.LoadToken(cfg.TokenFile)
	if err != nil {
		log.Fatal(err)
	}
	logger := log.New(os.Stderr, "avari-bot: ", log.LstdFlags|log.LUTC)
	bot, err := telegrambot.New(cfg, token, logger)
	if err != nil {
		logger.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := bot.Run(ctx); err != nil {
		logger.Fatalf("stopped: %v", err)
	}
}

func runSetupProfile(args []string) {
	fs := flag.NewFlagSet("setup-profile", flag.ContinueOnError)
	configPath := fs.String("config", "/etc/avari-bot/config.json", "path to avari-bot JSON configuration")
	avatarPath := fs.String("avatar", "", "override profile.avatar_file with this JPEG path")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "avari-bot setup-profile: unexpected positional arguments")
		os.Exit(2)
	}
	cfg, err := telegrambot.LoadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	if cfg.Profile == nil {
		log.Fatal("profile section is required in the config for setup-profile")
	}
	token, err := telegrambot.LoadToken(cfg.TokenFile)
	if err != nil {
		log.Fatal(err)
	}
	avatarFile := *avatarPath
	if avatarFile == "" {
		avatarFile = cfg.Profile.AvatarFile
	}
	var avatar []byte
	if avatarFile != "" {
		avatar, err = telegrambot.LoadAvatar(avatarFile)
		if err != nil {
			log.Fatal(err)
		}
	}
	logger := log.New(os.Stderr, "avari-bot: ", log.LstdFlags|log.LUTC)
	bot, err := telegrambot.New(cfg, token, logger)
	if err != nil {
		logger.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := bot.SetupProfile(ctx, *cfg.Profile, avatar); err != nil {
		logger.Fatalf("setup-profile failed: %v", err)
	}
	logger.Printf("profile updated (avatar=%t)", len(avatar) > 0)
}
