package configure

import (
	"encoding/json"
	"os"
	"path/filepath"
	"unicode"
)

// pyCapitalize mirrors Python str.capitalize: first rune upper, the rest lower
// (used to build the friendly "Amber (2ba.ai)" model name).
func pyCapitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	for i := 1; i < len(r); i++ {
		r[i] = unicode.ToLower(r[i])
	}
	return string(r)
}

// loadJSONObject reads and parses the JSON object at path into obj. It returns
// false if the file does not exist (obj left as an empty map) or is corrupt
// (obj untouched); in the corrupt case it returns ok=false and the caller
// should leave the file alone. Valid JSON that is not an object (e.g. a bare
// "null", which would unmarshal into a nil map) is treated as corrupt too.
func loadJSONObject(path string, obj *map[string]any) (exists, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, true // missing → start from an empty object
	}
	if err := json.Unmarshal(data, obj); err != nil {
		return true, false // corrupt → do not overwrite the user's settings
	}
	if *obj == nil {
		return true, false
	}
	return true, true
}

// opencodeModalities is the modalities declaration amber warrants: it takes
// images on input and emits text only. OpenCode treats a model without this
// as text-only and refuses image attachments.
func opencodeModalities() map[string]any {
	return map[string]any{"input": []string{"text", "image"}, "output": []string{"text"}}
}

// opencodeContextSize matches Amber's live context window (500k), mirroring
// the other declarative targets (kimi, openclaw, zcode): 2ba does not
// advertise a per-model context window. Without it OpenCode treats the window
// as unknown and never triggers auto-compaction (only manual /compact and the
// one-shot overflow recovery work).
const opencodeContextSize = 500000

// opencodeOutputSize matches OpenCode's own default for models absent from
// its catalog; declaring it keeps the effective output cap unchanged.
const opencodeOutputSize = 32000

// opencodeLimit is the limit declaration written for model entries.
func opencodeLimit() map[string]any {
	return map[string]any{"context": opencodeContextSize, "output": opencodeOutputSize}
}

// opencodeModel returns the model entry the installer writes for model: a
// friendly name, the thinking-model declaration, and the input modalities.
// 2ba streams thinking as reasoning_content (no middleware mirror, by
// decision), which is what "interleaved" tells OpenCode to read.
func opencodeModel(model string) map[string]any {
	return map[string]any{
		"name":        pyCapitalize(model) + " (2ba.ai)",
		"reasoning":   true,
		"interleaved": "reasoning_content",
		"modalities":  opencodeModalities(),
		"limit":       opencodeLimit(),
	}
}

// patchOpencodeModel brings the model entry of an existing "2ba" provider up
// to the current declaration — the upgrade path for configs written by an
// older installer. Missing thinking, modality, and limit fields are added;
// existing values are never overwritten, and an entry without our model
// (user-managed) is left alone. It reports whether the config changed.
func patchOpencodeModel(provider any, model string) bool {
	p, ok := provider.(map[string]any)
	if !ok {
		return false
	}
	models, ok := p["models"].(map[string]any)
	if !ok {
		return false
	}
	m, ok := models[model].(map[string]any)
	if !ok {
		return false
	}
	changed := false
	if _, ok := m["reasoning"]; !ok {
		m["reasoning"] = true
		changed = true
	}
	if _, ok := m["interleaved"]; !ok {
		m["interleaved"] = "reasoning_content"
		changed = true
	}
	if _, ok := m["modalities"]; !ok {
		m["modalities"] = opencodeModalities()
		changed = true
	}
	if raw, exists := m["limit"]; !exists {
		m["limit"] = opencodeLimit()
		changed = true
	} else if lim, ok := raw.(map[string]any); ok && isLegacyContextSize(lim["context"]) {
		lim["context"] = opencodeContextSize
		changed = true
	}
	return changed
}

// ConfigureOpencode adds a "2ba" OpenAI-compatible provider to opencode.json
// and sets it as the default model if none is set. An existing "2ba" entry
// from an older installer is upgraded in place with the current model
// declaration instead of being skipped.
func ConfigureOpencode(e *Env) {
	cfg := filepath.Join(xdgConfig(), "opencode", "opencode.json")
	if !dirExists(filepath.Dir(cfg)) {
		return
	}
	obj := map[string]any{}
	if exists, ok := loadJSONObject(cfg, &obj); exists && !ok {
		e.warnf("%s is not valid JSON — leaving it untouched (fix or remove it, then re-run)", cfg)
		return
	}
	providers, _ := obj["provider"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
		obj["provider"] = providers
	}
	if existing, exists := providers["2ba"]; exists {
		if !patchOpencodeModel(existing, e.Model) {
			e.notef("OpenCode — already configured")
			return
		}
		if e.DryRun {
			e.logf("would add model capabilities to the existing \"2ba\" provider in %s", cfg)
			return
		}
		e.backup(cfg)
		if err := writeIndentedJSON(cfg, obj); err != nil {
			e.warnf("could not write %s: %v", cfg, err)
			return
		}
		e.logf("OpenCode: model capabilities added to the existing \"2ba\" provider (%s)", cfg)
		return
	}
	if e.DryRun {
		e.logf("would add provider \"2ba\" to %s", cfg)
		return
	}
	e.backup(cfg)
	providers["2ba"] = map[string]any{
		"npm":  "@ai-sdk/openai-compatible",
		"name": "2ba.ai",
		"options": map[string]any{
			"baseURL": e.APIBase,
			"apiKey":  e.APIKey,
		},
		"models": map[string]any{
			e.Model: opencodeModel(e.Model),
		},
	}
	if _, hasModel := obj["model"]; !hasModel {
		obj["model"] = "2ba/" + e.Model
	}
	if err := writeIndentedJSON(cfg, obj); err != nil {
		e.warnf("could not write %s: %v", cfg, err)
		return
	}
	e.logf("OpenCode: provider \"2ba\" added, default model 2ba/%s (%s)", e.Model, cfg)
}
