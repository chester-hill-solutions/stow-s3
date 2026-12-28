package bloodapp

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func checkBloodBrowserRefusal(t *testing.T, process *bloodMCPSession, name string, args map[string]any) {
	t.Helper()
	result := bloodMCPRawCall(t, process, name, args)
	var body bloodMCPView
	bloodMust(t, json.Unmarshal([]byte(toolResultText(result)), &body), "decode browser refusal")
	bloodCheck(t, result.IsError && result.StructuredContent == nil && bloodMCPErrorCode(body) != "", "%s refusal=%+v", name, result)
}

func TestBloodMCPObjectBrowserResources(t *testing.T) {
	dir := t.TempDir()
	process := startBloodMCP(t, dir, "--create-bucket", "--browser")
	save := map[string]any{
		"key": "notes/hello.txt", "data_base64": base64.StdEncoding.EncodeToString([]byte("hello browser")),
		"request_key": "browser-seed", "replace": true, "content_type": "text/plain",
	}
	saved := process.call(t, "stow_object_save", save, false)
	bloodCheck(t, saved["outcome"] == "committed", "seed save=%+v", saved)
	checkBloodBrowserRefusal(t, process, "stow_browser", map[string]any{"cursor": strings.Repeat("x", 4097)})
	checkBloodBrowserRefusal(t, process, "stow_object_mentions", map[string]any{"query": 1})
	page := process.call(t, "stow_browser", map[string]any{"prefix": "notes/"}, false)
	bloodCheck(t, page["bucket"] == "objects" && page["truncated"] == false, "browser page=%+v", page)
	items, _ := page["items"].([]any)
	bloodCheck(t, len(items) == 1, "browser items=%+v", page["items"])
	item, _ := items[0].(map[string]any)
	bloodCheck(t, item["type"] == "resource_link" && item["name"] == "notes/hello.txt" && item["mimeType"] == "text/plain" && item["size"] == float64(13), "browser item=%+v", item)
	uri, _ := item["uri"].(string)
	bloodCheck(t, uri == "stow://objects/objects/"+base64.RawURLEncoding.EncodeToString([]byte("notes/hello.txt")), "browser uri=%q", uri)
	mentions := process.call(t, "stow_object_mentions", map[string]any{"query": "notes/"}, false)
	mentionItems, _ := mentions["items"].([]any)
	bloodCheck(t, len(mentionItems) == 1, "mentions=%+v", mentions)
	resource, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: uri})
	bloodMust(t, err, "read object resource")
	bloodCheck(t, len(resource.Contents) == 1 && resource.Contents[0].Text == "hello browser", "object resource=%+v", resource.Contents)
	ui, err := process.session.ReadResource(process.ctx, &mcp.ReadResourceParams{URI: "ui://stow/browser-v1"})
	bloodMust(t, err, "read object browser UI")
	bloodCheck(t, len(ui.Contents) == 1 && len(ui.Contents[0].Text) >= 10000 && strings.Contains(ui.Contents[0].Text, "stow-bootstrap"), "object browser UI length=%d", len(ui.Contents[0].Text))
	process.close(t)
}

func TestBloodMCPWorkspaceBrowserResourceBootstrapsOverview(t *testing.T) {
	fixture := startBloodWorkspaceMCPFixture(t, "--workspace-files", "--browser")
	checkBloodBrowserRefusal(t, fixture.process, "stow_workspace_browser", map[string]any{"cursor": ""})
	launch := bloodMCPRawCall(t, fixture.process, "stow_workspace_browser", map[string]any{})
	want := map[string]any{"mode": "workspace", "overview_uri": "stow://workspaces/" + fixture.wid + "/v1"}
	var text map[string]any
	bloodMust(t, json.Unmarshal([]byte(toolResultText(launch)), &text), "decode browser launch")
	bloodCheck(t, !launch.IsError && reflect.DeepEqual(launch.StructuredContent, want) && reflect.DeepEqual(text, want), "workspace browser=%+v", launch)
	resource, err := fixture.process.session.ReadResource(fixture.process.ctx, &mcp.ReadResourceParams{URI: "ui://stow/workspace-browser-v1"})
	bloodMust(t, err, "read workspace browser UI")
	bloodCheck(t, len(resource.Contents) == 1, "workspace browser contents=%+v", resource.Contents)
	html := resource.Contents[0].Text
	bloodCheck(t, len(html) >= 10000 && strings.Contains(html, "stow-bootstrap") && strings.Contains(html, toolResultText(launch)), "workspace browser HTML missing bootstrap (len=%d)", len(html))
	fixture.process.close(t)
}
