-- MCP Telegram confirmations: mark when a pending action was delivered to the
-- user's linked Telegram chat, so the bot shows each request once.
ALTER TABLE mcp_actions ADD COLUMN notified_at TEXT;
