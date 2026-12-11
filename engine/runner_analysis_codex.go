package main

import "encoding/json"

func applyCodexAnalysisControls(config map[string]any) {
	features := object(config["features"])
	if features == nil {
		features = map[string]any{}
		config["features"] = features
	}
	for _, name := range []string{"shell_tool", "unified_exec", "apply_patch_freeform", "js_repl", "js_repl_tools_only", "code_mode", "code_mode_host", "code_mode_only", "multi_agent", "multi_agent_v2", "image_generation", "view_image", "computer_use", "browser_use", "browser_use_external", "browser_use_full_cdp_access", "web_search_request", "web_search_cached"} {
		features[name] = false
	}
	config["web_search"] = "disabled"
	tools := object(config["tools"])
	if tools == nil {
		tools = map[string]any{}
		config["tools"] = tools
	}
	tools["view_image"] = false
}

func codexAnalysisFlags() []string {
	config := map[string]any{}
	applyCodexAnalysisControls(config)
	args := []string{"-c", `web_search="disabled"`, "-c", "tools.view_image=false"}
	for _, key := range sortedGraphKeys(object(config["features"])) {
		value, _ := json.Marshal(object(config["features"])[key])
		args = append(args, "-c", "features."+key+"="+string(value))
	}
	return args
}
