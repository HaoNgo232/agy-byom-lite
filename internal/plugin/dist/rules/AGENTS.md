# agy-byom-lite Agent Guidelines

When managing the local `agy-byom` gateway or configuring models/context windows for the user, prefer the `agy-byom lite` CLI:

- `agy-byom lite status --json` — inspect current Base URL, masked key, enabled/disabled models, `contextWindow`, `maxTokens`, and Antigravity sync status.
- `agy-byom lite setup --url <baseUrl> [--key <apiKey>] [--models id1,id2 | --all] [--context 128000] [--max-tokens 16384]` — configure the single OpenAI-compatible provider and sync.
- `agy-byom lite models [--enable id1,id2] [--disable id3] [--model <id>] [--context N] [--max-tokens N]` — toggle models or update `contextWindow` / `maxTokens`.

For read-only live gateway health/stats, prefer `byom_status`, `byom_stats`, and `byom_routes` MCP tools. Never echo raw API keys in logs or replies.
