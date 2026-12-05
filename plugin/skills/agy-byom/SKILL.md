---
name: agy-byom
description: Configure and manage the local agy-byom-lite gateway, single OpenAI-compatible provider, model selection, contextWindow/maxTokens, and Antigravity sync.
---

# agy-byom-lite

Manage the local loopback gateway (`http://127.0.0.1:24180`) using the `agy-byom lite` CLI or the **BYOM Studio** sidecar/browser UI (`/studio`).

## Common Commands

```bash
# Check provider, models, contextWindow, maxTokens, and sync state
agy-byom lite status --json

# Set up provider URL, API key, fetch models, enable chosen ones, and sync
agy-byom lite setup --url http://localhost:20128/v1 --key "$KEY" --models id1,id2 --context 128000 --max-tokens 16384

# Toggle models or update contextWindow / maxTokens
agy-byom lite models --enable id3 --disable id1
agy-byom lite models --model id3 --context 200000 --max-tokens 32768

# Verify gateway health & Antigravity integration
agy-byom doctor --json
```
