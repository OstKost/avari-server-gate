-- MCP usage statistics: number of authenticated agent API requests per token.
ALTER TABLE mcp_tokens ADD COLUMN call_count INTEGER NOT NULL DEFAULT 0;
