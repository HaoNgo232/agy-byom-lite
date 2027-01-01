package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"agy-byom/internal/antigravity"
	"agy-byom/internal/config"
)

func cmdLite(args []string) error {
	if len(args) == 0 {
		printLiteUsage()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "status":
		return cmdLiteStatus(rest)
	case "setup":
		return cmdLiteSetup(rest)
	case "models":
		return cmdLiteModels(rest)
	case "help", "-h", "--help":
		printLiteUsage()
		return nil
	default:
		return fmt.Errorf("unknown lite subcommand %q (expected status, setup, or models)", sub)
	}
}

func printLiteUsage() {
	fmt.Print(`agy-byom lite — Manage single-provider BYOM Lite config from CLI

Usage:
  agy-byom lite status [--json]
  agy-byom lite setup --url <baseUrl> [--key <apiKey>] [--models id1,id2 | --all] [--context 128000] [--max-tokens 16384] [--sync]
  agy-byom lite models [--enable id1,id2] [--disable id3] [--model id] [--context 128000] [--max-tokens 16384] [--sync]
`)
}

func cmdLiteStatus(args []string) error {
	fs := flag.NewFlagSet("lite status", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	st := antigravity.GetSyncStatus(cfg)

	var baseURL, maskedKey, authType string
	var models []config.ModelConfig
	if len(cfg.Providers) > 0 {
		p := cfg.Providers[0]
		baseURL = p.BaseURL
		maskedKey = p.APIKey.Masked()
		authType = p.AuthType
		models = p.Models
	}

	if *asJSON {
		out := map[string]any{
			"baseUrl":     baseURL,
			"auth":        authType,
			"apiKey":      maskedKey,
			"models":      models,
			"antigravity": st,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	fmt.Printf("Base URL : %s\n", baseURL)
	fmt.Printf("Auth     : %s (key: %s)\n", authType, maskedKey)
	fmt.Printf("Synced   : %d models (inSync=%v)\n", len(st.SyncedKeys), st.InSync)
	for _, m := range models {
		mark := "[ ]"
		if m.Enabled {
			mark = "[x]"
		}
		fmt.Printf("  %s %-36s ctx=%d maxOut=%d\n", mark, m.ID, m.ContextWindow, m.MaxTokens)
	}
	return nil
}

func cmdLiteSetup(args []string) error {
	fs := flag.NewFlagSet("lite setup", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	baseURL := fs.String("url", "", "OpenAI-compatible base URL (e.g. http://localhost:20128/v1)")
	apiKey := fs.String("key", "", "API key (optional if auth disabled)")
	modelsCSV := fs.String("models", "", "Comma-separated model IDs to enable")
	enableAll := fs.Bool("all", false, "Enable all fetched models")
	ctxWin := fs.Int("context", 128000, "Context window size")
	maxOut := fs.Int("max-tokens", 16384, "Max output tokens")
	doSync := fs.Bool("sync", true, "Sync to Antigravity immediately")
	_ = fs.Parse(args)

	urlTrim := strings.TrimSpace(*baseURL)
	if urlTrim == "" {
		return errors.New("--url is required")
	}

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	if err := config.ValidateUpstreamURL(urlTrim, cfg.Server.AllowInsecureLAN); err != nil {
		return err
	}

	keyTrim := strings.TrimSpace(*apiKey)
	if keyTrim == "" && len(cfg.Providers) > 0 && cfg.Providers[0].BaseURL == urlTrim {
		keyTrim = cfg.Providers[0].APIKey.Expose()
	}

	fetched, fetchErr := fetchRemoteModelIDs(urlTrim, keyTrim)
	if fetchErr != nil && strings.TrimSpace(*modelsCSV) == "" {
		return fmt.Errorf("fetch models failed (%w); pass --models id1,id2 to set manually", fetchErr)
	}

	wantSet := parseCSVSet(*modelsCSV)
	modelList := make([]config.ModelConfig, 0, len(fetched)+len(wantSet))
	seen := make(map[string]bool)
	fetchedByID := make(map[string]remoteModel, len(fetched))
	for _, fm := range fetched {
		fetchedByID[fm.ID] = fm
	}
	resolveCtx := func(id string) (int, int) {
		if fm, ok := fetchedByID[id]; ok && fm.ContextWindow > 0 {
			ctx := fm.ContextWindow
			out := fm.MaxTokens
			if *ctxWin != 128000 {
				ctx = *ctxWin
			}
			if *maxOut != 16384 {
				out = *maxOut
			}
			if out <= 0 {
				out = 16384
			}
			return ctx, out
		}
		return *ctxWin, *maxOut
	}

	for _, fm := range fetched {
		seen[fm.ID] = true
		enabled := *enableAll || wantSet[fm.ID]
		c, o := resolveCtx(fm.ID)
		modelList = append(modelList, newLiteModel(fm.ID, enabled, c, o))
	}
	for id := range wantSet {
		if !seen[id] {
			c, o := resolveCtx(id)
			modelList = append(modelList, newLiteModel(id, true, c, o))
		}
	}

	authType := "none"
	if keyTrim != "" {
		authType = "bearer"
	}
	provID := "openai-1"
	if len(cfg.Providers) > 0 && cfg.Providers[0].ID != "" {
		provID = cfg.Providers[0].ID
	}

	cfg.Providers = []config.ProviderConfig{{
		ID:       provID,
		Name:     "OpenAI Provider",
		Enabled:  true,
		API:      "openai-compatible",
		BaseURL:  urlTrim,
		AuthType: authType,
		APIKey:   config.NewSecret(keyTrim),
		Source:   "manual",
		Models:   modelList,
	}}

	if err := store.Save(cfg); err != nil {
		return err
	}
	if *doSync {
		st, err := antigravity.ApplySync(cfg)
		if err != nil {
			return err
		}
		fmt.Printf("Saved %d models (%d enabled) and synced to Antigravity.\n", len(modelList), len(st.SyncedKeys))
	} else {
		fmt.Printf("Saved %d models to %s.\n", len(modelList), store.Path())
	}
	return nil
}

func cmdLiteModels(args []string) error {
	fs := flag.NewFlagSet("lite models", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.json vault")
	enableCSV := fs.String("enable", "", "Comma-separated model IDs to enable (or 'all')")
	disableCSV := fs.String("disable", "", "Comma-separated model IDs to disable (or 'all')")
	targetModel := fs.String("model", "", "Target model ID for --context / --max-tokens (default: all enabled)")
	ctxWin := fs.Int("context", 0, "Update context window size")
	maxOut := fs.Int("max-tokens", 0, "Update max output tokens")
	doSync := fs.Bool("sync", true, "Sync to Antigravity immediately")
	_ = fs.Parse(args)

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		return err
	}
	cfg := store.Get()
	if len(cfg.Providers) == 0 {
		return errors.New("no provider configured yet; run 'agy-byom lite setup --url ...' first")
	}

	enSet := parseCSVSet(*enableCSV)
	disSet := parseCSVSet(*disableCSV)
	enAll := strings.EqualFold(strings.TrimSpace(*enableCSV), "all")
	disAll := strings.EqualFold(strings.TrimSpace(*disableCSV), "all")
	target := strings.TrimSpace(*targetModel)

	models := cfg.Providers[0].Models
	idx := make(map[string]int, len(models))
	for i := range models {
		idx[models[i].ID] = i
		if enAll || enSet[models[i].ID] {
			models[i].Enabled = true
		}
		if disAll || disSet[models[i].ID] {
			models[i].Enabled = false
		}
	}
	if !enAll {
		for id := range enSet {
			if _, ok := idx[id]; !ok {
				c := 128000
				if *ctxWin > 0 {
					c = *ctxWin
				}
				o := 16384
				if *maxOut > 0 {
					o = *maxOut
				}
				models = append(models, newLiteModel(id, true, c, o))
			}
		}
	}

	for i := range models {
		match := (target != "" && models[i].ID == target) || (target == "" && models[i].Enabled)
		if !match {
			continue
		}
		if *ctxWin > 0 {
			models[i].ContextWindow = *ctxWin
		}
		if *maxOut > 0 {
			models[i].MaxTokens = *maxOut
			if models[i].DefaultMaxOut > *maxOut || models[i].DefaultMaxOut == 0 {
				models[i].DefaultMaxOut = *maxOut
			}
		}
	}

	cfg.Providers[0].Models = models
	if err := store.Save(cfg); err != nil {
		return err
	}
	if *doSync {
		st, err := antigravity.ApplySync(cfg)
		if err != nil {
			return err
		}
		fmt.Printf("Updated models (%d enabled) and synced to Antigravity.\n", len(st.SyncedKeys))
	} else {
		fmt.Println("Updated models.")
	}
	return nil
}

func newLiteModel(id string, enabled bool, ctxWin, maxOut int) config.ModelConfig {
	if ctxWin <= 0 {
		ctxWin = 128000
	}
	if maxOut <= 0 {
		maxOut = 16384
	}
	defOut := maxOut / 2
	if defOut < 4096 {
		defOut = maxOut
	}
	return config.ModelConfig{
		ID:            id,
		Alias:         id,
		Name:          id,
		Enabled:       enabled,
		Inputs:        []string{"text", "image"},
		Reasoning:     true,
		Thinking:      config.ThinkingConfig{Mode: "enabled", Efforts: []string{"low", "medium", "high"}, DefaultLevel: "medium"},
		ContextWindow: ctxWin,
		MaxTokens:     maxOut,
		DefaultMaxOut: defOut,
		SupportsTools: true,
	}
}

func parseCSVSet(csv string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.Split(csv, ",") {
		s := strings.TrimSpace(part)
		if s != "" {
			out[s] = true
		}
	}
	return out
}

type remoteModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContextWindow int    `json:"contextWindow"`
	MaxTokens     int    `json:"maxTokens"`
	Capabilities  struct {
		ContextWindow int `json:"contextWindow"`
		MaxOutput     int `json:"maxOutput"`
		MaxTokens     int `json:"maxTokens"`
	} `json:"capabilities"`
	CtxLen int `json:"context_length"`
	MaxComp int `json:"max_completion_tokens"`
}

func pickRemoteInt(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func fetchRemoteModelIDs(baseURL, apiKey string) ([]remoteModel, error) {
	u := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(u, "/models") {
		if strings.HasSuffix(u, "/v1") {
			u += "/models"
		} else {
			u += "/v1/models"
		}
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Data []remoteModel `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	out := make([]remoteModel, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		item.ContextWindow = pickRemoteInt(item.CtxLen, item.ContextWindow, item.Capabilities.ContextWindow)
		item.MaxTokens = pickRemoteInt(item.MaxComp, item.MaxTokens, item.Capabilities.MaxOutput, item.Capabilities.MaxTokens)
		out = append(out, item)
	}
	return out, nil
}
